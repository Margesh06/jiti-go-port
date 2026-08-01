package transform

import (
	"os"
	"path/filepath"
	"testing"
)

// readFixture pulls real corpus source rather than a hand-typed snippet —
// bench/methodology.md's own rule ("reuse shapes from upstream" / "no
// cherry-picked only-easy benches") applies just as much to a Go-side
// micro-benchmark as to the cross-runtime one.
func readFixture(b *testing.B, rel string) string {
	b.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "tests", "original", "fixtures", rel))
	if err != nil {
		b.Fatalf("read fixture %s: %v", rel, err)
	}
	return string(data)
}

// BenchmarkTransformTypeScript exercises the decorator-heavy path: legacy
// decorators plus the CJS __decorateClass helper esbuild synthesizes for
// them, the most syntax-transform-work-per-byte fixture in the corpus.
func BenchmarkTransformTypeScript(b *testing.B) {
	source := readFixture(b, "typescript/decorators.ts")
	m := NewManager()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, err := m.Transform("decorators.ts", source); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkTransformJSX exercises the JSX loader path (react.jsx), a
// structurally different job from stripping TS types.
func BenchmarkTransformJSX(b *testing.B) {
	source := readFixture(b, "jsx/react.jsx")
	m := NewManager()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, err := m.Transform("react.jsx", source); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkTransformJSON exercises the JSON loader — no syntax stripping,
// just esbuild wrapping the value as a CJS export; a useful floor/baseline
// next to the two syntax-heavy benchmarks above.
func BenchmarkTransformJSON(b *testing.B) {
	source := readFixture(b, "json/file.json")
	m := NewManager()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, err := m.Transform("file.json", source); err != nil {
			b.Fatal(err)
		}
	}
}
