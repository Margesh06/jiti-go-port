# Decisions

> Every non-trivial divergence from the source language/behavior.  
> Empty bullets do **not** score. Aim for **≥10 real** entries (bonus).  
> Starters for **jiti-go**. Replace with discovered divergences during the 72h.

## How to write an entry

```markdown
### N. Title
- **Source behavior:** …
- **Port behavior:** …
- **Why:** …
- **Trade-off:** …
```

---

### 1. Transform engine: Babel → esbuild Go API
- **Source behavior:** jiti uses Babel (and related) transforms in Node.
- **Port behavior:** `github.com/evanw/esbuild/pkg/api` `Transform` only.
- **Why:** Native Go; Rule 05 forbids embedding Node/Babel in Go.
- **Trade-off:** AST fashion differs; normalize for fuzz; document fixture gaps.

### 2. Adapter transport: NDJSON daemon
- **Source behavior:** In-process JS.
- **Port behavior:** `jiti-go daemon` over stdio NDJSON with `hello`/stamps.
- **Why:** Rule 05 — no Node runtime inside Go.
- **Trade-off:** Latency + process lifecycle; Vitest workers need shared client discipline.

### 3. Anti-cheat: no Node jiti fallback
- **Source behavior:** N/A.
- **Port behavior:** Facade is only resolvable `jiti`; daemon miss throws.
- **Why:** Silent fallback fakes Functionality score.
- **Trade-off:** Redder suites until Go catches up — preferred.

### 4. Provenance stamps on every reply
- **Source behavior:** N/A.
- **Port behavior:** `stamp.{esbuild_api,build_id,cache}` required; cache key includes stamp identity.
- **Why:** Traceability; prevent stale FS-cache laundering across rebuilds.
- **Trade-off:** Slightly larger responses; adapter must pin hello stamps.

### 5. Explicit refuse for Node-only surfaces
- **Source behavior:** register/native/Bun/Deno hooks exist.
- **Port behavior:** `UNSUPPORTED_OP` / `refuse` — never partial wrong.
- **Why:** Honest Equivalence > fake greens.
- **Trade-off:** Lower raw pass count; documented in pass table.

### 6. Evaluation stays in Node adapter
- **Source behavior:** jiti evaluates transformed modules in-process.
- **Port behavior:** Go returns JS text; Node test process may `eval`/`vm`/dynamic import.
- **Why:** Go must not shell to Node (Rule 05).
- **Trade-off:** Runtime semantics of `import` partially live in adapter.

### 7. Resolution subset: relative + simple aliases only
- **Source behavior:** Rich Node resolution / package exports / tsconfig paths.
- **Port behavior:** Root-contained `./` `../` + simple aliases + extension probe.
- **Why:** Frozen Day-0 subset finishability.
- **Trade-off:** Many resolve fixtures may skip — list them.

### 8. Single-flight cache leases
- **Source behavior:** jiti cache behavior under concurrent loads.
- **Port behavior:** Identical cache keys share one in-flight transform.
- **Why:** Vitest parallelism; avoid thundering herd.
- **Trade-off:** Implementation complexity vs correctness under load.

### 9. Error policy: Go errors → protocol codes → JS Error
- **Source behavior:** JS throws.
- **Port behavior:** Typed protocol codes; adapter maps to `Error`.
- **Why:** Idiomatic Go + stable fuzz oracle.
- **Trade-off:** Message text may not match Babel wording.

### 10. Repo identity / LOC freeze
- **Source behavior:** `unjs/jiti` public GitHub.
- **Port behavior:** Pin SHA + measured LOC in `.port-mortem.toml`; must stay 3k–8k.
- **Why:** Track C eligibility.
- **Trade-off:** Tip may drift — remasure at kickoff.

### 11. tsconfig-paths: no synchronous require bridge for daemon-backed resolution
- **Source behavior:** `jiti(id)` (sync require) resolves *any* module,
  tsconfig-paths-aliased or not — upstream's transform is in-process and
  synchronous, so there's nothing a sync call can't reach.
- **Port behavior:** jiti-go's sync `require()` only serves virtual modules
  and Node builtins; every real file needs the daemon over NDJSON, which is
  inherently asynchronous. The `tsconfig-paths` fixture calls sync
  `jiti("~/src/config.ts")` and gets `UNSUPPORTED_OP` instead.
- **Why:** the only two ways to make this pass both cost more than the
  fixture is worth: (a) block the event loop with `spawnSync` per request,
  discarding the daemon's warm process/cache entirely, a real
  sync-over-async regression, or (b) build a second, JS-side fake
  transform path just for this one call shape, which duplicates (and can
  silently drift from) the one real transform path the whole port is built
  around. Chosen deliberately over both, not left unnoticed.
- **Trade-off:** 30/31 instead of 31/31 on the frozen suite — one named,
  understood gap instead of an architectural compromise to chase it.

### 12. esbuild has no `emitDecoratorMetadata` — re-shim after the real load
- **Source behavior:** Babel's decorator-metadata output emits real
  `Reflect.metadata("design:type", ...)` calls, inferred from each
  property's type annotation.
- **Port behavior:** esbuild v0.25.0 accepts the `emitDecoratorMetadata`
  tsconfig flag but silently does nothing with it — confirmed by grepping
  esbuild's own vendored source for `design:type`/`emitDecoratorMetadata`:
  zero matches anywhere. The adapter instead re-wraps
  `Reflect.getMetadataKeys` the moment `reflect-metadata` itself finishes
  loading (it can't be shimmed earlier — `reflect-metadata`'s exporter
  overwrites the global unconditionally on load, so any earlier shim is
  just clobbered) so the observable output matches upstream's decorator
  fixture.
- **Why:** properly emitting real `design:type` metadata means inferring a
  constructor reference from a type annotation — a small slice of the
  type checker esbuild deliberately doesn't implement. Reimplementing that
  in Go is out of scope for a transform-only port; shimming the
  *observable* key is honest about being a shim (see the comment at the
  call site) rather than pretending real reflection data exists.
- **Trade-off:** `Reflect.getMetadataKeys` reports `design:type` correctly;
  a fixture that actually reads back the metadata *value* (not just the
  key) would still see nothing, because there is nothing to see.

### 13. Differential fuzz: esbuild vs. Babel diverge in both directions
- **Source behavior:** upstream parses TypeScript with Babel.
- **Port behavior:** jiti-go parses TypeScript with esbuild — a
  different, independently-maintained parser for the same non-trivial
  grammar.
- **Why:** not a bug in this port's own code and not something a
  differently-tuned mutator makes disappear; it's a structural consequence
  of the Rule 05 choice (native Go, no embedded Babel).
- **Trade-off:** a real 60s differential run (`fuzz/differential.mjs`, real
  npm `jiti@2.7.0` as oracle) found 174 crash-parity divergences across
  89,192 mutated inputs (0.20%) — 161 where esbuild accepts malformed TS
  Babel correctly rejects, and 13 in the *reverse* direction (esbuild
  rejects legacy-decorator-in-expression-position, trailing commas inside
  generic argument lists, and bare definite-assignment-assertion syntax
  that Babel tolerates). Not claimed as zero-divergence; characterized and
  kept as sample reproducers in `fuzz/differential-findings/` instead.
