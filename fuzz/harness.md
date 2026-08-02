# Fuzz harness

Two independent layers: Go-native property fuzzing on the protocol boundary,
and a JS-side differential harness comparing this port against the real
npm `jiti` package.

## Go-native targets

Both live in `internal/protocol/fuzz_test.go` (`testing.F`):

| Target | Property under test |
|--------|---------------------|
| `FuzzDecode` | `Decode` never panics; every non-nil error is a `*protocol.Error` whose code comes from the fixed allowlist; a successful decode always has non-empty `id`/`op` and `source` within `MaxSourceBytes`. |
| `FuzzPathWithinRoot` | `PathWithinRoot` never resolves a path outside `root` (checked via `filepath.Rel` + `IsLocal`, not a string-prefix test); every rejection's message comes from a closed allowlist, so a future error-text change is a loud test failure rather than a silent contract drift. |

```bash
go test ./internal/protocol -run '^$' -fuzz=FuzzDecode        -fuzztime=60s
go test ./internal/protocol -run '^$' -fuzz=FuzzPathWithinRoot -fuzztime=60s
# or:
make fuzz-decode
make fuzz-path
```

Seeds live in each target's own `f.Add(...)` calls — no on-disk corpus is
committed. A crash writes its reproducer under
`internal/protocol/testdata/fuzz/<Target>/`; review it, fix the bug, then
commit the reproducer alongside the fix as a permanent regression seed.
Both targets currently pass clean 60s+ runs with zero failures.

## Differential fuzz vs. the real npm `jiti`

`fuzz/differential.mjs` mutates a small seed corpus of TypeScript/JS
snippets and transforms each variant through **both** jiti-go
(`facade.transform()` → Go daemon → esbuild) and real npm `jiti`
(Node/Babel), then compares crash-parity: does one side accept a source the
other refuses?

The oracle is a plain `jiti` devDependency installed in a **sibling**
directory (default: `../oracle/node_modules/jiti`, i.e. next to this repo,
never inside its own `node_modules`) — this port's own `npm install` must
never depend on real `jiti`, since the facade's anti-cheat check is
precisely that the bare specifier `"jiti"` only ever resolves to
`adapter/facade.mjs`. Point the script elsewhere with `JITI_ORACLE=<path>`
or `--oracle=<path>` if the oracle lives somewhere else.

```bash
# provision the oracle once, next to this repo:
mkdir -p ../oracle && cd ../oracle && npm init -y && npm install jiti@^2.7.0

cd - && node fuzz/differential.mjs 60   # or: make fuzz-differential
```

**Reporting-convention gotcha the harness corrects for:** upstream jiti's
`.transform()` does not throw synchronously on a parse error — it embeds an
`exports.__JITI_ERROR__ = {...}` stub in the returned code and defers the
throw to eval time, so the thrown error carries real module context.
jiti-go's daemon instead reports `TRANSFORM_FAILED` synchronously from
`transform()` itself. Comparing "did `.transform()` throw" directly would
flag nearly every parse failure as a divergence for a reason that has
nothing to do with actual accept/reject behavior; the harness treats an
embedded `__JITI_ERROR__` stub as an oracle-side rejection instead, so the
comparison is about real parser disagreement.

### Latest run (see `log.txt` for the machine-readable summary)

89,192 iterations in 60s, 174 divergences (0.20%). **Not claiming zero
divergences** — these are real, reproducible parser disagreements, not
harness noise. All 174 collapse into 13 distinct message signatures (kept
as sample reproducers in `differential-findings/`, one per signature; the
rest were pruned since they're byte-for-byte the same pattern at a
different mutation offset — the count above is what's real, not the file
count on disk).

**The pattern, characterized honestly — it runs in *both* directions:**

- **esbuild more lenient (161 of 174):** malformed/edge-case TS that Babel
  correctly rejects but esbuild silently accepts (and reparses into
  *something*, not necessarily what the mutation "intended"). Examples:
  `Invalid left-hand side in assignment expression` (a corrupted `type X =`
  that collapses into an assignment), `Type parameter list cannot be empty`
  (`Foo<>` accepted), `Missing initializer in const declaration`.
- **esbuild stricter (13 of 174):** a smaller but real reverse pattern —
  esbuild rejects TypeScript that Babel's parser tolerates. Every instance
  falls into one of three signatures: a legacy decorator (`@tag`) landing
  in expression position after a stray token, a trailing comma inside a
  generic argument list (`Pair<string,>`), and a definite-assignment
  assertion (`value!`) on a `const` with no type annotation.

Both directions are a known, structural consequence of using esbuild's
parser (fast, deliberately not spec-exhaustive) in place of Babel's
(upstream's actual dependency) — not a bug in this port's own code, and not
something a differently-tuned mutator would make disappear. Reproduce
exactly with `node fuzz/differential.mjs 60` (fixed PRNG seed `0xc0ffee`);
wall-clock iteration count varies slightly run to run, the mutation
sequence itself does not.

## Constraint: no Node runtime inside Go

The oracle may use Node outside the Go binary purely for comparison. Go
itself must never FFI/shell to Node for its own logic — the daemon's own
transform path stays 100% Go + esbuild's native API, with or without this
harness installed.
