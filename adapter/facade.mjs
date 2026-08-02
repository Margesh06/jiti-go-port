import { readFileSync, statSync } from 'node:fs';
import { createRequire, isBuiltin } from 'node:module';
import path from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';
import vm from 'node:vm';

import { connect } from './client.mjs';
import { evaluateGraph } from './eval.mjs';
import {
  asSyntheticModule,
  hasVmModules,
  preserveModuleShape,
} from './eval-helpers.mjs';

const facadePath = fileURLToPath(import.meta.url);
const nodeRequire = createRequire(import.meta.url);
const moduleStamps = new WeakMap();
const openFacades = new Set();

process.once('beforeExit', () => {
  for (const facade of openFacades) {
    facade.close();
  }
});

assertFacadeResolution();

// Matches `require("spec")` in emitted CJS code — used only to find bare
// (npm-package) specifiers worth probing, not as a general module-graph
// walker (that's the Go importer's job).
const bareRequirePattern = /\brequire\(\s*["']([^"']+)["']\s*\)/g;

/**
 * True if any bare `require(...)` target in `code` is a pure-ESM npm
 * package — one Node can only load via `import()`, never synchronously
 * (`ERR_REQUIRE_ESM`, or `ERR_PACKAGE_PATH_NOT_EXPORTED` when the
 * package's `exports` map defines an `import` condition but no `require`
 * one). A CJS-format entry containing one can never satisfy it
 * synchronously — the same underlying problem as an ESM-format *sibling*,
 * but bare packages aren't visible to the Go importer's graph at all (it
 * only walks relative/absolute specifiers), so only Node itself, via this
 * probe, can tell. Executes each candidate's top-level code as a side
 * effect of probing; safe here because Node's own require cache makes it
 * idempotent — the real evaluation later reuses the same cached module
 * rather than re-running it.
 */
function hasUnrequirableBareDependency(code, entryPath) {
  const probe = createRequire(entryPath);
  const seen = new Set();
  for (const match of code.matchAll(bareRequirePattern)) {
    const spec = match[1];
    if (seen.has(spec) || spec.startsWith('.') || path.isAbsolute(spec)) {
      continue;
    }
    seen.add(spec);
    if (isBuiltin(spec)) continue;
    try {
      probe(spec);
    } catch (error) {
      if (
        error?.code === 'ERR_REQUIRE_ESM' ||
        error?.code === 'ERR_PACKAGE_PATH_NOT_EXPORTED'
      ) {
        return true;
      }
    }
  }
  return false;
}

// Specifiers with these extensions need jiti-go's own transform (type
// stripping, JSX) — a .mjs entry that statically imports one can't be
// native-passthrough-eligible even if its own syntax parses fine natively.
const transformNeededSpecPattern = /\bfrom\s*["']([^"']+\.(?:ts|tsx|mts|cts|jsx))["']/;

/**
 * True if `absolutePath` (a .mjs file) can safely run via genuine native
 * `import()`, bypassing jiti-go's own sandbox entirely: real jiti
 * delegates a file's *entire* execution to native Node when it needs no
 * transformation, not just its own import results wrapped differently.
 * Checks without ever executing the file, so a negative result never
 * risks double side effects from a partial native run before falling back:
 *   1. Rejects if it statically imports anything needing jiti-go's own
 *      transform, regardless of the entry's own syntax.
 *   2. Parses (constructs but never links/evaluates) as a
 *      `vm.SourceTextModule` — catches any syntax native Node can't
 *      handle, not just TypeScript-specific syntax, without running a
 *      single line of the file's code.
 */
function isNativePassthroughEligible(absolutePath, source) {
  if (!hasVmModules()) return false;
  if (transformNeededSpecPattern.test(source)) return false;
  try {
    const parsedOnly = new vm.SourceTextModule(source, {
      identifier: pathToFileURL(absolutePath).href,
    });
    return Boolean(parsedOnly);
  } catch {
    return false;
  }
}

class JitiFacade {
  constructor(id, options) {
    this.root = rootFromID(id);
    this.options = options.tsconfigPaths
      ? { ...options, aliases: { ...tsconfigAliases(this.root), ...options.aliases } }
      : options;
    this.virtualModules = normalizeVirtualModules(options.virtualModules);
    this.connection = undefined;
    this.connectionPromise = undefined;
    this.closed = false;
    openFacades.add(this);
  }

  get stamp() {
    return this.connection?.pinnedStamp;
  }

