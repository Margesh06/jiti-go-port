# Differential fuzz harness

## Goal

Shared inputs → original (JS reference) vs port (Go) → **zero divergences for ≥60s** for bonus claim.

## jiti-go inputs

- Source snippets: TS erase, JSON, hashbang, syntax, resolve paths under fixture root
- Compare: **normalized** transform output (not Babel fashion byte-identical)
- Log `stamp.esbuild_api`, `stamp.build_id`, `stamp.cache` per reply

## Procedure (fill commands at kickoff)

1. Build `jiti-go` + JS oracle runner (Node `jiti` **outside** Go for oracle only).
2. Run harness ≥60s.
3. On divergence: dump seed + both outputs; fix or document.
4. Write summary to `fuzz/log.txt` (see `log.txt.example`).

## Rule 05

Oracle may use Node **outside** the Go binary. Go must not FFI/shell to Node for its own logic.
