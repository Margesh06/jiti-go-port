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

## Suggested metrics (jiti-go)

1. Cold transform latency (p50/p99) on frozen fixture corpus. ✓
2. Warm / cache-hit latency with `stamp.cache=hit`. ✓
3. Throughput (transforms/s) under sequential warm calls. ✓ single-client
   (`BenchmarkImportWarm`); concurrent-client throughput and correctness
   under load. ✓ see `concurrency-soak-log.txt` — 8 concurrent daemon
   connections, 30s real run, 20,983 request rounds (41,966 individual
   requests), **zero** cross-talk or errors.
4. Daemon RSS after warm corpus. ✓
5. Process startup time to first `hello` reply. ✓
