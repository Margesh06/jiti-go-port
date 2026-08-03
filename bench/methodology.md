# Benchmark methodology

## Machine

- CPU / RAM: Apple M1, 16 GB
- OS: macOS 26.5.1 (build 25F80)
- Go version: go1.26.5 darwin/arm64 (go.mod's `go 1.22` is the minimum
  language version, not the toolchain that actually ran this)
- Node version: v20.20.1
- Governor / background load: laptop, no explicit CPU governor pinning, no
  other CPU-heavy process running during the measured runs

## Workload

Cold and warm paths through the same three collaborators the daemon uses
per request (`resolve.Manager` → `transform.Manager` → `cache.Manager`),
against a real corpus file (`tests/original/fixtures/typescript/decorators.ts`
— decorator-heavy, the most syntax-transform work per byte in the frozen
corpus) rather than a synthetic snippet:

| Case | Description | Source |
|------|-------------|--------|
| Cold transform | `transform.Manager.Transform` alone, no cache layer, every call a real esbuild invocation | `internal/transform/bench_test.go` |
| Cache-hit ("warm") | `importer.Manager.Import` after one priming call, so every measured call is a pure cache lookup | `internal/importer/bench_test.go` |
| Throughput | back-to-back cache-hit `Import` calls over a fixed 2s window | ad hoc script, see below |
| Startup | wall-clock from `spawn(bin/jiti-go daemon)` to the first parsed NDJSON reply | ad hoc script, see below |
| RSS | daemon process RSS (`ps -o rss=`) after a small warm-up batch of real imports | ad hoc script, see below |
| Concurrency soak | N independent daemon connections (mirroring N parallel Vitest workers) each firing concurrent transform+import request pairs for a sustained window, checked for response/request cross-talk, not just crashes | `bench/concurrency-soak.mjs` (`make bench-concurrency`) |

`go test -bench` (via `make bench` / `npm run bench`) covers cold and warm
latency continuously as regression benchmarks; throughput/startup/RSS were
measured once via short one-off scripts (not committed — they just drive
the same public `internal/*` APIs the daemon itself uses) to fill in
`results.json`, since those three aren't naturally expressed as a
`testing.B` loop. `bench/concurrency-soak.mjs` *is* committed and reusable
directly, since — unlike the single-shot ad hoc scripts above — a
concurrency soak's whole value is being re-run, not just measured once.

## Protocol

1. `go test ./internal/transform ./internal/importer -bench=. -benchtime=2s -count=3` — median across 3 runs; percentiles for the ad hoc metrics come from 2000 (cold) / 2s-window (warm) samples, sorted, indexed at p50/p99.
2. No cross-runtime comparison here: this file only benchmarks jiti-go's own Go-side transform/cache path (the fair original-vs-port comparison target — `createRouter`-style routing throughput — belongs to a *different* upstream project's benchmark shape and does not apply to jiti; jiti has no router).
3. No cherry-picked only-easy benches: the fixture used (`decorators.ts`) is the single heaviest transform in the corpus, not the lightest.
4. Machine-readable summary: `results.json`.

## Honesty

Slower is OK if the numbers are real. One number was deliberately *not*
used: the very first daemon spawn on this machine measured `startup_ms ≈
645` — a one-time macOS Gatekeeper scan of a freshly-built, unsigned
binary, not the daemon's own startup cost. Four subsequent spawns of the
same binary measured 5.97–6.48ms; `results.json` reports that steady-state
number, and this paragraph is the disclosure of the number it replaced.

## Metrics measured

1. Cold transform latency (p50/p99) on frozen fixture corpus. ✓
2. Warm / cache-hit latency with `stamp.cache=hit`. ✓
3. Throughput (transforms/s) under sequential warm calls. ✓ single-client
   (`BenchmarkImportWarm`); concurrent-client throughput and correctness
   under load. ✓ see `concurrency-soak-log.txt` — 8 concurrent daemon
   connections, 30s real run, 20,983 request rounds (41,966 individual
   requests), **zero** cross-talk or errors.
