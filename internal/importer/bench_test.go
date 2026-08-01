package importer

import (
	"path/filepath"
	"testing"

	"github.com/Margesh06/jiti-go-port/internal/cache"
	"github.com/Margesh06/jiti-go-port/internal/resolve"
	"github.com/Margesh06/jiti-go-port/internal/transform"
)

func fixtureRoot(b *testing.B) string {
	b.Helper()
	abs, err := filepath.Abs(filepath.Join("..", "..", "tests", "original", "fixtures", "typescript"))
	if err != nil {
		b.Fatalf("resolve fixture root: %v", err)
	}
	return abs
}

func newBenchManager() *Manager {
	return NewManager(resolve.NewManager(), transform.NewManager(), cache.NewManager(false, ""))
}

// BenchmarkImportCold measures resolve+read+transform with none of it
// hidden behind a warm cache hit: a fresh Manager (and so a fresh cache)
// every iteration guarantees a genuine miss each time.
func BenchmarkImportCold(b *testing.B) {
	root := fixtureRoot(b)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		mgr := newBenchManager()
		if _, err := mgr.Import(root, root, "decorators.ts", nil, "bench", "bench"); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkImportWarm measures the cache-hit path in isolation: one
// priming call pays the real esbuild cost, then every measured iteration
// should be a pure cache lookup (stamp.cache=hit in daemon terms).
func BenchmarkImportWarm(b *testing.B) {
	root := fixtureRoot(b)
	mgr := newBenchManager()
	if _, err := mgr.Import(root, root, "decorators.ts", nil, "bench", "bench"); err != nil {
		b.Fatalf("priming import: %v", err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := mgr.Import(root, root, "decorators.ts", nil, "bench", "bench"); err != nil {
			b.Fatal(err)
		}
	}
}
