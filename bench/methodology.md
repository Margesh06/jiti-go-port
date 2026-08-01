# Benchmark methodology

## Machine

- CPU / RAM / OS: _fill at kickoff_
- Go version / Node version: _fill_
- Governor / background load: note if uncontrolled

## Workload (jiti-go default)

Reuse shapes from upstream `test/bench/input.ts` where possible.

| Case | Description |
|------|-------------|
| Cold init | `createRouter` + add N routes |
| Lookup | M finds over static / param / wildcard mix |
| Throughput | lookups/sec |
| RSS | after load |
| p99 | lookup latency |

## Protocol

1. ≥3 runs; report median + p99 (or mean + p99 — state which).
2. Same workload for **original** (Node `jiti`) and **port** (jiti-go).
3. No cherry-picked only-static benches without saying so.
4. Write machine-readable summary to `results.json`.

## Honesty

Slower port is OK if numbers are real. Hiding regressions scores worse than admitting them.


## Suggested metrics (jiti-go)

1. Cold transform latency (p50/p99) on frozen fixture corpus.
2. Warm / cache-hit latency with `stamp.cache=hit`.
3. Throughput (transforms/s) under N concurrent clients.
4. Daemon RSS after warm corpus.
5. Process startup time to first `hello` reply.
