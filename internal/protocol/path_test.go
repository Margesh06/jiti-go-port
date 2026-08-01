package protocol

import (
	"errors"
	"path/filepath"
	"testing"
)

func TestPathWithinRootAcceptsNested(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	got, err := PathWithinRoot(root, "src/index.ts")
	if err != nil {
		t.Fatalf("PathWithinRoot: %v", err)
	}
	want := filepath.Join(root, "src", "index.ts")
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestPathWithinRootRejectsEscape(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	cases := []string{
		"../outside.ts",
		"../../etc/passwd",
		"a/../../b",
	}
	for _, value := range cases {
		_, err := PathWithinRoot(root, value)
		var pe *Error
		if !errors.As(err, &pe) || pe.Code != CodePathOutsideRoot {
			t.Fatalf("value %q: want PATH_OUTSIDE_ROOT, got %v", value, err)
		}
		if pe.Message != pathOutsideRootMessage {
			t.Fatalf("value %q: message drifted: %q", value, pe.Message)
		}
	}
}

func TestPathWithinRootRejectsSiblingWithSharedPrefix(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	sibling := root + "-sibling"
	_, err := PathWithinRoot(root, filepath.Join("..", filepath.Base(sibling), "x.ts"))
	var pe *Error
	if !errors.As(err, &pe) || pe.Code != CodePathOutsideRoot {
		t.Fatalf("want PATH_OUTSIDE_ROOT, got %v", err)
	}
}
