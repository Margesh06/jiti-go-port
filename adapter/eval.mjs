import { createRequire, isBuiltin } from 'node:module';
import path from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';
import { compileFunction } from 'node:vm';

import {
  asSyntheticModule,
  demodularize,
  ensureCjsSelfDefault,
  installDecoratorMetadataShim,
  requireVmModules,
} from './eval-helpers.mjs';

/**
 * Placeholder esbuild emits for `import.meta` under FormatCommonJS. Because
 * we evaluate with our own `vm.compileFunction`, we rewrite it to a
 * path-bound object at eval time — otherwise CJS-transformed TS that
 * touches `import.meta.url`/`.dirname`/`.env` sees an empty object.
 */
const IMPORT_META_PLACEHOLDER = 'const import_meta = {};';

/**
 * esbuild's FormatESModule output leaves bare `require(...)` intact for
 * mixed TLA modules that still need it (e.g. the json/data-uri fixtures'
 * interop paths); bind `import.meta.require` to the warm registry.
 */
const ESM_REQUIRE_BANNER = 'const require = import.meta.require;\n';

let demodularizedConsoleInstalled = false;

/**
 * Installs the Module-namespace-to-plain-object console.log rewrite once
 * for the process lifetime. This adapter/CLI only ever evaluates one
 * fixture per process, so a permanent patch is safe — and it has to be
 * permanent, not scoped per evaluateGraph() call: a caller frequently logs
 * a resolved import's value only *after* an `await` boundary (`const m =
 * await jiti.import(x); console.log(m)`), which lands outside a
 * try/finally scoped to one call's own synchronous+awaited body.
 */
function installDemodularizedConsole() {
  if (demodularizedConsoleInstalled) return;
  demodularizedConsoleInstalled = true;
  const originalLog = console.log;
  console.log = (...args) => originalLog(...args.map((a) => demodularize(a)));
}

/**
 * Evaluates a Go-backed import graph produced by daemon op=import. ESM
 * entries (genuine top-level await, or promoted by the Go importer because
 * a sibling/forceESM required it) use `vm.SourceTextModule`; CJS entries
 * use the warm-registry `compileFunction` path.
 */
export async function evaluateGraph({
  entryPath,
  entryCode,
  entryFormat,
  modules,
  entryPromoted = false,
}) {
  const registry = normalizeRegistry(modules, entryPath, entryCode, entryFormat);
  const state = {
    registry,
    esmModules: new Map(),
    cjsModules: new Map(),
    cjsSyntheticModules: new Map(),
  };

  installDecoratorMetadataShim();

  for (const [absPath, entry] of registry) {
    if (entry.format === 'esm') {
      state.esmModules.set(absPath, buildESMModule(absPath, entry.code, state));
    }
  }

  installDemodularizedConsole();

  const linker = makeModuleLinker(state);
  for (const mod of state.esmModules.values()) {
    // Linking a module recursively links its whole reachable subgraph, so a
    // module that's both a top-level entry in this map *and* a dependency
    // of another one already linked earlier in iteration order (entry
    // promotion makes this reachable) would otherwise throw
    // ERR_VM_MODULE_ALREADY_LINKED here.
    if (mod.status === 'unlinked') {
      await mod.link(linker);
    }
  }

  // Evaluate the entry first, but ONLY when it's ESM-format *because it was
  // promoted* — its siblings are then all reachable through its own real
  // `import` statements, so letting the ES module linker evaluate it drives
  // correct declaration order. An entry that's ESM-format for its own
  // reasons (genuine top-level await) may instead *depend on* a sibling
  // the eager loop below pre-warms first — a dynamic `import()` reaching a
  // CJS module that synchronously needs a *different* ESM sibling already
  // evaluated; evaluating that entry early would break the same way, just
  // in the other direction. `.evaluate()` is idempotent, so the loop below
  // still safely covers any ESM module not reachable from the entry (the
  // original pre-warming case it exists for).
  const entryEntry = registry.get(entryPath);
  if (entryPromoted && entryEntry?.format === 'esm') {
    await state.esmModules.get(entryPath).evaluate();
  }
  for (const mod of state.esmModules.values()) {
    await mod.evaluate();
  }

  if (entryEntry?.format === 'esm') {
    return state.esmModules.get(entryPath).namespace;
  }
  return evaluateCJS(entryPath, entryEntry?.code ?? entryCode, state);
}

