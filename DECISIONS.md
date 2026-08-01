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

### 11. (Fill) Hashbang / JSON loader edge cases
- **Source behavior:** …
- **Port behavior:** …
- **Why:** …
- **Trade-off:** …

### 12. (Fill) Circular import semantics
- **Source behavior:** …
- **Port behavior:** …
- **Why:** …
- **Trade-off:** …
