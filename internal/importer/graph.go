package importer

import (
	"os"
	"path/filepath"
	"regexp"

	"github.com/Margesh06/jiti-go-port/internal/protocol"
	"github.com/Margesh06/jiti-go-port/internal/transform"
)

// maxGraphModules bounds one graph walk so a pathological cyclic or
// combinatorially-large import chain can't run away.
const maxGraphModules = 256

// dynamicSpecPattern matches require("…") and import("…") — the one form
// both CJS and ESM emit for a call-shaped module reference.
var dynamicSpecPattern = regexp.MustCompile(`(?:require|import)\(\s*["']([^"']+)["']\s*\)`)

// esmFromPattern matches ESM `import x from "y"`, `export * from "y"`, etc.
// `\bfrom` avoids matching a variable literally named `from`.
var esmFromPattern = regexp.MustCompile(`\bfrom\s*["']([^"']+)["']`)

// esmBareImportPattern matches a bare side-effect `import "y"` at a
// statement boundary. Requires a non-word/non-dot character before `import`
// so `await import("x")` (a call, matched by dynamicSpecPattern instead)
// doesn't also match here.
var esmBareImportPattern = regexp.MustCompile(`(?:^|[^.\w$])import\s+["']([^"']+)["']`)

// ModuleEntry is one preloaded, transformed module in a graph walk.
type ModuleEntry struct {
	Code   string
	Format string
}

// GraphResult is one entry plus every reachable in-root dependency's
// transformed source and format, keyed by absolute path.
type GraphResult struct {
	Code        string
	Path        string
	Format      string
	CacheStatus string
	Modules     map[string]ModuleEntry
	// EntryPromoted is true when the entry was naturally CJS-format but
	// got force-transformed to ESM, either because a reachable sibling is
	// ESM-format or because the daemon was explicitly asked to
	// (forceESM). The adapter needs this distinguished from an entry
	// that's ESM-format for its own reasons (genuine top-level await): a
	// promoted entry's siblings are all reachable through its own real
	// `import` statements, so evaluating it before its eager-preload loop
	// is correct — real ES module linking then handles ordering. A
	// naturally-ESM entry may instead depend on a sibling that same eager
	// loop pre-warms *for it*; evaluating that entry early would break it
	// the same way in the other direction.
	EntryPromoted bool
}

// ImportGraph resolves and transforms the entry and walks require()/import()
// plus (for ESM output) static `from "..."` / bare `import "..."` string
// literals. Specifiers that fail resolution (outside root, missing
// packages) are skipped when not the entry itself, so Node can still load
// plain bare-package requires and other things Go doesn't own at eval time.
//
// forceESM, when true, unconditionally promotes the entry to ESM format —
// set by the adapter when it has already probed that the entry's own bare
// require() targets include a pure-ESM npm package, which a synchronous
// CJS require can never satisfy.
func (m *Manager) ImportGraph(
	root, fromDir, spec string,
	aliases map[string]string,
	esbuildAPI, buildID string,
	forceESM bool,
) (*GraphResult, error) {
	modules := make(map[string]ModuleEntry)
	visited := make(map[string]struct{})

	var entryCode, entryPath, entryStatus, entryFormat string
	var walk func(dir, moduleSpec string, isEntry bool) error
	walk = func(dir, moduleSpec string, isEntry bool) error {
		if !isEntry && !shouldPreload(moduleSpec) {
			return nil
		}
		result, err := m.Import(root, dir, moduleSpec, aliases, esbuildAPI, buildID)
		if err != nil {
			if !isEntry && isSkipWalkError(err) {
				return nil
			}
			return err
		}
		if _, seen := visited[result.Path]; seen {
			return nil
		}
		visited[result.Path] = struct{}{}
		if len(visited) > maxGraphModules {
			return &protocol.Error{Code: protocol.CodeInternalError, Message: "import graph too large"}
		}
		modules[result.Path] = ModuleEntry{Code: result.Code, Format: result.Format}
		if entryPath == "" {
			entryCode, entryPath, entryStatus, entryFormat = result.Code, result.Path, result.CacheStatus, result.Format
		}
		for _, dep := range findModuleSpecs(result.Code, result.Format) {
			if err := walk(filepath.Dir(result.Path), dep, false); err != nil {
				return err
			}
		}
		return nil
	}

	if err := walk(fromDir, spec, true); err != nil {
		return nil, err
	}
	if entryPath == "" {
		return nil, &protocol.Error{Code: protocol.CodeModuleNotFound, Message: "module not found"}
	}

	entryPromoted := false
	needsPromotion := forceESM && entryFormat != transform.FormatESM
	if entryFormat == transform.FormatCJS && graphHasESMSibling(modules, entryPath) {
		needsPromotion = true
	}
	if needsPromotion {
		promoted, err := m.promoteEntryToESM(entryPath)
		if err != nil {
			return nil, err
		}
		entryCode, entryFormat = promoted.Code, promoted.Format
		modules[entryPath] = ModuleEntry{Code: promoted.Code, Format: promoted.Format}
		entryPromoted = true
	}

	return &GraphResult{
		Code:          entryCode,
		Path:          entryPath,
		Format:        entryFormat,
		CacheStatus:   entryStatus,
		Modules:       modules,
		EntryPromoted: entryPromoted,
	}, nil
}

