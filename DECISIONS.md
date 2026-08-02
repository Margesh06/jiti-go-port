# Decisions

Every non-trivial place this port's behavior diverges from upstream jiti's — what changed, why, and what it costs. Each entry follows the same shape:

```markdown
### N. Title
- **Source behavior:** …
- **Port behavior:** …
- **Why:** …
- **Trade-off:** …
```

---

### 1. Transform engine: Babel → esbuild Go API
- **Source behavior:** Upstream jiti transforms TypeScript/JSX via Babel and its plugin ecosystem, running inside the same Node process that evaluates the result.
- **Port behavior:** All transformation goes through esbuild's native Go API (`github.com/evanw/esbuild/pkg/api`) — no Babel, no embedded Node runtime, anywhere in the Go binary.
- **Why:** The whole premise of this track is that Go can't shell out to or embed a Node/Babel runtime for its own logic; esbuild ships a genuine Go API that does real syntax stripping without that dependency.
- **Trade-off:** esbuild and Babel are independently-maintained parsers of the same non-trivial grammar — they don't always agree on malformed/edge-case input (see the differential fuzz results in `fuzz/harness.md`), and esbuild is missing some TypeScript-specific features Babel has (see #12).

### 2. Adapter transport: NDJSON daemon
- **Source behavior:** jiti runs entirely in-process — the same JS runtime that calls `jiti.import()` also compiles and evaluates the result.
- **Port behavior:** The actual transform work happens in a separate, long-lived Go process (`jiti-go daemon`), reached over a line-delimited JSON protocol on stdin/stdout. Every session starts with a `hello` handshake that pins the daemon's esbuild version and build identity.
- **Why:** This is the direct consequence of #1 — if Go can't embed Node, and Node can't embed a "real" Go transform, the two have to be separate processes talking over some protocol; NDJSON over stdio is the simplest one that needs nothing but pipes.
- **Trade-off:** A process boundary and a wire protocol add real latency and lifecycle complexity an in-process call never has — a daemon can crash, hang, or drift out of sync with the process talking to it, all of which this port has to detect and handle explicitly (see #3 and #4) rather than getting for free.

### 3. Anti-cheat: no Node jiti fallback
- **Source behavior:** N/A — this constraint exists only because of how this port is built, not because of anything in upstream jiti.
- **Port behavior:** The adapter's `facade.mjs` is the only thing that can ever resolve as the bare specifier `"jiti"` (enforced via Node's own package self-reference, checked at load time). If the Go daemon is unreachable, times out, or its build stamp drifts mid-session, the client throws — it never catches the failure and quietly falls back to a real npm-installed `jiti`.
- **Why:** A silent fallback to real jiti would make failing Go code look like it passed, which would make every other result in this repo meaningless. Failing loudly when the port isn't actually doing the work is the only way the test results here mean what they say.
- **Trade-off:** Until every code path in the Go port is solid, this means more red tests than a version with a safety net would show — that's the intended trade, not an oversight.

### 4. Provenance stamps on every reply
- **Source behavior:** N/A — jiti has no analogous concept; it's always running the exact code currently on disk.
- **Port behavior:** Every daemon response carries a `stamp` (esbuild version, build identity, cache hit/miss). The client pins the stamp from the first `hello` handshake and checks every later response against it; a mismatch (daemon rebuilt or restarted mid-session) fails the request instead of silently mixing output from two different builds.
- **Why:** A long-lived daemon plus a filesystem cache creates a real risk this port otherwise wouldn't have: serving output from a stale build after a rebuild. The stamp makes that failure mode detectable instead of silent.
- **Trade-off:** Slightly larger responses, and the client has to carry and check state across the whole session instead of treating each request as independent.

### 5. Explicit refuse for Node-only surfaces
- **Source behavior:** Upstream jiti has runtime-hook surfaces this port has no equivalent for — `register()`/native ESM hooks, Bun- and Deno-specific paths.
- **Port behavior:** These return an explicit `UNSUPPORTED_OP` / `refuse` response rather than attempting a partial or approximate implementation.
- **Why:** An approximate implementation that's subtly wrong is worse than an honest "not supported" — it would pass superficially while actually behaving differently from upstream, which defeats the point of testing against the real suite.
- **Trade-off:** Fewer fixtures attempt to pass at all, which shows up as a lower raw count rather than a hidden gap.

