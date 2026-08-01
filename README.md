# jiti-go — Port Mortem 2026 (Track C)

> **Source:** https://github.com/unjs/jiti @ `fd3bb28`  
> **Target:** Go  
> **Team:** Suraj-H, Margesh06  
> **Design:** see prep repo `docs/port-mortem/plans/jiti-go-design.md`

## Why this port

Track C primary lock after Discord ruled 3k–8k (ADR-0005). Frozen subset + transform-first Go daemon via esbuild native API; Node only as Vitest adapter host — never inside Go (Rule 05).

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
