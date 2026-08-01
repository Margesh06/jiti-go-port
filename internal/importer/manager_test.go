package importer

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Margesh06/jiti-go-port/internal/cache"
	"github.com/Margesh06/jiti-go-port/internal/resolve"
	"github.com/Margesh06/jiti-go-port/internal/transform"
)

func newTestManager() *Manager {
	return NewManager(resolve.NewManager(), transform.NewManager(), cache.NewManager(false, ""))
}

func write(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
}

func canonical(t *testing.T, path string) string {
	t.Helper()
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatalf("EvalSymlinks: %v", err)
	}
	return resolved
}

func TestImportTransformsAndCaches(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	write(t, filepath.Join(root, "a.ts"), "export const x: number = 1\n")

	m := newTestManager()
	first, err := m.Import(root, root, "./a.ts", nil, "0.25.0", "build-1")
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	if first.CacheStatus != "miss" {
		t.Fatalf("first call: want miss, got %q", first.CacheStatus)
	}

	second, err := m.Import(root, root, "./a.ts", nil, "0.25.0", "build-1")
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	if second.CacheStatus != "hit" {
		t.Fatalf("second call: want hit, got %q", second.CacheStatus)
	}
	if second.Code != first.Code {
		t.Fatal("cached code differs from original")
	}
}

func TestImportDifferentBuildIDMisses(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	write(t, filepath.Join(root, "a.ts"), "export const x = 1\n")

	m := newTestManager()
	m.Import(root, root, "./a.ts", nil, "0.25.0", "build-1")
	second, err := m.Import(root, root, "./a.ts", nil, "0.25.0", "build-2")
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	if second.CacheStatus != "miss" {
		t.Fatal("different build_id must not share a cache key")
	}
}
