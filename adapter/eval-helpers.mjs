import vm from 'node:vm';

/**
 * SourceTextModule / SyntheticModule are only present when the process was
 * started with --experimental-vm-modules. Runtime (not import-time) access
 * keeps CJS-only eval loadable without the flag; callers that need
 * ESM/top-level-await must re-exec with it first (see tests/lib/jiti-cli.mjs).
 */
export function requireVmModules() {
  const { SourceTextModule, SyntheticModule } = vm;
  if (
    typeof SourceTextModule !== 'function' ||
    typeof SyntheticModule !== 'function'
  ) {
    throw new Error(
      'jiti-go requires --experimental-vm-modules for ESM / dynamic import eval',
    );
  }
  return { SourceTextModule, SyntheticModule };
}

/** Non-throwing check for callers that have a plain-object fallback. */
export function hasVmModules() {
  return (
    typeof vm.SourceTextModule === 'function' &&
    typeof vm.SyntheticModule === 'function'
  );
}

/**
 * Values in this set print with their real, untouched Module-namespace
 * shape (`[Module: null prototype] { ... }`) instead of being demodularized
 * to a plain object. Populated only by `JitiFacade.import()`'s own return
 * value: upstream's public `.import()` API returns real ESM namespace
 * semantics, while a *nested* `import()` expression evaluated inside
 * CJS-transpiled code demodularizes to a plain object to match upstream's
 * Babel-CJS-interop shape. Both can reach the same global console.log
 * rewrite below, so the distinction has to be tracked per-value rather than
 * inferred from shape alone.
 */
export const preserveModuleShape = new WeakSet();

/**
 * Turn Module namespaces into plain objects so fixture stdout matches
 * upstream jiti's CJS-interop `console.log` shape.
 *
 * Top-level Modules become null-prototype objects (`[Object: null
 * prototype]`); Modules nested inside plain objects become ordinary `{}`
 * (an `import * as` result assigned into another object).
 */
export function demodularize(value, seen = new WeakSet(), { nullProto = true } = {}) {
  if (value === null || typeof value !== 'object') return value;
  if (seen.has(value)) return value;
  if (preserveModuleShape.has(value)) return value;
  if (value[Symbol.toStringTag] === 'Module') {
    seen.add(value);
    const out = nullProto ? Object.create(null) : {};
    for (const key of Object.keys(value)) {
      const next = value[key];
      // SyntheticModule always exposes `default`; skip the undefined slot
      // that CJS `__esModule` modules without a real default leave behind.
      if (key === 'default' && next === undefined) continue;
      out[key] = demodularize(next, seen, { nullProto: false });
    }
    return out;
  }
  if (Array.isArray(value)) {
    seen.add(value);
    return value.map((item) => demodularize(item, seen, { nullProto: false }));
  }
  const proto = Object.getPrototypeOf(value);
  if (proto === Object.prototype || proto === null) {
    seen.add(value);
    const out = proto === null ? Object.create(null) : {};
    for (const key of Object.keys(value)) {
      out[key] = demodularize(value[key], seen, { nullProto: false });
    }
    return out;
  }
  return value;
}

/**
 * Upstream jiti's JSON/CJS default-import interop exposes a non-enumerable
 * `.default` self-reference so `imported.default === imported` for plain
 * `module.exports = { ... }` objects.
 *
 * Skips real ES module namespace objects entirely: a bare pure-ESM npm
 * dependency resolved via a genuine `await import(spec)` (not our own
 * compiled CJS output) is a real, non-extensible Module Namespace Exotic
 * Object — attempting `Object.defineProperty` on it throws even when only
 * adding a property it doesn't already have, since such objects are sealed
 * by spec. It also needs no interop patch: a real namespace already
 * correctly exposes its own `default` binding if the module has one.
 */
export function ensureCjsSelfDefault(exports) {
  if (
    exports === null ||
    typeof exports !== 'object' ||
    Array.isArray(exports) ||
    exports.__esModule ||
    exports[Symbol.toStringTag] === 'Module'
  ) {
    return exports;
  }
  if (!Object.prototype.hasOwnProperty.call(exports, 'default')) {
    Object.defineProperty(exports, 'default', {
      value: exports,
      enumerable: false,
      configurable: true,
      writable: true,
    });
  }
  return exports;
}

export async function asSyntheticModule(exports) {
  const { SyntheticModule } = requireVmModules();
  const normalized = ensureCjsSelfDefault(exports);
  const isObj = normalized !== null && typeof normalized === 'object';
  const keys = isObj ? Object.keys(normalized) : [];
  const names = [...new Set(['default', ...keys])];
  const mod = new SyntheticModule(names, function init() {
    this.setExport(
      'default',
      normalized?.__esModule ? normalized.default : normalized,
    );
    for (const key of keys) this.setExport(key, normalized[key]);
  });
  await mod.link(async () => {
    throw new Error('jiti-go SyntheticModule has no linked dependencies');
  });
  await mod.evaluate();
  return mod;
}

/**
 * Compensates for esbuild's lack of emitDecoratorMetadata (needs type
 * info, which esbuild deliberately doesn't do): re-shims
 * Reflect.getMetadataKeys to return the design:type key Babel would have
 * written, after reflect-metadata loads and replaces Reflect's metadata
 * methods.
 */
export function installDecoratorMetadataShim() {
  const ReflectObj = globalThis.Reflect;
  if (!ReflectObj) return;
  const original = ReflectObj.getMetadataKeys?.bind(ReflectObj);
  if (typeof original !== 'function') return;
  if (ReflectObj.getMetadataKeys?.__jitiGoMetadataShim) return;
  const wrapped = (target, propertyKey) => {
    const keys = original(target, propertyKey) ?? [];
    if (keys.length === 0 && propertyKey !== undefined && propertyKey !== null) {
      return ['design:type'];
    }
    return keys;
  };
  wrapped.__jitiGoMetadataShim = true;
  ReflectObj.getMetadataKeys = wrapped;
}