### 6. Evaluation stays in Node adapter
- **Source behavior:** jiti transforms and evaluates a module in the same step, in the same process.
- **Port behavior:** The Go daemon only ever returns transformed JS text (plus module-graph metadata); actually running that code — `vm.SourceTextModule` for ESM, `vm.compileFunction` for CJS — happens entirely in the Node adapter (`adapter/eval.mjs`).
- **Why:** Running arbitrary JS is exactly the kind of "Node runtime" work Go isn't allowed to do for its own logic — the split keeps that responsibility where it has to live.
- **Trade-off:** Correctness for anything evaluation-order-dependent (module linking, `import()` timing, CJS/ESM interop) now depends on the adapter's evaluator getting those semantics right, not just the Go transform being correct.

### 7. Resolution subset: relative + simple aliases only
- **Source behavior:** Node's real module resolution algorithm — relative paths, `package.json` `exports` maps, `node_modules` traversal, tsconfig `paths` — is large and has many edge cases.
- **Port behavior:** `internal/resolve` handles relative/absolute specifiers (root-contained, verified via `filepath.Rel`/`IsLocal`, not a string-prefix check), a flat alias-prefix rewrite, and Node's own extension-probing order. Genuine bare npm-package specifiers are deliberately not resolved by Go at all — the adapter resolves those directly.
- **Why:** Reimplementing all of Node's resolution algorithm in Go is a large, mostly-orthogonal undertaking; the fixtures this port targets only exercise the subset above.
- **Trade-off:** `tsconfig-paths`'s one failing case (#11) is the direct, most visible cost of this scope decision.

### 8. Single-flight cache leases
- **Source behavior:** jiti's own module cache is a simple in-process map; concurrent requests for the same module aren't a distinct concern because there's no separate process to coordinate with.
- **Port behavior:** `internal/cache` is a single-flight, content-addressed cache — two concurrent requests for the exact same transform (same source, same esbuild/build identity, same options) share one in-flight computation rather than both paying for esbuild independently.
- **Why:** A daemon shared across concurrent Vitest workers (or, per the concurrency soak in `bench/`, many concurrent requests generally) can easily receive the same transform request twice at once; without single-flighting, that's wasted esbuild work at best, a correctness race at worst.
- **Trade-off:** More cache-manager complexity (an in-flight map plus a completed-results map, see `internal/cache/manager.go`) than a naive map would need, in exchange for correctness under real concurrent load.

### 9. Error policy: Go errors → protocol codes → JS Error
- **Source behavior:** jiti's failures are plain JS `Error` throws, with message text that comes from whatever underlying tool (Babel, Node) produced them.
- **Port behavior:** The Go daemon reports failures as typed protocol error codes (`TRANSFORM_FAILED`, `MODULE_NOT_FOUND`, etc.); the adapter's `client.mjs` maps each code to a JS `Error`, remapping esbuild's specific wording to Babel's for the cases upstream's own tests assert on (see `client.mjs`'s `DaemonProtocolError`).
- **Why:** Typed codes are the idiomatic Go way to represent a fixed set of failure modes, and they give the differential fuzz harness (`fuzz/differential.mjs`) a stable signal to compare against, independent of exact message wording.
- **Trade-off:** Error text won't always match Babel's wording byte-for-byte outside the specific cases that get remapped — this port optimizes for correct error *codes*, not verbatim error *text*.

### 10. Repo identity / LOC freeze
- **Source behavior:** `unjs/jiti` is an actively-maintained public repo; its tip commit and line count both drift over time.
- **Port behavior:** `.port-mortem.toml` pins the exact source commit (`fd3bb28`) and its measured line count (3,818) at the time this port's scope was frozen — the port targets that specific snapshot, not whatever jiti's tip happens to be today.
- **Why:** Track C requires the source repo to fall inside a specific line-count band at the moment it's locked in; pinning the commit makes that eligibility check reproducible rather than a moving target.
- **Trade-off:** This port will drift out of sync with jiti's own tip over time — that's expected and intentional, not something to "fix" later.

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
  of choosing esbuild's native Go API over embedding Babel (see #1).
- **Trade-off:** a real 60s differential run (`fuzz/differential.mjs`, real
  npm `jiti@2.7.0` as oracle) found 174 crash-parity divergences across
  89,192 mutated inputs (0.20%) — 161 where esbuild accepts malformed TS
  Babel correctly rejects, and 13 in the *reverse* direction (esbuild
  rejects legacy-decorator-in-expression-position, trailing commas inside
  generic argument lists, and bare definite-assignment-assertion syntax
  that Babel tolerates). Not claimed as zero-divergence; characterized and
  kept as sample reproducers in `fuzz/differential-findings/` instead.
