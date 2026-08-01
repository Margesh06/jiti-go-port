package transform

import (
	"errors"
	"strings"
	"testing"

	"github.com/evanw/esbuild/pkg/api"

	"github.com/Margesh06/jiti-go-port/internal/protocol"
)

func TestTransformStripsTypeScriptTypes(t *testing.T) {
	t.Parallel()

	src := "export interface User { name: string }\n" +
		"export const greet = (u: User): string => u.name\n"
	res, err := NewManager().Transform("fixtures/typescript/index.ts", src)
	if err != nil {
		t.Fatalf("Transform: %v", err)
	}
	if strings.Contains(res.Code, "interface") {
		t.Fatalf("interface not stripped:\n%s", res.Code)
	}
	if strings.Contains(res.Code, ": string") {
		t.Fatalf("type annotation not stripped:\n%s", res.Code)
	}
	if !strings.Contains(res.Code, "module.exports") {
		t.Fatalf("not converted to CommonJS:\n%s", res.Code)
	}
	if res.Loader != "ts" {
		t.Fatalf("want loader ts, got %q", res.Loader)
	}
	if res.Format != FormatCJS {
		t.Fatalf("want format cjs, got %q", res.Format)
	}
}

func TestTransformJSON(t *testing.T) {
	t.Parallel()

	res, err := NewManager().Transform("x.json", `{"a":1}`)
	if err != nil {
		t.Fatalf("Transform: %v", err)
	}
	if res.Loader != "json" {
		t.Fatalf("want loader json, got %q", res.Loader)
	}
	if !strings.Contains(res.Code, "module.exports") {
		t.Fatalf("want module.exports:\n%s", res.Code)
	}
}

func TestLoaderForPathMapsExtensions(t *testing.T) {
	t.Parallel()

	cases := map[string]struct {
		loader api.Loader
		name   string
	}{
		"index.ts":   {api.LoaderTS, "ts"},
		"index.mts":  {api.LoaderTS, "ts"},
		"index.cts":  {api.LoaderTS, "ts"},
		"index.tsx":  {api.LoaderTSX, "tsx"},
		"index.js":   {api.LoaderJS, "js"},
		"index.mjs":  {api.LoaderJS, "js"},
		"index.cjs":  {api.LoaderJS, "js"},
		"index.jsx":  {api.LoaderJSX, "jsx"},
		"index.json": {api.LoaderJSON, "json"},
	}
	for path, want := range cases {
		loader, name, err := loaderForPath(path)
		if err != nil {
			t.Fatalf("loaderForPath(%s): %v", path, err)
		}
		if loader != want.loader || name != want.name {
			t.Fatalf("loaderForPath(%s) = (%d, %q), want (%d, %q)",
				path, loader, name, want.loader, want.name)
		}
	}
}

func TestTransformJSXExtensions(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct{ path, loader string }{
		{"app.tsx", "tsx"},
		{"app.jsx", "jsx"},
	} {
		res, err := NewManager().Transform(tc.path, "const el = <h1>hi</h1>;\nconsole.log(el);")
		if err != nil {
			t.Fatalf("Transform(%s): %v", tc.path, err)
		}
		if res.Loader != tc.loader {
			t.Fatalf("Transform(%s): loader = %q, want %q", tc.path, res.Loader, tc.loader)
		}
		if strings.Contains(res.Code, "<h1>") {
			t.Fatalf("Transform(%s): JSX not compiled away:\n%s", tc.path, res.Code)
		}
	}
}

func TestTransformFallsBackToESMForTopLevelAwait(t *testing.T) {
	t.Parallel()

	res, err := NewManager().Transform("index.ts", "export const x = await Promise.resolve(1)\n")
	if err != nil {
		t.Fatalf("Transform: %v", err)
	}
	if res.Format != FormatESM {
		t.Fatalf("want format esm for top-level await, got %q", res.Format)
	}
}

func TestTransformSyntaxError(t *testing.T) {
	t.Parallel()

	_, err := NewManager().Transform("broken.ts", "export const = {\n")
	if err == nil {
		t.Fatal("expected TRANSFORM_FAILED")
	}
	var pe *protocol.Error
	if !errors.As(err, &pe) || pe.Code != protocol.CodeTransformFailed {
		t.Fatalf("want TRANSFORM_FAILED, got %v", err)
	}
	if len(pe.Message) > maxErrorMessageLen+3 {
		t.Fatalf("error message not truncated (len=%d)", len(pe.Message))
	}
}

func TestTransformUnsupportedExtension(t *testing.T) {
	t.Parallel()

	for _, path := range []string{"style.css", "data.yaml", "README.md"} {
		_, err := NewManager().Transform(path, "x")
		var pe *protocol.Error
		if !errors.As(err, &pe) || pe.Code != protocol.CodeUnsupportedExtension {
			t.Fatalf("Transform(%s): want UNSUPPORTED_EXTENSION, got %v", path, err)
		}
	}
}

func TestTransformESMForcesESMEvenWithoutTLA(t *testing.T) {
	t.Parallel()

	res, err := NewManager().TransformESM("index.ts", "export const x = 1\n")
	if err != nil {
		t.Fatalf("TransformESM: %v", err)
	}
	if res.Format != FormatESM {
		t.Fatalf("want format esm, got %q", res.Format)
	}
	if strings.Contains(res.Code, "module.exports") {
		t.Fatalf("TransformESM emitted CJS output:\n%s", res.Code)
	}
}

func TestOptionsFingerprintTracksTransformOptions(t *testing.T) {
	t.Parallel()

	cjs := options(api.LoaderTS, api.FormatCommonJS)
	esm := options(api.LoaderTS, api.FormatESModule)
	got := fingerprint(cjs, esm)
	if got != OptionsFingerprint() {
		// Loader is excluded from OptionsFingerprint by design (see its doc
		// comment) — LoaderNone there vs LoaderTS here must not change the
		// fingerprint's format/target/tsconfig portion.
		wantWithoutLoader := fingerprint(
			options(api.LoaderNone, api.FormatCommonJS),
			options(api.LoaderNone, api.FormatESModule),
		)
		if OptionsFingerprint() != wantWithoutLoader {
			t.Fatalf("OptionsFingerprint drifted from options()")
		}
	}
}

func TestExtensionsSharingLoaderNameShareOutput(t *testing.T) {
	t.Parallel()

	groups := [][]string{
		{"a.ts", "a.mts", "a.cts"},
		{"a.js", "a.mjs", "a.cjs"},
	}
	src := "export const x = 1\n"
	for _, group := range groups {
		first, err := NewManager().Transform(group[0], src)
		if err != nil {
			t.Fatalf("Transform(%s): %v", group[0], err)
		}
		for _, path := range group[1:] {
			got, err := NewManager().Transform(path, src)
			if err != nil {
				t.Fatalf("Transform(%s): %v", path, err)
			}
			if got.Code != first.Code {
				t.Fatalf("loader %q shared by %s and %s but output differs:\n---\n%s\n---\n%s",
					first.Loader, group[0], path, first.Code, got.Code)
			}
		}
	}
}

func TestTruncateMessage(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("a", maxErrorMessageLen+50)
	got := truncateMessage(long)
	if !strings.HasSuffix(got, "...") {
		t.Fatalf("want ellipsis suffix, got len=%d", len(got))
	}
	if len(got) != maxErrorMessageLen+3 {
		t.Fatalf("want len %d, got %d", maxErrorMessageLen+3, len(got))
	}
}
