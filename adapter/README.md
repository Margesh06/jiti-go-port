# `adapter/` — thin bridge (original suite → Go)

Goal: hashed `tests/original/` pass against **jiti-go** without embedding Node inside Go (Rule 05).

## Contract (anti-cheat)

1. Long-lived Go process: `jiti-go daemon` (NDJSON over stdio) — `client.mjs`.
2. `adapter/package.json` declares `"name": "jiti"`, so Node's own
   package-self-reference resolution makes the bare specifier `"jiti"`
   resolve to `facade.mjs` from anywhere inside this repo — the only
   resolvable `jiti` there is.
3. Boot assert: `facade.mjs`'s own module-level `assertFacadeResolution()`
   calls `require.resolve('jiti')` and throws unless it lands back on
   itself — runs once per process, and again per Vitest worker via
   `vitest.setup.mjs`.
4. Daemon connect/timeout/stamp-mismatch all **throw** — `client.mjs` never
   catches and silently falls back to anything else. Verified directly in
   `smoke.test.mjs` (dead daemon, stamp drift, and no-response-ever cases).
5. `client.mjs`'s handshake `hello` pins `stamp.esbuild_api` +
   `stamp.build_id`; every later response is checked against that pin, and
   a mismatch fails the whole session rather than serving stale output.

## What's actually here

```text
adapter/
  package.json        # name: "jiti" (the anti-cheat premise); no runtime dep on real jiti
  client.mjs           # DaemonClient: spawn/attach jiti-go daemon, stamp pinning, idle-unref
  eval-helpers.mjs      # vm-modules gating, Module-namespace demodularize, decorator-metadata shim
  eval.mjs             # evaluateGraph(): vm.SourceTextModule (ESM) / compileFunction (CJS)
  facade.mjs           # createJiti(): transform/import/require, native-passthrough, anti-cheat
  smoke.test.mjs       # node --test: 10 cases covering every anti-cheat guarantee above
  vitest.setup.mjs     # imports facade.mjs once per Vitest worker, so a broken resolution fails loudly and early
```

`vitest.config.mjs` (repo root) aliases the bare specifier `jiti` and the
frozen suite's own `../lib/jiti.mjs` import to `adapter/facade.mjs`, and
loads `adapter/vitest.setup.mjs` before any test file runs.

Do **not** list `jiti` as a runtime dependency anywhere in this repo — the
anti-cheat premise depends on there being no other package by that name for
Node to find.
