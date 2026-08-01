package daemon

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Margesh06/jiti-go-port/internal/cache"
	"github.com/Margesh06/jiti-go-port/internal/importer"
	"github.com/Margesh06/jiti-go-port/internal/protocol"
	"github.com/Margesh06/jiti-go-port/internal/resolve"
	"github.com/Margesh06/jiti-go-port/internal/transform"
)

func newTestManager() *Manager {
	resolveManager := resolve.NewManager()
	transformManager := transform.NewManager()
	cacheManager := cache.NewManager(false, "")
	importerManager := importer.NewManager(resolveManager, transformManager, cacheManager)
	return NewManager(resolveManager, transformManager, importerManager, "0.25.0", "test-build")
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

func TestHelloReturnsProtocolVersionAndStamp(t *testing.T) {
	t.Parallel()

	resp := newTestManager().HandleLine([]byte(`{"id":"1","op":"hello"}`))
	if !resp.OK {
		t.Fatalf("hello failed: %+v", resp.Error)
	}
	if resp.Stamp.EsbuildAPI != "0.25.0" || resp.Stamp.BuildID != "test-build" {
		t.Fatalf("stamp = %+v", resp.Stamp)
	}
}

func TestUnknownOpIsUnsupported(t *testing.T) {
	t.Parallel()

	resp := newTestManager().HandleLine([]byte(`{"id":"1","op":"bogus"}`))
	if resp.OK {
		t.Fatal("want failure for unknown op")
	}
	if resp.Error.Code != protocol.CodeUnsupportedOp {
		t.Fatalf("got %q", resp.Error.Code)
	}
	// Even a malformed/unsupported request still carries a valid stamp —
	// the client's anti-cheat pinning must never see a zero-value stamp.
	if resp.Stamp.EsbuildAPI == "" {
		t.Fatal("stamp missing on error response")
	}
}

func TestDecodeFailureStillStamped(t *testing.T) {
	t.Parallel()

	resp := newTestManager().HandleLine([]byte(`not json`))
	if resp.OK {
		t.Fatal("want failure for invalid JSON")
	}
	if resp.Error.Code != protocol.CodeInvalidRequest {
		t.Fatalf("got %q", resp.Error.Code)
	}
	if resp.Stamp.EsbuildAPI != "0.25.0" {
		t.Fatal("decode failure must still be stamped")
	}
}

func TestTransformOpStripsTypes(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	m := newTestManager()
	resp := m.HandleLine([]byte(
		`{"id":"1","op":"transform","root":"` + root + `","path":"a.ts","source":"const x: number = 1"}`,
	))
	if !resp.OK {
		t.Fatalf("transform failed: %+v", resp.Error)
	}
	result, ok := resp.Result.(transformResult)
	if !ok {
		t.Fatalf("result type = %T", resp.Result)
	}
	if result.Loader != "ts" {
		t.Fatalf("loader = %q", result.Loader)
	}
}

func TestTransformRejectsPathEscape(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	resp := newTestManager().HandleLine([]byte(
		`{"id":"1","op":"transform","root":"` + root + `","path":"../outside.ts","source":"const x = 1"}`,
	))
	if resp.OK {
		t.Fatal("want failure for path escaping root")
	}
	if resp.Error.Code != protocol.CodePathOutsideRoot {
		t.Fatalf("got %q", resp.Error.Code)
	}
}

func TestImportOpWalksGraph(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	write(t, filepath.Join(root, "index.ts"), "import { n } from './dep'\nconsole.log(n)\n")
	write(t, filepath.Join(root, "dep.ts"), "export const n: number = 1\n")

	resp := newTestManager().HandleLine([]byte(
		`{"id":"1","op":"import","root":"` + root + `","path":"./index.ts"}`,
	))
	if !resp.OK {
		t.Fatalf("import failed: %+v", resp.Error)
	}
	result, ok := resp.Result.(importResult)
	if !ok {
		t.Fatalf("result type = %T", resp.Result)
	}
	if len(result.Modules) < 2 {
		t.Fatalf("modules = %d, want at least 2", len(result.Modules))
	}
}

func TestImportOpForwardsForceESM(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	write(t, filepath.Join(root, "index.js"), "require('some-pure-esm-package')\n")

	resp := newTestManager().HandleLine([]byte(
		`{"id":"1","op":"import","root":"` + root + `","path":"./index.js","forceESM":true}`,
	))
	if !resp.OK {
		t.Fatalf("import failed: %+v", resp.Error)
	}
	result := resp.Result.(importResult)
	if !result.EntryPromoted {
		t.Fatal("want EntryPromoted true when forceESM requested")
	}
	if result.Format != transform.FormatESM {
		t.Fatalf("format = %q, want esm", result.Format)
	}
}

func TestOptionsAppliesAndEchoesAliases(t *testing.T) {
	t.Parallel()

	m := newTestManager()
	resp := m.HandleLine([]byte(`{"id":"1","op":"options","aliases":{"~/*":"./*"}}`))
	if !resp.OK {
		t.Fatalf("options failed: %+v", resp.Error)
	}
	result := resp.Result.(optionsResult)
	if result.Aliases["~/*"] != "./*" {
		t.Fatalf("aliases = %+v", result.Aliases)
	}

	// A subsequent import must actually use the alias just configured.
	root := t.TempDir()
	write(t, filepath.Join(root, "src", "config.ts"), "export const appName = 'x'\n")
	m.aliases = result.Aliases // simulate the daemon's own persisted state

	importResp := m.HandleLine([]byte(
		`{"id":"2","op":"import","root":"` + root + `","path":"~/src/config.ts"}`,
	))
	if !importResp.OK {
		t.Fatalf("aliased import failed: %+v", importResp.Error)
	}
}

func TestRefuseOpIsAlwaysUnsupported(t *testing.T) {
	t.Parallel()

	resp := newTestManager().HandleLine([]byte(`{"id":"1","op":"refuse"}`))
	if resp.OK {
		t.Fatal("refuse must never succeed")
	}
	if resp.Error.Code != protocol.CodeUnsupportedOp {
		t.Fatalf("got %q", resp.Error.Code)
	}
}
