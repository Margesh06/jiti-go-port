package protocol

import (
	"errors"
	"strings"
	"testing"
)

func TestDecodeValidRequest(t *testing.T) {
	t.Parallel()

	req, err := Decode([]byte(`{"id":"1","op":"hello"}`))
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if req.ID != "1" || req.Op != "hello" {
		t.Fatalf("got %+v", req)
	}
}

func TestDecodeRejectsUnknownFields(t *testing.T) {
	t.Parallel()

	_, err := Decode([]byte(`{"id":"1","op":"hello","bogus":true}`))
	assertInvalidRequest(t, err)
}

func TestDecodeRejectsTrailingData(t *testing.T) {
	t.Parallel()

	_, err := Decode([]byte(`{"id":"1","op":"hello"}{"id":"2","op":"hello"}`))
	assertInvalidRequest(t, err)
}

func TestDecodeRequiresIDAndOp(t *testing.T) {
	t.Parallel()

	cases := []string{
		`{"op":"hello"}`,
		`{"id":"1"}`,
		`{}`,
	}
	for _, raw := range cases {
		_, err := Decode([]byte(raw))
		assertInvalidRequest(t, err)
	}
}

func TestDecodeRejectsOversizedSource(t *testing.T) {
	t.Parallel()

	huge := strings.Repeat("a", MaxSourceBytes+1)
	raw := []byte(`{"id":"1","op":"transform","source":"` + huge + `"}`)
	_, err := Decode(raw)

	var pe *Error
	if !errors.As(err, &pe) || pe.Code != CodeSourceTooLarge {
		t.Fatalf("want SOURCE_TOO_LARGE, got %v", err)
	}
}

func TestDecodeAcceptsForceESM(t *testing.T) {
	t.Parallel()

	req, err := Decode([]byte(`{"id":"1","op":"import","forceESM":true}`))
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if !req.ForceESM {
		t.Fatal("want ForceESM true")
	}
}

func assertInvalidRequest(t *testing.T, err error) {
	t.Helper()
	var pe *Error
	if !errors.As(err, &pe) || pe.Code != CodeInvalidRequest {
		t.Fatalf("want INVALID_REQUEST, got %v", err)
	}
}
