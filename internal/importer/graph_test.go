package importer

import (
	"path/filepath"
	"testing"

	"github.com/Margesh06/jiti-go-port/internal/transform"
)

func TestImportGraphWalksNestedTypeScript(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	write(t, filepath.Join(root, "entry.ts"), "import { n } from './dep'\nconsole.log(n)\n")
	write(t, filepath.Join(root, "dep.ts"), "export const n: number = 7\n")

	graph, err := newTestManager().ImportGraph(root, root, "./entry.ts", nil, "0.25.0", "build-1", false)
	if err != nil {
		t.Fatalf("ImportGraph: %v", err)
	}
	if len(graph.Modules) < 2 {
		t.Fatalf("modules = %d, want at least entry+dep", len(graph.Modules))
	}
	if _, ok := graph.Modules[graph.Path]; !ok {
		t.Fatal("modules map missing entry path")
	}
	if graph.Format != transform.FormatCJS {
		t.Fatalf("entry format = %q, want cjs", graph.Format)
	}
	if graph.EntryPromoted {
		t.Fatal("entry should not be promoted when nothing needs ESM")
	}
}

func TestImportGraphHandlesCycle(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	write(t, filepath.Join(root, "a.js"), "exports.a = 1; require('./b');\n")
	write(t, filepath.Join(root, "b.js"), "exports.b = 2; require('./a');\n")

	graph, err := newTestManager().ImportGraph(root, root, "./a.js", nil, "0.25.0", "build-1", false)
	if err != nil {
		t.Fatalf("ImportGraph: %v", err)
	}
	if len(graph.Modules) != 2 {
		t.Fatalf("modules = %d, want 2", len(graph.Modules))
	}
}

func TestImportGraphResolvesCjsToCts(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	write(t, filepath.Join(root, "parent.mts"), "export { child } from './child.cjs'\n")
	write(t, filepath.Join(root, "child.cts"), "export const child = 'ok'\n")

	graph, err := newTestManager().ImportGraph(root, root, "./parent.mts", nil, "0.25.0", "build-1", false)
	if err != nil {
		t.Fatalf("ImportGraph: %v", err)
	}
	if len(graph.Modules) < 2 {
		t.Fatalf("modules = %d, want parent+child", len(graph.Modules))
	}
}

// TLA entries emit ESM whose static `from "./sub"` and bare `import "./x"`
// specifiers are the only edges to walk (the require/import() regex misses
// them). The graph must preload those deps so the adapter can link them
// into the vm.SourceTextModule tree. Non-TLA files stay CJS — esbuild
// transforms each file independently — and the adapter is what bridges
// CJS<->ESM interop at eval time.
func TestImportGraphPreloadsESMEntryDeps(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	write(t, filepath.Join(root, "index.ts"),
		"import { v } from './sub'\nawait Promise.resolve(v)\nexport default {}\n")
	write(t, filepath.Join(root, "sub.ts"), "export const v: number = 1\n")
	write(t, filepath.Join(root, "async.mjs"), "export const asyncValue = await Promise.resolve('ok')\n")

	graph, err := newTestManager().ImportGraph(root, root, "./index.ts", nil, "0.25.0", "build-1", false)
	if err != nil {
		t.Fatalf("ImportGraph: %v", err)
	}
	if graph.Format != transform.FormatESM {
		t.Fatalf("entry format = %q, want esm", graph.Format)
	}
	subPath := canonical(t, filepath.Join(root, "sub.ts"))
	sub, ok := graph.Modules[subPath]
	if !ok {
		t.Fatalf("modules missing sub.ts %q; got %v", subPath, graph.Modules)
	}
	if sub.Format != transform.FormatCJS {
		t.Fatalf("sub.ts format = %q, want cjs (no TLA of its own)", sub.Format)
	}
	asyncPath := canonical(t, filepath.Join(root, "async.mjs"))
	if _, seen := graph.Modules[asyncPath]; seen {
		t.Fatalf("async.mjs was preloaded but nothing imports it: %v", graph.Modules)
	}
}

func TestImportGraphWalksStaticESMImportToTLALeaf(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	write(t, filepath.Join(root, "index.ts"),
		"import { asyncValue } from './async.mjs'\nawait Promise.resolve(asyncValue)\nexport default {}\n")
	write(t, filepath.Join(root, "async.mjs"), "export const asyncValue = await Promise.resolve('ok')\n")

	graph, err := newTestManager().ImportGraph(root, root, "./index.ts", nil, "0.25.0", "build-1", false)
	if err != nil {
		t.Fatalf("ImportGraph: %v", err)
	}
	asyncPath := canonical(t, filepath.Join(root, "async.mjs"))
	async, ok := graph.Modules[asyncPath]
	if !ok {
		t.Fatalf("modules missing async.mjs; got %v", graph.Modules)
	}
	if async.Format != transform.FormatESM {
		t.Fatalf("async.mjs format = %q, want esm (has TLA)", async.Format)
	}
}