  async transform(source, options = {}) {
    if (typeof source !== 'string') {
      throw new TypeError('jiti-go transform source must be a string');
    }
    if (!options || typeof options !== 'object' || Array.isArray(options)) {
      throw new TypeError('jiti-go transform options must be an object');
    }

    const filename = requestPath(this.root, options.filename ?? options.path ?? 'inline.ts');
    const response = await this.send({ op: 'transform', path: filename, root: this.root, source });
    return { ...response.result, stamp: response.stamp };
  }

  async import(id, opts = {}) {
    if (this.virtualModules.has(id)) {
      return unwrapDefault(this.virtualModules.get(id), opts);
    }
    if (isBuiltin(id)) {
      return unwrapDefault(nodeRequire(id), opts);
    }
    // A file needing zero transformation gets its entire execution
    // delegated to native Node by real jiti — not just its own import
    // results wrapped differently. .mjs is Node's own hard native-ESM
    // marker (never TypeScript, by npm/Node convention). Eligibility is
    // checked without ever executing the file, so an ineligible result
    // never risks double side effects from a partial native run before
    // falling back to the normal pipeline below.
    if (typeof id === 'string' && id.endsWith('.mjs')) {
      const absoluteID = path.isAbsolute(id) ? id : path.resolve(this.root, id);
      let source;
      try {
        source = readFileSync(absoluteID, 'utf8');
      } catch {
        source = undefined;
      }
      if (source !== undefined && isNativePassthroughEligible(absoluteID, source)) {
        const namespace = await import(pathToFileURL(absoluteID).href);
        preserveModuleShape.add(namespace);
        return unwrapDefault(namespace, opts);
      }
    }

    let response = await this.send({ op: 'import', path: requestPath(this.root, id), root: this.root });
    // A bare require() target only loadable via import() (pure ESM) can
    // never resolve synchronously from CJS-format code — retry once,
    // asking the daemon to force ESM emission instead.
    if (
      response.result.format !== 'esm' &&
      hasUnrequirableBareDependency(response.result.code, response.result.path)
    ) {
      response = await this.send({
        op: 'import',
        path: requestPath(this.root, id),
        root: this.root,
        forceESM: true,
      });
    }

    const { code, path: filename, format, modules, entryPromoted } = response.result;
    const exports = await evaluateGraph({
      entryPath: filename,
      entryCode: code,
      entryFormat: format,
      modules,
      entryPromoted: Boolean(entryPromoted),
    });
    // The public .import() API returns real ESM namespace semantics —
    // ESM-format entries already are one (from evaluateGraph); CJS-format
    // entries get wrapped into a genuine Module namespace here too, rather
    // than exposing the bare CJS exports object with no Module tag/shape.
    // Falls back to the plain exports object when --experimental-vm-modules
    // isn't available (a harness embedding the facade directly without
    // re-execing with the flag) — a plain object is still a correct, if
    // less upstream-faithful, result.
    const namespace =
      format !== 'esm' && hasVmModules()
        ? (await asSyntheticModule(exports)).namespace
        : exports;
    preserveModuleShape.add(namespace);
    recordStamp(namespace, response.stamp);
    return unwrapDefault(namespace, opts);
  }

  /** `jiti(id)`. Virtual ids and builtins are sync; real files need the daemon. */
  require(id) {
    if (typeof id !== 'string' || id.length === 0) {
      throw new TypeError('jiti-go require id must be a non-empty string');
    }
    if (this.virtualModules.has(id)) {
      return this.virtualModules.get(id);
    }
    if (!isBuiltin(id)) {
      throw new Error(
        `UNSUPPORTED_OP: jiti-go has no synchronous require for "${id}"; use jiti.import()`,
      );
    }
    return nodeRequire(id);
  }

  close() {
    this.closed = true;
    openFacades.delete(this);
    if (this.connection) {
      this.connection.close();
    }
  }

  async send(request) {
    if (this.closed) {
      throw new Error('jiti-go facade is closed');
    }
    const client = await this.client();
    return client.request(request);
  }

  async client() {
    if (!this.connectionPromise) {
      this.connectionPromise = connect(this.options).then((connection) => {
        this.connection = connection;
        if (this.closed) {
          connection.close();
          throw new Error('jiti-go facade is closed');
        }
        return connection;
      });
    }
    return this.connectionPromise;
  }
}