function normalizeRegistry(modules, entryPath, entryCode, entryFormat) {
  const out = new Map();
  if (modules && typeof modules === 'object' && !Array.isArray(modules)) {
    for (const [absPath, value] of Object.entries(modules)) {
      if (typeof value === 'string') {
        out.set(absPath, { code: value, format: 'cjs' });
      } else if (value && typeof value === 'object') {
        out.set(absPath, {
          code: String(value.code ?? ''),
          format: value.format === 'esm' ? 'esm' : 'cjs',
        });
      }
    }
  }
  if (!out.has(entryPath) && typeof entryCode === 'string') {
    out.set(entryPath, { code: entryCode, format: entryFormat === 'esm' ? 'esm' : 'cjs' });
  }
  return out;
}

function buildESMModule(absPath, code, state) {
  const { SourceTextModule } = requireVmModules();
  return new SourceTextModule(withESMRequire(code), {
    identifier: pathToFileURL(absPath).href,
    initializeImportMeta(meta) {
      const url = pathToFileURL(absPath).href;
      meta.url = url;
      meta.dirname = path.dirname(absPath);
      meta.filename = absPath;
      meta.env = process.env;
      meta.resolve = (spec) =>
        pathToFileURL(path.resolve(path.dirname(absPath), String(spec))).href;
      meta.require = createLocalRequire(absPath, state);
    },
    importModuleDynamically: makeModuleLinker(state),
  });
}

