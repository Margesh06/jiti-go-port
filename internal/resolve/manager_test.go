package resolve

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/Margesh06/jiti-go-port/internal/protocol"
)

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

func TestResolveRelativeExactExtension(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	write(t, filepath.Join(root, "dep.ts"), "export const n = 1\n")

	got, err := NewManager().Resolve(root, root, "./dep.ts", nil)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if got != canonical(t, filepath.Join(root, "dep.ts")) {
		t.Fatalf("got %q", got)
	}
}

func TestResolveGuessesExtension(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	write(t, filepath.Join(root, "dep.ts"), "export const n = 1\n")

	got, err := NewManager().Resolve(root, root, "./dep", nil)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if got != canonical(t, filepath.Join(root, "dep.ts")) {
		t.Fatalf("got %q", got)
	}
}

func TestResolveDirectoryIndex(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	write(t, filepath.Join(root, "lib", "index.mjs"), "export const n = 1\n")

	got, err := NewManager().Resolve(root, root, "./lib", nil)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if got != canonical(t, filepath.Join(root, "lib", "index.mjs")) {
		t.Fatalf("got %q", got)
	}
}

func TestResolveAppliesAlias(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	write(t, filepath.Join(root, "src", "config.ts"), "export const appName = 'x'\n")

	aliases := map[string]string{"~/*": "./*"}
	got, err := NewManager().Resolve(root, root, "~/src/config.ts", aliases)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if got != canonical(t, filepath.Join(root, "src", "config.ts")) {
		t.Fatalf("got %q", got)
	}
}

func TestResolveRejectsBareSpecifier(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	_, err := NewManager().Resolve(root, root, "some-npm-package", nil)
	var pe *protocol.Error
	if !errors.As(err, &pe) || pe.Code != protocol.CodeModuleNotFound {
		t.Fatalf("want MODULE_NOT_FOUND, got %v", err)
	}
}

func TestResolveRejectsEscape(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	outside := t.TempDir()
	write(t, filepath.Join(outside, "secret.ts"), "export const s = 1\n")

	rel, err := filepath.Rel(root, filepath.Join(outside, "secret.ts"))
	if err != nil {
		t.Fatalf("Rel: %v", err)
	}
	_, err = NewManager().Resolve(root, root, "./"+rel, nil)
	var pe *protocol.Error
	if !errors.As(err, &pe) || pe.Code != protocol.CodePathOutsideRoot {
		t.Fatalf("want PATH_OUTSIDE_ROOT, got %v", err)
	}
}

func TestResolveModuleNotFound(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	_, err := NewManager().Resolve(root, root, "./does-not-exist", nil)
	var pe *protocol.Error
	if !errors.As(err, &pe) || pe.Code != protocol.CodeModuleNotFound {
		t.Fatalf("want MODULE_NOT_FOUND, got %v", err)
	}
}