// graphHasESMSibling reports whether any module other than the entry ended
// up ESM-format. Mixing a CJS entry with an ESM-format non-entry dependency
// breaks declaration-order evaluation on the adapter side: it must eagerly
// pre-evaluate ESM siblings so a later synchronous require() can return
// their namespace, but pre-evaluating runs their top-level side effects
// before the entry's own earlier-declared imports do. Promoting the entry
// to ESM lets the real ES module linker evaluate the whole graph in
// correct declaration order instead.
func graphHasESMSibling(modules map[string]ModuleEntry, entryPath string) bool {
	for path, entry := range modules {
		if path == entryPath {
			continue
		}
		if entry.Format == transform.FormatESM {
			return true
		}
	}
	return false
}

// promoteEntryToESM re-transforms the entry, forcing ESM format. Re-reads
// the source rather than threading it through the walk: the promotion
// condition is rare (checked once per graph, not per module), so re-reading
// one file here is cheap next to the rest of the walk, and keeps this
// uncommon path out of the normal Transform cache entirely.
func (m *Manager) promoteEntryToESM(entryPath string) (transform.Result, error) {
	source, err := os.ReadFile(entryPath)
	if err != nil {
		return transform.Result{}, &protocol.Error{
			Code:    protocol.CodeInternalError,
			Message: "entry could not be re-read for ESM promotion",
		}
	}
	return m.Transform.TransformESM(entryPath, string(source))
}

// shouldPreload reports whether a specifier is worth resolving eagerly.
// Only relative/absolute paths are — bare package names are left for
// Node/the adapter to resolve at eval time, since Go doesn't own
// node_modules resolution.
func shouldPreload(spec string) bool {
	if spec == "" || isNodeBuiltin(spec) {
		return false
	}
	return spec[0] == '.' || spec[0] == '/' || filepath.IsAbs(spec)
}

func isNodeBuiltin(spec string) bool {
	if len(spec) >= 5 && spec[:5] == "node:" {
		return true
	}
	switch spec {
	case "fs", "path", "os", "util", "url", "module", "assert",
		"events", "stream", "buffer", "crypto", "http", "https",
		"net", "tty", "zlib", "child_process", "worker_threads",
		"string_decoder", "querystring", "punycode", "readline",
		"v8", "vm", "perf_hooks", "async_hooks", "timers":
		return true
	default:
		return false
	}
}

// isSkipWalkError reports whether a walk failure for a non-entry
// dependency should be silently skipped (left for the adapter/Node to
// handle at eval time) rather than failing the whole graph.
func isSkipWalkError(err error) bool {
	pe, ok := err.(*protocol.Error)
	if !ok {
		return false
	}
	switch pe.Code {
	case protocol.CodeModuleNotFound, protocol.CodePathOutsideRoot, protocol.CodeUnsupportedExtension:
		return true
	default:
		return false
	}
}

// findModuleSpecs unions dynamic require/import() with the ESM-only static
// forms when format is ESM. Deduplicates while preserving first-seen order
// (walk order matters for cache-friendliness, not correctness, but a
// deterministic order still makes debugging a graph dump far easier).
func findModuleSpecs(code, format string) []string {
	patterns := []*regexp.Regexp{dynamicSpecPattern}
	if format == transform.FormatESM {
		patterns = append(patterns, esmFromPattern, esmBareImportPattern)
	}

	seen := make(map[string]struct{})
	var out []string
	for _, pattern := range patterns {
		for _, match := range pattern.FindAllStringSubmatch(code, -1) {
			spec := match[1]
			if _, ok := seen[spec]; ok {
				continue
			}
			seen[spec] = struct{}{}
			out = append(out, spec)
		}
	}
	return out
}
