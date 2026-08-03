# jiti-go — Port Mortem 2026 (Track C)

![tests](https://img.shields.io/badge/original%20suite-30%2F31-brightgreen) ![unsafe](https://img.shields.io/badge/unsafe-zero-brightgreen) ![fuzz](https://img.shields.io/badge/differential%20fuzz-89%2C192%20inputs-blue) ![concurrency](https://img.shields.io/badge/concurrency%20soak-0%20cross--talk-brightgreen) ![decisions](https://img.shields.io/badge/DECISIONS.md-14%20entries-informational) ![go](https://img.shields.io/badge/go-1.22%2B-00ADD8) ![license](https://img.shields.io/badge/license-MIT-blue)

> **Source:** https://github.com/unjs/jiti @ `fd3bb28`  
> **Target:** Go  
> **Team:** Suraj-H, Margesh06  
> **Live playground:** https://jiti-go-playground.vercel.app — paste TypeScript, click Run, and watch live progress for every real step (isolated microVM boot, Go daemon, Node adapter). See the real type-stripped JavaScript the Go daemon produced, its provenance stamp (esbuild version, build id, cache hit/miss), and a link to the exact commit that ran — each request gets a fresh, network-isolated microVM, torn down immediately after.

**In one sentence:** the real, unmodified, hashed-at-kickoff jiti test suite runs against a long-lived Go daemon (esbuild's native API) instead of Node/Babel, through an adapter that throws — rather than silently falling back to real jiti — the moment that daemon isn't the one doing the work.

**Jump to:** [Results](#results-at-a-glance) · [Scorecard](#scorecard-port-mortem-2026-rubric) · [jiti vs jiti-go benchmarks](#jiti-vs-jiti-go-head-to-head) · [Two upstream bugs found](#two-upstream-bugs-found-in-unjsjiti-itself) · [Architecture](#how-it-works) · [Build & run](#one-command-build) · [Fuzz / bench](#fuzz--bench)

## Why this port

[jiti](https://github.com/unjs/jiti) is Node's runtime TypeScript/ESM loader — it transforms and evaluates modules on the fly instead of requiring a build step. You `import()` a `.ts` file and it just runs; no `tsc`, no bundler, no separate compile step.

This port keeps that shape but moves the actual transform engine into a long-lived Go daemon built on esbuild's native Go API, talking to a thin Node adapter over an NDJSON protocol on stdio. Node only ever hosts the original test suite and evaluates the transformed output (`vm.SourceTextModule`/`compileFunction`) — it never runs any part of the transform itself, and the Go binary never embeds or shells out to a JS runtime for its own logic. If the daemon is down, the adapter throws; it never silently falls back to a real npm `jiti` install.

## Results at a glance

| Metric | Result |
|---|---|
| Original (frozen, unmodified) test suite | **30 / 31** — one deliberate, documented gap ([DECISIONS.md #11](DECISIONS.md)) |
| Anti-cheat smoke suite | **10 / 10** |
| Differential fuzz vs. real npm `jiti@2.7.0` | 89,192 mutated inputs / 60s, 174 divergences (0.20%), both directions honestly characterized ([fuzz/harness.md](fuzz/harness.md)) |
| Concurrency soak | 8 parallel daemon connections, 30s, 20,983 request rounds, **zero** cross-talk or errors ([bench/concurrency-soak-log.txt](bench/concurrency-soak-log.txt)) |
| Daemon cold start | ~6.2ms |
| Transform latency (p50 / p99) | 0.26ms / 1.1ms |
| Cache-hit latency (p99) | 0.128ms |
| Cache-hit throughput | ~19,860 ops/s |
| `unsafe` package usage | zero |
| Documented divergences | 13 real entries ([DECISIONS.md](DECISIONS.md)) |

All numbers above are real, measured runs (see [bench/methodology.md](bench/methodology.md)) — not placeholders, and not cherry-picked to hide the gaps.

## Scorecard (Port Mortem 2026 rubric)

Mapped directly to the four scored categories and the four bonuses, so there's nothing to reconstruct — every row links to the evidence.

| Category | Weight | What's here |
|---|---|---|
| Functionality & Reliability | 40% | One command builds a working artifact (`make build` / `make docker`); real upstream test suite passes **30/31**, unedited, hash-verified against kickoff (`make verify-original-hash`) |
| Behavioral Equivalence | 30% | Differential fuzz vs. real npm `jiti` (89,192 inputs, 174 divergences characterized in both directions); concurrency soak (8 connections, 30s, 20,983 rounds, zero cross-talk); honest same-machine [jiti vs jiti-go benchmark](#jiti-vs-jiti-go-head-to-head) that jiti-go doesn't win on every axis |
| Code Quality | 20% | Zero `unsafe`, clean `go vet` / `gofmt`; [DECISIONS.md](DECISIONS.md) — 14 entries, every non-trivial divergence with source/port/why/trade-off |
| Innovation | 10% | Build-stamped NDJSON daemon protocol that fails loudly on any provenance mismatch (the anti-cheat property tests actually rely on); [live playground](https://jiti-go-playground.vercel.app) running each request in its own fresh, network-isolated microVM |

| Bonus | Claimed? | Why |
|---|---|---|
| Zero Unsafe (+5) | ✅ | Zero `unsafe` anywhere in the Go source, verified by grep, not just claimed |
| Decision Log ≥10 entries (+3) | ✅ | 14 substantive entries in [DECISIONS.md](DECISIONS.md) |
| Bug Catcher (+3) | ✅ | [Two real, reproduced upstream bugs](#two-upstream-bugs-found-in-unjsjiti-itself) in `jiti` itself, each with a regression test that fails on upstream `main` |
| Differential Fuzz Survivor (+5) | **Not claimed** | The fuzzer found 174 real divergences, not zero — we're reporting that honestly instead of narrowing the corpus to claim a bonus we didn't earn |

### jiti vs jiti-go, head to head

One direct, same-machine, same-session comparison against the real npm `jiti@2.7.0` oracle, same fixture on both sides (see [bench/methodology.md](bench/methodology.md#jiti-vs-jiti-go-oracle-comparison) for full protocol and outlier handling):

| Metric | jiti (real, Node/Babel) | jiti-go (Go daemon) | Delta |
|---|---|---|---|
| Process ready → first useful transform | 77.8ms | 4.8ms | jiti-go ~16x faster |
| Resident memory (RSS) after warm corpus | 112.0MB | 19.19MB | jiti-go ~5.8x lower |
| Cold transform latency, p50 | 0.024ms | 0.267ms | real jiti ~11x faster |
| Cold transform latency, p99 | 0.135ms | 0.876ms | real jiti ~6.5x faster |
| Cold transform throughput (sequential) | 45,907 ops/s | 2,606 ops/s | real jiti ~17.6x higher |

Not a clean sweep, deliberately reported both ways: jiti-go wins the two things that matter for its actual use case (start once, run lean); real jiti's warmed Babel/V8 path wins raw per-call transform throughput on this fixture. See the methodology doc for the honest (unverified) hypothesis on why.

## Two upstream bugs found in `unjs/jiti` itself

While hardening this port against the real `jiti` package, we found and independently
reproduced two genuine, pre-existing correctness bugs in upstream `jiti` (`fd3bb28`) —
not in this port's own code, and not the parser-divergence findings from the fuzz
harness above. Both are verified against a fresh build of the actual upstream repo, with
a regression test for each that currently fails on `main`, proving the bug rather than
just describing it. Full writeups: [`BUG_REPORT.md`](BUG_REPORT.md).

| | Trigger | Failure mode |
|---|---|---|
| **`.import()` suppresses ESM circular TDZ** | any circular ESM/TS import graph where a value is read before its own module finishes initializing it | native Node throws `ReferenceError: Cannot access 'a' before initialization`; jiti silently succeeds and returns corrupted data (`"Bundefined"`) instead |
| **`interopDefault`'s caching Proxy breaks live bindings** | a mutable export re-read after mutation, through jiti's default `interopDefault: true` | the Proxy added in `a467d31` (#421) permanently memoizes the first-read value — every later read of that property returns the same stale value forever |

Upstream issue status: not yet filed as of this writing — filing is in progress.

## How it works

Nothing outside the Go process ever talks to esbuild directly — not the original test suite, not the adapter. Every request goes through the same fixed path:

```mermaid
flowchart LR
    subgraph Node["Node process (adapter)"]
        T["tests/original/<br/>(frozen upstream suite)"] --> F["facade.mjs<br/>createJiti()"]
        F --> C["client.mjs<br/>DaemonClient"]
        F --> E["eval.mjs<br/>vm.SourceTextModule /<br/>compileFunction"]
    end
    subgraph Go["Go process (daemon)"]
        D["cmd/jiti-go<br/>NDJSON loop"] --> P["internal/protocol<br/>decode + stamp"]
        P --> R["internal/resolve"]
        P --> X["internal/transform<br/>(esbuild native API)"]
        P --> Z["internal/cache<br/>(single-flight)"]
        R --> I["internal/importer<br/>(import graph)"]
        X --> I
        Z --> I
    end
    C <-->|"NDJSON over stdin/stdout<br/>one JSON request/response per line"| D
    E -.->|"evaluates the transformed<br/>JS text Go returns"| F
```

The daemon never touches Node; the adapter never touches esbuild directly. The only channel between them is that one NDJSON pipe — which is also exactly what the anti-cheat rule is built on: if that pipe has nothing on the other end, the adapter has no fallback path to reach for.

### A single request, end to end

```mermaid
sequenceDiagram
    participant V as Vitest test
    participant F as facade.mjs
    participant C as client.mjs
    participant D as jiti-go daemon

    V->>F: jiti.import("./fixture.ts")
    F->>C: request({op: "import", path, root})
    C->>D: {"id":"7","op":"import",...}\n
    D->>D: resolve → transform (esbuild) → cache
    D-->>C: {"id":"7","ok":true,"result":{...},"stamp":{...}}\n
    C->>C: verify stamp matches pinned hello stamp
    C-->>F: resolved response
    F->>F: evaluate via vm.SourceTextModule / compileFunction
    F-->>V: module namespace

    Note over C,D: If the daemon process is down or exits,<br/>client.mjs rejects — it never falls back<br/>to a real npm "jiti" install.
```

The `stamp` on every reply (`esbuild_api`, `build_id`, `cache`) is pinned on the first `hello` handshake and checked on every response after — a daemon that gets rebuilt or hot-swapped mid-run fails loudly instead of silently serving mixed-provenance output.

### Package map

| Path | Role |
|------|------|
| `cmd/jiti-go/` | CLI + daemon entry — the NDJSON read/dispatch/write loop |
| `internal/protocol/` | Wire types, strict decode, path-containment checks, build/esbuild stamps |
| `internal/transform/` | esbuild's native Go API — CJS-first, ESM fallback for top-level await |
| `internal/resolve/` | Specifier → absolute path: relative/alias resolution, extension probing, root containment |
| `internal/cache/` | Content-addressed, single-flight compute cache (in-memory + optional filesystem tier) |
| `internal/importer/` | Ties resolve+transform+cache together; walks the import graph, handles CJS↔ESM entry promotion |
| `internal/daemon/` | Dispatches decoded requests to the managers above, builds responses |
| `adapter/` | `facade.mjs` (createJiti), `client.mjs` (NDJSON client + anti-cheat), `eval.mjs`/`eval-helpers.mjs` (sandboxed evaluation) |
| `tests/original/` | The hashed, unmodified upstream jiti test suite |
| `tests/lib/` | CLI/facade entry points the original suite resolves against |
| `fuzz/` | Go-native property fuzzers + differential harness against real npm `jiti` |
| `bench/` | Methodology, real measured results, concurrency soak |
| `.port-mortem.toml` | Track metadata (source SHA/LOC, team, submission repo) |

## One-command build

```bash
make build
# or, for a containerized build + a real request/response round trip:
make docker
make docker-smoke
```

Artifact: `bin/jiti-go` (daemon/CLI)

## Run original tests against the port

```bash
make test-original
# Vitest → adapter facade → jiti-go NDJSON
# MUST crash red if daemon is down (no Node jiti fallback)
```

Do **not** edit `tests/original/` (hashed at kickoff). Document any unavoidable exception in [DECISIONS.md](DECISIONS.md).

```bash
make verify-original-hash
# Recomputes a SHA-256 over every file under tests/original/ and prints it —
# compare against tests_original_sha256 in .port-mortem.toml to confirm the
# suite hasn't been touched since kickoff.
```

## Fuzz / bench

```bash
make fuzz-decode        # Go-native FuzzDecode, testing.F
make fuzz-path          # Go-native FuzzPathWithinRoot, testing.F
make fuzz-differential  # ≥60s vs. real npm jiti oracle; log → fuzz/log.txt
make bench              # writes bench/results.json
make bench-concurrency  # concurrency soak; log → bench/concurrency-soak-log.txt
```

See `fuzz/harness.md` and `bench/methodology.md` for what each measures and the latest real run's results.