4. Daemon RSS after warm corpus. ✓
5. Process startup time to first `hello` reply. ✓

## jiti vs jiti-go (oracle comparison)

Everything above benchmarks jiti-go's own Go-side path in isolation. This
section is the one direct, same-machine, same-session, same-fixture
comparison against the real npm `jiti@2.7.0` oracle already used for
differential fuzzing (`fuzz/differential.mjs`) — Apple M1, macOS 26.5.1,
Node v20.20.1, go1.26.5 darwin/arm64, fixture
`tests/original/fixtures/typescript/decorators.ts` on both sides. Raw
numbers live in `results.json`'s `oracle_comparison` key.

| Metric | jiti (real, Node/Babel) | jiti-go (Go daemon) | Delta |
|---|---|---|---|
| Process ready → first useful transform | 77.8ms (median of 5 steady-state spawns) | 4.8ms (median of 5 steady-state spawns to `hello`) | jiti-go ~16x faster |
| Resident memory (RSS) after warm corpus | 112.0MB | 19.19MB | jiti-go ~5.8x lower |
| Cold transform latency, p50 | 0.024ms | 0.267ms | real jiti ~11x faster |
| Cold transform latency, p99 | 0.135ms | 0.876ms | real jiti ~6.5x faster |
| Cold transform throughput (sequential, 2s window) | 45,907 ops/s | 2,606 ops/s | real jiti ~17.6x higher |

**This is not a clean sweep, on purpose.** jiti-go wins the two things that
matter for its actual use case — cold-starting once and running lean — and
loses on raw per-call transform throughput on this fixture. Reporting only
the favorable rows would be the cherry-picking this whole methodology
document exists to rule out.

Method notes:

- **Startup/first-transform**: for jiti-go, wall-clock from `spawn(bin/jiti-go
  daemon)` to the first `hello` reply (6 runs, first discarded as a one-time
  spawn outlier — 39ms this run — same pattern as the Gatekeeper-scan note
  above). For real jiti, wall-clock from `node <script>` spawn to one
  completed `.transform()` call on the fixture (6 runs, first discarded —
  229.53ms this run vs. ~78ms steady state). These aren't measuring an
  identical unit of work — jiti's number includes doing one real transform,
  jiti-go's stops at the handshake — but adding jiti-go's own cold p50
  (0.267ms) on top changes nothing at this scale. The bigger asymmetry to
  disclose: jiti-go's daemon pays this cost once per daemon lifetime,
  amortized across an entire build/test run; a Node process using jiti pays
  it on every fresh invocation.
- **Cold transform (p50/p99/throughput)**: real jiti measured via
  `jiti.transform({ source, ts: true, filename })` — the same public API
  already used as the differential-fuzz oracle — called 2000 times
  sequentially with no cache layer involved on either side, sorted samples,
  p50/p99 indices, then a separate back-to-back-calls-in-a-fixed-2s-window
  throughput run. jiti-go measured with the identical protocol directly
  against `transform.Manager.Transform` (one `Manager`, no caching layer,
  every call a real `esbuild` invocation), consistent with the cold-path
  numbers above.
- **Honest, unverified hypothesis for the direction of the cold-transform
  result**: `internal/transform/manager.go`'s `Manager` is deliberately
  stateless — every `Transform` call passes a fresh `TsconfigRaw` JSON
  string into esbuild's Go `api.Transform()`, which has to parse it again
  each time; a warmed Babel/V8 instance amortizes that setup once at
  construction and additionally benefits from V8 JIT specializing a
  call site hit 2000 times in a row, something Go's ahead-of-time compiler
  has no equivalent of. This is a plausible read of the code, not something
  confirmed with a profiler.
- **RSS**: jiti-go daemon RSS via `ps -o rss=` on the actual daemon process
  (same measurement as the RSS row above). Real jiti's RSS is
  `process.memoryUsage().rss` inside the same Node process that loaded
  `jiti`, Babel, and `reflect-metadata` and ran the warm-up batch — a
  same-shape measurement (resident memory of the warmed runtime), not the
  identical mechanism, since jiti has no separate daemon process to `ps`.