export function createJiti(id, options = {}) {
  if (typeof id !== 'string' && !(id instanceof URL)) {
    throw new TypeError('jiti-go createJiti id must be a path or file URL');
  }
  if (!options || typeof options !== 'object' || Array.isArray(options)) {
    throw new TypeError('jiti-go createJiti options must be an object');
  }
  return callableFacade(new JitiFacade(id, options));
}

export default createJiti;

/** Upstream `createJiti` returns a callable, so the frozen suite calls `jiti(id)`. */
function callableFacade(facade) {
  const jiti = (id) => facade.require(id);
  jiti.transform = (source, options) => facade.transform(source, options);
  jiti.import = (id, opts) => facade.import(id, opts);
  jiti.close = () => facade.close();
  Object.defineProperty(jiti, 'stamp', { get: () => facade.stamp });
  return jiti;
}

/**
 * Anti-cheat: the bare specifier "jiti" must resolve to this facade, never
 * to a real installed npm jiti — a silent fallback there would make failing
 * Go code look like it passed. Uses Node's own self-referencing-package
 * resolution (this module's nearest package.json declares name "jiti"), so
 * it holds regardless of what else is installed elsewhere in node_modules.
 */
function assertFacadeResolution() {
  let resolved;
  try {
    resolved = nodeRequire.resolve('jiti');
  } catch {
    throw new Error('jiti-go anti-cheat: "jiti" does not resolve to the facade');
  }
  if (resolved !== facadePath) {
    throw new Error('jiti-go anti-cheat: "jiti" resolved outside the adapter');
  }
}

/**
 * Synchronously discovers the nearest tsconfig.json walking up from
 * startDir and flattens its `compilerOptions.paths` (tsconfig's own
 * one-prefix-to-many-targets shape, since a path can list fallback
 * candidates) into the single-target `{prefix: target}` map
 * resolve.Manager's alias rewriting expects — taking each entry's first
 * target, since a fallback list's later entries exist for cases the first
 * one doesn't resolve, which is exactly the kind of runtime resolution
 * decision the daemon's own extension/file probing already makes.
 */
function tsconfigAliases(startDir) {
  let dir = startDir;
  for (;;) {
    const candidate = path.join(dir, 'tsconfig.json');
    try {
      const config = JSON.parse(readFileSync(candidate, 'utf8'));
      const paths = config?.compilerOptions?.paths;
      if (paths && typeof paths === 'object') {
        const aliases = {};
        for (const [prefix, targets] of Object.entries(paths)) {
          const first = Array.isArray(targets) ? targets[0] : targets;
          if (typeof first === 'string') aliases[prefix] = first;
        }
        return aliases;
      }
      return {};
    } catch {
      // Not found here — keep walking up, unless we've hit the filesystem
      // root (parent === dir).
    }
    const parent = path.dirname(dir);
    if (parent === dir) return {};
    dir = parent;
  }
}

function rootFromID(id) {
  const resolvedID = id instanceof URL || id.startsWith('file:') ? fileURLToPath(id) : path.resolve(id);
  try {
    if (statSync(resolvedID).isDirectory()) {
      return resolvedID;
    }
  } catch {
    // A module id may name a not-yet-created file; its parent is still the root.
  }
  return path.dirname(resolvedID);
}

function requestPath(root, value) {
  if (typeof value !== 'string' || value.length === 0 || value.includes('\0')) {
    throw new TypeError('jiti-go module path must be a non-empty string');
  }
  if (!path.isAbsolute(value)) {
    return value;
  }
  return path.relative(root, value);
}

function normalizeVirtualModules(virtualModules) {
  if (virtualModules === undefined) {
    return new Map();
  }
  if (virtualModules === null || typeof virtualModules !== 'object' || Array.isArray(virtualModules)) {
    throw new TypeError('jiti-go virtualModules option must be an object');
  }
  return new Map(Object.entries(virtualModules));
}

function unwrapDefault(exports, opts) {
  if (
    opts &&
    opts.default === true &&
    exports !== null &&
    typeof exports === 'object' &&
    'default' in exports
  ) {
    return exports.default;
  }
  return exports;
}

function recordStamp(exports, stamp) {
  if ((exports !== null && typeof exports === 'object') || typeof exports === 'function') {
    moduleStamps.set(exports, stamp);
  }
}

/** Daemon stamp for an evaluated module, or `undefined` for virtual/builtins. */
export function stampOf(exports) {
  return moduleStamps.get(exports);
}
