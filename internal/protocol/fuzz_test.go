package protocol

import (
	"path/filepath"
	"testing"
)

// codeAllowlist is every code Decode is allowed to produce. A fuzz-found
// input that decodes to an error with a code outside this set means Decode
// panicked into an untyped error somewhere, or a new failure path was added
// without a matching stable code — either way, a real bug, not a false
// positive.
var codeAllowlist = map[string]bool{
	CodeInvalidRequest: true,
	CodeSourceTooLarge: true,
}

func FuzzDecode(f *testing.F) {
	f.Add(`{"id":"1","op":"hello"}`)
	f.Add(`{"id":"1","op":"transform","source":"const x = 1"}`)
	f.Add(`{"id":"1","op":"import","path":"./x.ts","root":"/tmp"}`)
	f.Add(`{}`)
	f.Add(`not json at all`)
	f.Add(`{"id":"1","op":"hello"}{"id":"2","op":"hello"}`)
	f.Add(`{"id":"1","op":"hello","unknown":1}`)

	f.Fuzz(func(t *testing.T, raw string) {
		req, err := Decode([]byte(raw))
		if err == nil {
			if req.ID == "" || req.Op == "" {
				t.Fatalf("nil error but missing id/op: %+v", req)
			}
			if len(req.Source) > MaxSourceBytes {
				t.Fatalf("nil error but source exceeds cap: %d bytes", len(req.Source))
			}
			return
		}
		pe, ok := err.(*Error)
		if !ok {
			t.Fatalf("error is not *protocol.Error: %v (%T)", err, err)
		}
		if !codeAllowlist[pe.Code] {
			t.Fatalf("unexpected error code %q for input %q", pe.Code, raw)
		}
	})
}

func FuzzPathWithinRoot(f *testing.F) {
	f.Add("src/index.ts")
	f.Add("../outside.ts")
	f.Add("../../etc/passwd")
	f.Add("")
	f.Add(".")
	f.Add("..")
	f.Add("a/../../b")
	f.Add("/absolute/elsewhere")

	f.Fuzz(func(t *testing.T, value string) {
		root := t.TempDir()
		resolved, err := PathWithinRoot(root, value)
		if err == nil {
			rel, relErr := filepath.Rel(root, resolved)
			if relErr != nil || !filepath.IsLocal(rel) {
				t.Fatalf("accepted %q but it escapes root: resolved=%q", value, resolved)
			}
			return
		}
		pe, ok := err.(*Error)
		if !ok {
			t.Fatalf("error is not *protocol.Error: %v (%T)", err, err)
		}
		if pe.Code != CodePathOutsideRoot || pe.Message != pathOutsideRootMessage {
			t.Fatalf("rejection drifted from the closed allowlist: %+v", pe)
		}
	})
}
