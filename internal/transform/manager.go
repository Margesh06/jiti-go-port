// Package transform strips TypeScript/JSX and normalizes module format
// using esbuild's native Go API — no Node, no Babel, no shelling out to a
// separate compiler process (Rule 05: no Node runtime inside Go).
package transform

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/evanw/esbuild/pkg/api"

	"github.com/Margesh06/jiti-go-port/internal/protocol"
)

// maxErrorMessageLen caps esbuild error text in responses, so a pathological
// error never balloons a response line.
const maxErrorMessageLen = 200

// Module-format tags carried on Result and folded into cache keys.
const (
	FormatCJS = "cjs"
	FormatESM = "esm"
)

// Result is the output of one transform.
type Result struct {
	Code   string
	Loader string
	// Format is "cjs" (default) or "esm" (top-level-await fallback, or a
	// forced-ESM promotion — see TransformESM).
	Format string
}

// Manager is a stateless wrapper around esbuild's Transform API.
type Manager struct{}

// NewManager returns a Manager. No state to initialize — esbuild's
// Transform is a pure function of (source, options).
func NewManager() *Manager {
	return &Manager{}
}

// Loader reports the stable loader name Transform would use for path,
// without actually transforming anything — used by the importer to key
// cache entries by loader identity rather than raw extension (several
// extensions share one loader; see OptionsFingerprint's caller).
func (m *Manager) Loader(path string) (string, error) {
	_, name, err := loaderForPath(path)
	return name, err
}

// tsconfigRaw turns on legacy experimentalDecorators/emitDecoratorMetadata
// so parameter and class decorators in decorator-heavy TS actually compile;
// esbuild does not enable these by default the way tsc's own default
// tsconfig historically has for jiti-adjacent codebases.
const tsconfigRaw = `{"compilerOptions":{"experimentalDecorators":true,"emitDecoratorMetadata":true}}`

func options(loader api.Loader, format api.Format) api.TransformOptions {
	return api.TransformOptions{
		Loader:      loader,
		Format:      format,
		Target:      api.ES2022,
		TsconfigRaw: tsconfigRaw,
		// Sourcefile is deliberately omitted: output must be path-independent
		// so the content-addressed cache key never includes a path component.
	}
}

// OptionsFingerprint identifies the option set Transform can produce, so a
// cache key invalidates the moment options() changes shape. Both format
// variants are included because a single source can emit either, depending
// on TLA. Loader is excluded — the importer already keys cache entries by
// loader name separately — so a stable placeholder stands in for it here.
func OptionsFingerprint() string {
	return fingerprint(
		options(api.LoaderNone, api.FormatCommonJS),
		options(api.LoaderNone, api.FormatESModule),
	)
}

// fingerprint renders the option structs themselves, not a hand-maintained
// summary of them — a summary silently drifts the moment a field is added
// to options() and serves stale cached output forever after. %#v covers
// every field and prints maps in sorted key order, so it's stable run to
// run.
func fingerprint(optionSets ...api.TransformOptions) string {
	rendered := make([]string, len(optionSets))
	for i, set := range optionSets {
		rendered[i] = fmt.Sprintf("%#v", set)
	}
	return strings.Join(rendered, "|")
}

// Transform transpiles source, defaulting to CommonJS output and falling
// back to ESM only for the specific top-level-await/CJS conflict (a
// top-level await literally cannot compile to a CommonJS function body).
func (m *Manager) Transform(path, source string) (Result, error) {
	loader, name, err := loaderForPath(path)
	if err != nil {
		return Result{}, err
	}
	cjs := api.Transform(source, options(loader, api.FormatCommonJS))
	if len(cjs.Errors) == 0 {
		return Result{Code: string(cjs.Code), Loader: name, Format: FormatCJS}, nil
	}
	if hasTopLevelAwaitCJSError(cjs.Errors) {
		esm := api.Transform(source, options(loader, api.FormatESModule))
		if len(esm.Errors) == 0 {
			return Result{Code: string(esm.Code), Loader: name, Format: FormatESM}, nil
		}
	}
	return Result{}, &protocol.Error{
		Code:    protocol.CodeTransformFailed,
		Message: truncateMessage(cjs.Errors[0].Text),
	}
}

// TransformESM forces ESM-format emission, skipping the CJS-first attempt
// and its cache path entirely. Used only by the importer graph to promote
// an entry that is naturally CJS-format to ESM when it has a reachable
// ESM-format dependency: mixing a synchronously-evaluated CJS entry with an
// eagerly-pre-evaluated ESM sibling breaks declaration-order evaluation
// (the sibling's top-level side effects would run before the entry's own
// earlier-declared imports do). Deliberately uncached: the promotion
// condition is rare, and reusing Transform's normal cache key here would
// risk colliding with a natural CJS transform of the same source.
func (m *Manager) TransformESM(path, source string) (Result, error) {
	loader, name, err := loaderForPath(path)
	if err != nil {
		return Result{}, err
	}
	esm := api.Transform(source, options(loader, api.FormatESModule))
	if len(esm.Errors) != 0 {
		return Result{}, &protocol.Error{
			Code:    protocol.CodeTransformFailed,
			Message: truncateMessage(esm.Errors[0].Text),
		}
	}
	return Result{Code: string(esm.Code), Loader: name, Format: FormatESM}, nil
}

// hasTopLevelAwaitCJSError inspects esbuild's error text for the specific
// TLA/CJS clash. String matching is fragile in general, but the message is
// stable across the pinned esbuild version, and the alternative (an AST
// scan for top-level await in Go, duplicating esbuild's own parser logic)
// is out of scope for what is, in practice, a narrow fallback signal.
func hasTopLevelAwaitCJSError(errs []api.Message) bool {
	for _, e := range errs {
		if strings.Contains(e.Text, "Top-level await") && strings.Contains(e.Text, "cjs") {
			return true
		}
	}
	return false
}

// loaderForPath maps a file extension to the esbuild loader that strips its
// syntax and the stable loader name used in cache keys. Extensions that
// differ only in how Node distinguishes CJS from ESM (.ts/.mts/.cts,
// .js/.mjs/.cjs) share one loader — esbuild infers CJS-vs-ESM output from
// the source itself, not the input extension.
func loaderForPath(path string) (api.Loader, string, error) {
	switch filepath.Ext(path) {
	case ".ts", ".mts", ".cts":
		return api.LoaderTS, "ts", nil
	case ".tsx":
		return api.LoaderTSX, "tsx", nil
	case ".js", ".mjs", ".cjs":
		return api.LoaderJS, "js", nil
	case ".jsx":
		return api.LoaderJSX, "jsx", nil
	case ".json":
		return api.LoaderJSON, "json", nil
	default:
		ext := filepath.Ext(path)
		msg := "unsupported extension"
		if ext != "" {
			msg += ": " + ext
		} else {
			msg += ": path has no extension"
		}
		return api.LoaderNone, "", &protocol.Error{
			Code:    protocol.CodeUnsupportedExtension,
			Message: msg,
		}
	}
}

func truncateMessage(text string) string {
	if len(text) <= maxErrorMessageLen {
		return text
	}
	return strings.ToValidUTF8(text[:maxErrorMessageLen], "") + "..."
}
