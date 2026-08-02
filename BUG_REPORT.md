# Two latent bugs found in `unjs/jiti` (fd3bb28)

Found while hardening this port against the real `jiti` package as an oracle. Both
are genuine, pre-existing correctness bugs in upstream jiti's own source — not in
this port's Go/adapter code, and not the esbuild-vs-Babel parser divergences reported
in `fuzz/harness.md` (those are a difference in *which parser accepts what syntax*;
these two are jiti behaving incorrectly against its own documented contract). Both were
independently reproduced against a fresh clone and build of `unjs/jiti` at the exact
commit this port targets (`fd3bb289b75ed207edfb686d671ed50144f7e90f`), not just read
out of the source.

**Status:** found and verified during this hackathon window; not yet filed upstream as
of this writing. Filing is in progress — this document will be updated with the real
issue link(s) once that's done.

---

## Bug 1: `.import()` suppresses ESM circular TDZ and returns corrupted data

**Trigger:** any circular ESM/TS import graph where a value is read in one module
before another module in the same cycle has finished initializing it.

**Reproduction:**

```js
// a.mjs
import { b } from "./b.mjs";
export const a = "A";
export const fromB = b;
console.log(JSON.stringify({ a, fromB }));
```
```js
// b.mjs
import { a } from "./a.mjs";
export const b = "B" + a;
```

```
$ node --input-type=module -e 'await import("./a.mjs")'
ReferenceError: Cannot access 'a' before initialization      (exit code 1)

$ node lib/jiti-cli.mjs a.mjs
{"a":"A","fromB":"Bundefined"}                                (exit code 0)
```

Native Node correctly rejects this graph with a TDZ error. jiti silently succeeds and
returns corrupted data instead — no error, no warning.

**Root cause:** `tryNative` only defaults to `true` under Bun (`src/options.ts`:
`"Bun" in globalThis`), so under plain Node every ESM module is downleveled through
jiti's Babel CJS transform and evaluated via the `vm`-based CJS path. CommonJS circular
`require()` has no TDZ — a circularly-required module just gets whatever partial
`exports` exists at cycle time (`undefined` for not-yet-assigned properties), never an
error. Running ESM through that machinery inherits CJS's silent partial-exports
behavior for graphs real ESM linking would refuse to evaluate at all.

**Why the existing circular fixture (`test/fixtures/circular/*`) doesn't catch this:**
it only re-exports already-initialized `const` bindings assigned immediately at the top
of each file — nothing depends on a value only available after another module in the
cycle finishes, so it never exercises the TDZ-violating case.

**Why it matters:** circular imports are common in real code (entity/class graphs,
plugin registries, DI containers). `.import()`'s entire premise is mirroring native
`import()`; silently returning corrupted data instead of erroring is worse than a crash
— callers get no signal anything went wrong.

**Verified regression test** (fails on current upstream `main`, both assertions run in
real `node` subprocesses since Vitest's in-process runner doesn't preserve native TDZ
semantics for dynamic `import()`):
1. Sanity check — native `node` on the fixture throws the TDZ error. **Passes.**
2. Regression — `jiti-cli.mjs` on the same fixture must not exit 0 or print corrupted
   output. **Fails** on current `main`, proving the bug.

## Bug 2: `interopDefault`'s caching Proxy (#421) breaks ESM live bindings

**Trigger:** a mutable export re-read after mutation, through jiti's default
`interopDefault: true`.

**Reproduction:**

```js
// counter.mjs
export let counter = 1;
export function increment() { counter++; }
```
```js
const createJiti = require("jiti");
const jiti = createJiti(__filename, { interopDefault: true, fsCache: false, moduleCache: false });
const mod = jiti("./counter.mjs");
console.log(mod.counter);   // 1
mod.increment();
console.log(mod.counter);   // still 1 -- should be 2
```

**Root cause:** commit `a467d31` ("perf(interopDefault): add caching to reduce proxy
overhead by ~2x", #421) added a `Map`-based cache inside the Proxy `interopDefault()`
wraps around every module jiti loads. The cache is never invalidated — the first read
of a property permanently locks in that value. Before this commit, every read did a
fresh `Reflect.get`, correctly re-invoking any getter each time. Since
`interopDefault` defaults to `true`, this silently affects every module jiti loads by
default.

**Why it matters:** jiti's own ESM→CJS transform compiles a mutable export into a live
getter on `exports` — the standard way transpilers preserve ESM live-binding semantics
across module systems. Any real code relying on this through jiti (mutable config
singletons, counters/IDs, feature flags) silently freezes at its first-observed value,
with no error or warning.

**Verified regression test:** an addition to `test/utils.test.ts`
(`describe("jitiInteropDefault")`) wraps a mock module shaped exactly like jiti's real
Babel-CJS output (a live getter plus a mutator) with the real, exported
`jitiInteropDefault`, and asserts the value updates after mutation. **Fails** on current
`main` (`expected 1 to be 2`); verified to pass when the pre-`a467d31` implementation is
swapped in temporarily, confirming the test is sound.

---

Both bugs were verified by cloning `unjs/jiti` fresh, building it (`pnpm install && pnpm
build`), and running the reproductions above against the real built CLI/library — not
inferred from reading source alone.