// A CJS entry with a relative sibling that independently needs ESM format
// (its own top-level await) must be promoted to ESM itself, so the real ES
// module linker drives declaration-order evaluation instead of the
// adapter's eager pre-warm loop running the sibling's side effects first.
func TestImportGraphPromotesEntryWithESMSibling(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	write(t, filepath.Join(root, "index.ts"),
		"import './a'\nimport './b'\nimport './needs-esm'\n")
	write(t, filepath.Join(root, "a.ts"), "console.log('a')\n")
	write(t, filepath.Join(root, "b.ts"), "console.log('b')\n")
	write(t, filepath.Join(root, "needs-esm.ts"), "export const v = await Promise.resolve(1)\n")

	graph, err := newTestManager().ImportGraph(root, root, "./index.ts", nil, "0.25.0", "build-1", false)
	if err != nil {
		t.Fatalf("ImportGraph: %v", err)
	}
	if !graph.EntryPromoted {
		t.Fatal("want entry promoted to ESM")
	}
	if graph.Format != transform.FormatESM {
		t.Fatalf("entry format = %q, want esm after promotion", graph.Format)
	}
	entryModule := graph.Modules[graph.Path]
	if entryModule.Format != transform.FormatESM {
		t.Fatal("modules map entry not updated to match the promoted format")
	}
}

func TestImportGraphDoesNotPromoteWhenNoESMSibling(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	write(t, filepath.Join(root, "index.ts"), "import './a'\n")
	write(t, filepath.Join(root, "a.ts"), "console.log('a')\n")

	graph, err := newTestManager().ImportGraph(root, root, "./index.ts", nil, "0.25.0", "build-1", false)
	if err != nil {
		t.Fatalf("ImportGraph: %v", err)
	}
	if graph.EntryPromoted {
		t.Fatal("should not promote when no sibling needs ESM")
	}
}

// forceESM (Decision 30's second promotion trigger): bare pure-ESM npm
// dependencies are invisible to this graph walk (shouldPreload skips bare
// specifiers), so only the adapter — which can actually probe Node's own
// require() resolution — can decide this is needed. The graph must still
// honor an explicit request to promote regardless of what it can see.
func TestImportGraphForceESMPromotesEvenWithoutVisibleSibling(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	write(t, filepath.Join(root, "index.js"), "const x = require('some-pure-esm-package')\n")

	graph, err := newTestManager().ImportGraph(root, root, "./index.js", nil, "0.25.0", "build-1", true)
	if err != nil {
		t.Fatalf("ImportGraph: %v", err)
	}
	if !graph.EntryPromoted {
		t.Fatal("want entry promoted when forceESM is true")
	}
	if graph.Format != transform.FormatESM {
		t.Fatalf("entry format = %q, want esm", graph.Format)
	}
}

func TestImportGraphForceESMNoOpWhenAlreadyESM(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	write(t, filepath.Join(root, "index.ts"), "export const v = await Promise.resolve(1)\n")

	graph, err := newTestManager().ImportGraph(root, root, "./index.ts", nil, "0.25.0", "build-1", true)
	if err != nil {
		t.Fatalf("ImportGraph: %v", err)
	}
	if graph.EntryPromoted {
		t.Fatal("an already-ESM entry should not be reported as promoted")
	}
}

func TestFindModuleSpecs(t *testing.T) {
	t.Parallel()

	code := `require("./a"); import('./b'); require("fs"); import("node:path");`
	got := findModuleSpecs(code, transform.FormatCJS)
	if len(got) != 4 {
		t.Fatalf("got %#v", got)
	}
}

func TestFindModuleSpecsESMCovers(t *testing.T) {
	t.Parallel()

	code := "import x from \"./a\"\n" +
		"import { y } from \"./b\"\n" +
		"import \"./bare\"\n" +
		"export * from \"./c\"\n" +
		"const z = await import(\"./dynamic\")\n"
	got := findModuleSpecs(code, transform.FormatESM)

	wanted := map[string]bool{
		"./a": false, "./b": false, "./bare": false, "./c": false, "./dynamic": false,
	}
	for _, s := range got {
		if _, ok := wanted[s]; ok {
			wanted[s] = true
		}
	}
	for spec, seen := range wanted {
		if !seen {
			t.Fatalf("missing spec %q in %#v", spec, got)
		}
	}
}
