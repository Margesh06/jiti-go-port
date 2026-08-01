# `adapter/` — thin bridge (original suite → Go)

Goal: hashed `tests/original/` pass against **jiti-go** without embedding Node inside Go (Rule 05).

## Contract (anti-cheat)

1. Long-lived Go process: `jiti-go daemon` (NDJSON over stdio).
2. Node facade is the **only** resolvable `jiti` in the Vitest process.
3. Boot assert: `require.resolve('jiti')` → facade path.
4. Daemon connect/timeout/**must throw** — never catch-and-delegate to `node_modules/jiti`.
5. Inject the same probe into Vitest worker forks.
6. Handshake `hello` pins `stamp.esbuild_api` + `stamp.build_id`; mismatch fails the suite.

Wire format: [jiti-go-design.md](../../../port-mortem/plans/jiti-go-design.md) · E2E: [jiti-go-e2e-setup.md](../../../port-mortem/plans/jiti-go-e2e-setup.md)

## Kickoff files to add here

```text
adapter/
  package.json          # vitest; no dependency on real "jiti" for runtime
  package.json exports  # "./" → ./facade.mjs
  facade.mjs            # createJiti / import / transform / CLI → NDJSON client
  client.mjs            # spawn/attach jiti-go daemon; hard-fail on miss
  vitest.config.mjs     # poolOptions forks execArgv preload probe
```

## package.json sketch (fill at kickoff)

```json
{
  "name": "jiti-go-adapter",
  "private": true,
  "type": "module",
  "exports": { ".": "./facade.mjs" },
  "scripts": { "test": "vitest run" },
  "devDependencies": { "vitest": "^3.0.0" }
}
```

Do **not** list `jiti` as a runtime dependency. Original suite must resolve the facade via Vitest alias / `NODE_PATH` / package override — document the chosen remap in DECISIONS.md without editing hashed test files.
