# jiti-go — Port Mortem 2026 (Track C)

> **Source:** https://github.com/unjs/jiti @ `fd3bb28`  
> **Target:** Go  
> **Team:** Suraj-H, Margesh06

## Why this port

[jiti](https://github.com/unjs/jiti) is Node's runtime TypeScript/ESM loader — it transforms and evaluates modules on the fly instead of requiring a build step. This port keeps that shape but moves the actual transform engine into a long-lived Go daemon built on esbuild's native Go API, talking to a thin Node adapter over an NDJSON protocol on stdio. Node only ever hosts the original test suite and evaluates the transformed output (`vm.SourceTextModule`/`compileFunction`) — it never runs any part of the transform itself, and the Go binary never embeds or shells out to a JS runtime for its own logic. If the daemon is down, the adapter throws; it never silently falls back to a real npm `jiti` install.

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

## Fuzz / bench

```bash
make fuzz-decode        # Go-native FuzzDecode, testing.F
make fuzz-path          # Go-native FuzzPathWithinRoot, testing.F
make fuzz-differential  # ≥60s vs. real npm jiti oracle; log → fuzz/log.txt
make bench              # writes bench/results.json
make bench-concurrency  # concurrency soak; log → bench/concurrency-soak-log.txt
```

See `fuzz/harness.md` and `bench/methodology.md` for what each measures and
the latest real run's results.

## Layout

| Path | Purpose |
|------|---------|
| `cmd/jiti-go/` | CLI + daemon entry |
| `internal/` | protocol, transform, resolve, cache, importer, daemon |
| `adapter/` | Thin bridge so the original suite hits Go |
| `tests/original/` | Hashed upstream suite |
| `tests/lib/` | CLI/facade entry points the original suite resolves against |
| `fuzz/` | Go-native + differential harnesses, findings, log |
| `bench/` | Methodology + results |
| `.port-mortem.toml` | Track metadata |

## Demo

5-minute video: build → original tests vs port → fuzz snippet → top DECISIONS.