function withESMRequire(code) {
  if (!/\brequire\s*\(/.test(code)) return code;
  if (code.startsWith(ESM_REQUIRE_BANNER)) return code;
  return ESM_REQUIRE_BANNER + code;
}

/** Linker for SourceTextModule — second arg is a vm.Module with .identifier. */
function makeModuleLinker(state) {
  return async (specifier, referencingModule) => {
    const fromPath = fileURLToPath(referencingModule.identifier);
    return resolveDep(fromPath, specifier, state);
  };
}

async function resolveDep(fromPath, specifier, state) {
  if (typeof specifier === 'string' && specifier.startsWith('data:')) {
    return asSyntheticModule(await import(specifier));
  }
  if (isBuiltin(specifier)) {
    return asSyntheticModule(createRequire(fromPath)(specifier));
  }
  const resolved = resolveRegistryKey(fromPath, specifier, state.registry);
  if (resolved !== undefined) {
    const entry = state.registry.get(resolved);
    if (entry.format === 'esm') {
      return state.esmModules.get(resolved);
    }
    return getOrBuildCJSSynthetic(resolved, entry.code, state);
  }
  // Bare package specifiers (e.g. "vue") are not filesystem-relative —
  // joining them onto fromPath's directory produces a nonsense path. Let
  // Node's own resolver handle them: node_modules is a shared ancestor of
  // the adapter and every in-root fixture, so resolution from here still
  // finds the package.
  if (!path.isAbsolute(specifier) && !specifier.startsWith('.')) {
    const namespace = await import(specifier);
    if (specifier === 'reflect-metadata') installDecoratorMetadataShim();
    return asSyntheticModule(namespace);
  }
  const absolute = path.isAbsolute(specifier)
    ? specifier
    : path.resolve(path.dirname(fromPath), specifier);
  return asSyntheticModule(await import(pathToFileURL(absolute).href));
}

async function getOrBuildCJSSynthetic(absPath, code, state) {
  const cached = state.cjsSyntheticModules.get(absPath);
  if (cached) return cached;
  const exports = evaluateCJS(absPath, code, state);
  const mod = await asSyntheticModule(exports);
  state.cjsSyntheticModules.set(absPath, mod);
  return mod;
}

/**
 * Node's real ESM-importing-CJS interop falls back to the whole
 * `module.exports` as the synthetic default when a required CJS module has
 * none of its own — the rule a bare `require(x)` default-import call site
 * actually needs. Scoped to synchronous `require()` specifically (not the
 * shared `ensureCjsSelfDefault`/`evaluateCJS` path, which
 * `getOrBuildCJSSynthetic` also uses for namespace-style ESM consumers):
 * those two import styles need opposite answers for the same
 * no-explicit-default module shape (esbuild shares one `__toESM` interop
 * helper across both `import x` and `import * as x`, unlike Babel's two
 * separate ones), and this only ever runs for modules actually reached via
 * a synchronous `require()` call site — a namespace import goes through
 * the linker, never `localRequire`, at all.
 */
function withSyncRequireDefaultFallback(exports) {
  if (
    exports === null ||
    typeof exports !== 'object' ||
    Array.isArray(exports) ||
    Object.prototype.hasOwnProperty.call(exports, 'default')
  ) {
    return exports;
  }
  Object.defineProperty(exports, 'default', {
    value: exports,
    enumerable: false,
    configurable: true,
    writable: true,
  });
  return exports;
}

function createLocalRequire(absPath, state) {
  const nodeReq = createRequire(absPath);
  const localRequire = (spec) => {
    if (typeof spec !== 'string' || spec.length === 0) {
      throw new TypeError('require id must be a non-empty string');
    }
    if (spec.startsWith('data:')) {
      throw Object.assign(new Error(`Cannot require data URL '${spec}'`), {
        code: 'ERR_INVALID_URL_SCHEME',
      });
    }
    if (isBuiltin(spec)) return nodeReq(spec);
    const resolved = resolveRegistryKey(absPath, spec, state.registry);
    if (resolved !== undefined) {
      const entry = state.registry.get(resolved);
      if (entry.format === 'esm') {
        return state.esmModules.get(resolved).namespace;
      }
      return withSyncRequireDefaultFallback(evaluateCJS(resolved, entry.code, state));
    }
    try {
      const result = nodeReq(spec);
      // reflect-metadata defines Reflect.getMetadataKeys (and friends) as a
      // side effect of loading, via an unconditional Object.defineProperty
      // — not a feature-detected polyfill — so any shim installed *before*
      // this require() call would already be gone by the time it returns.
      // Re-installing right after is the only point where "the real thing
      // just loaded" is actually true.
      if (spec === 'reflect-metadata') installDecoratorMetadataShim();
      return result;
    } catch {
      const err = new Error(`MODULE_NOT_FOUND: Cannot find module '${spec}'`);
      err.code = 'MODULE_NOT_FOUND';
      throw err;
    }
  };
  localRequire.resolve = (spec, options) => {
    const resolved = resolveRegistryKey(absPath, spec, state.registry);
    if (resolved !== undefined) return resolved;
    return nodeReq.resolve(spec, options);
  };
  localRequire.cache = nodeReq.cache;
  localRequire.main = nodeReq.main;
  return localRequire;
}

function evaluateCJS(absPath, code, state) {
  const cached = state.cjsModules.get(absPath);
  if (cached) return cached.exports;
  const module = { exports: {} };
  state.cjsModules.set(absPath, module);

  const localRequire = createLocalRequire(absPath, state);
  const run = compileFunction(
    withImportMeta(code, absPath),
    ['module', 'exports', 'require', '__filename', '__dirname'],
    {
      filename: absPath,
      // Unlike vm.SourceTextModule's referencing-module argument (a real
      // vm.Module with an .identifier), compileFunction's dynamic-import
      // referrer carries no such thing — absPath is already known from
      // this closure, so read it from there instead of the referrer.
      importModuleDynamically: (specifier) => resolveDep(absPath, specifier, state),
    },
  );
  run(module, module.exports, localRequire, absPath, path.dirname(absPath));
  return ensureCjsSelfDefault(module.exports);
}

function withImportMeta(code, absPath) {
  if (!code.includes(IMPORT_META_PLACEHOLDER)) return code;
  const url = JSON.stringify(pathToFileURL(absPath).href);
  const dir = JSON.stringify(path.dirname(absPath));
  const file = JSON.stringify(absPath);
  const binder =
    'const import_meta = { url: ' +
    url +
    ', dirname: ' +
    dir +
    ', filename: ' +
    file +
    ', resolve(spec) { const path = require("node:path"); const { pathToFileURL } = require("node:url"); return pathToFileURL(path.resolve(' +
    dir +
    ', String(spec))).href; }, env: process.env };';
  return code.replaceAll(IMPORT_META_PLACEHOLDER, binder);
}

function resolveRegistryKey(fromFile, spec, registry) {
  if (registry.has(spec)) return spec;
  const candidates = [];
  if (path.isAbsolute(spec)) {
    candidates.push(path.normalize(spec));
  } else if (spec.startsWith('.')) {
    candidates.push(path.normalize(path.resolve(path.dirname(fromFile), spec)));
  } else {
    return undefined;
  }
  for (const candidate of candidates) {
    if (registry.has(candidate)) return candidate;
    for (const ext of ['', '.ts', '.tsx', '.js', '.jsx', '.mjs', '.cjs', '.mts', '.cts', '.json']) {
      const withExt = ext === '' ? candidate : candidate + ext;
      if (registry.has(withExt)) return withExt;
    }
    const ext = path.extname(candidate);
    if (ext === '.cjs') {
      const cts = candidate.slice(0, -4) + '.cts';
      if (registry.has(cts)) return cts;
    }
    if (ext === '.mjs') {
      const mts = candidate.slice(0, -4) + '.mts';
      if (registry.has(mts)) return mts;
    }
  }
  return undefined;
}
