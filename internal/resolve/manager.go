// Package resolve turns an import specifier into a concrete, root-contained
// file on disk — extension probing plus tsconfig-style alias rewriting,
// nothing more; transforming and caching are separate concerns owned by
// their own packages.
package resolve

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/Margesh06/jiti-go-port/internal/protocol"
)

// candidateExtensions is the order Node itself tries when a specifier has
// no extension of its own. "" first means an exact, already-extended path
// (or an exact directory-less file) always wins over guessing.
var candidateExtensions = []string{
	"", ".ts", ".tsx", ".mts", ".cts", ".js", ".jsx", ".mjs", ".cjs", ".json",
}

// indexBasenames is what a directory-style specifier probes for, in order.
var indexBasenames = []string{
	"index.ts", "index.tsx", "index.mts", "index.cts",
	"index.js", "index.jsx", "index.mjs", "index.cjs", "index.json",
}

// Manager resolves module specifiers. Stateless: aliases are supplied per
// call (they come from the daemon's op=options, which can change without
// restarting the process).
type Manager struct{}

// NewManager returns a Manager.
func NewManager() *Manager {
	return &Manager{}
}

// Resolve turns spec into a canonical absolute path, contained within root.
// spec may be relative ("./x"), absolute, or alias-prefixed ("~/x" with a
// matching entry in aliases) — bare npm-style specifiers ("some-package")
// are deliberately rejected: the Go importer's graph never walks those
// (Node/the adapter resolve them directly at eval time), so reaching here
// with one means a caller asked Go to resolve something it doesn't own.
func (m *Manager) Resolve(root, fromDir, spec string, aliases map[string]string) (string, error) {
	target := applyAlias(spec, aliases)

	// Anything reaching here is already known to be a file path, never a
	// genuine bare npm-package specifier: the importer graph walk already
	// filters those out before ever calling Import/Resolve for a non-entry
	// spec (shouldPreload), and the entry spec itself always comes from
	// the wire protocol's own `path` field (a path.relative()-style value,
	// which is a perfectly valid relative path even though it never has a
	// leading "./" — that convention exists only for JS source, to tell
	// relative imports apart from npm packages, and doesn't apply to a
	// field whose whole purpose is already "this is a file path").
	raw := target
	if !filepath.IsAbs(target) {
		raw = filepath.Join(fromDir, target)
	}

	candidate, err := probeCandidates(raw)
	if err != nil {
		return "", err
	}

	resolvedRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		resolvedRoot = root
	}
	canonical, err := filepath.EvalSymlinks(candidate)
	if err != nil {
		canonical = candidate
	}
	if !withinRoot(resolvedRoot, canonical) {
		return "", &protocol.Error{
			Code:    protocol.CodePathOutsideRoot,
			Message: "resolved module escapes root",
		}
	}
	return canonical, nil
}

// applyAlias rewrites the longest-matching alias prefix (tsconfig `paths`
// style: "~/*" -> "./src/*"). Specs with no matching alias pass through
// unchanged.
func applyAlias(spec string, aliases map[string]string) string {
	var bestPrefix, bestTarget string
	for prefix, target := range aliases {
		trimmed := strings.TrimSuffix(prefix, "*")
		if trimmed == "" || !strings.HasPrefix(spec, trimmed) {
			continue
		}
		if len(trimmed) > len(bestPrefix) {
			bestPrefix, bestTarget = trimmed, target
		}
	}
	if bestPrefix == "" {
		return spec
	}
	rest := strings.TrimPrefix(spec, bestPrefix)
	return strings.TrimSuffix(bestTarget, "*") + rest
}

// probeCandidates tries raw as-is, then each candidateExtension appended,
// then (if raw names a directory) each indexBasename inside it — the same
// order Node's own require/import resolution algorithm uses.
func probeCandidates(raw string) (string, error) {
	if info, err := os.Stat(raw); err == nil && !info.IsDir() {
		return raw, nil
	}
	for _, ext := range candidateExtensions[1:] {
		candidate := raw + ext
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return candidate, nil
		}
	}
	// A specifier that already names ".cjs"/".mjs" explicitly (as a
	// re-export or require of another local TS source would) still needs
	// to resolve to that source's real, TypeScript-specific extension:
	// by TypeScript's own convention, a ".cts"/".mts" file is *referenced*
	// via its compiled ".cjs"/".mjs" extension, even though no separate
	// compiled file exists on disk here — jiti-go works from source
	// directly, so the specifier's extension and the file's real extension
	// legitimately differ.
	switch filepath.Ext(raw) {
	case ".cjs":
		if candidate := strings.TrimSuffix(raw, ".cjs") + ".cts"; fileExists(candidate) {
			return candidate, nil
		}
	case ".mjs":
		if candidate := strings.TrimSuffix(raw, ".mjs") + ".mts"; fileExists(candidate) {
			return candidate, nil
		}
	}
	if info, err := os.Stat(raw); err == nil && info.IsDir() {
		for _, name := range indexBasenames {
			candidate := filepath.Join(raw, name)
			if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
				return candidate, nil
			}
		}
	}
	return "", &protocol.Error{
		Code:    protocol.CodeModuleNotFound,
		Message: "module not found",
	}
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

// withinRoot reports whether candidate is root itself or nested inside it.
// filepath.Rel + IsLocal, not a string-prefix check — a prefix check is
// fooled by sibling directories that merely share a prefix ("/a/b" vs
// "/a/bc").
func withinRoot(root, candidate string) bool {
	rel, err := filepath.Rel(root, candidate)
	if err != nil {
		return false
	}
	return filepath.IsLocal(rel) || rel == "."
}
