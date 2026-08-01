package protocol

import (
	"bytes"
	"encoding/json"
	"fmt"
)

// Decode strictly unmarshals one NDJSON request line. Unknown fields and
// trailing data both fail with INVALID_REQUEST rather than being silently
// dropped — a malformed line should never be misread as a smaller, valid
// one. The returned Request is best-effort on error: only ID may be
// meaningful, so callers can still echo the client's id back on a failed
// response; it is "" when even that couldn't be recovered.
func Decode(raw []byte) (Request, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()

	var req Request
	if err := decoder.Decode(&req); err != nil {
		return req, &Error{Code: CodeInvalidRequest, Message: err.Error()}
	}
	if decoder.More() {
		return req, &Error{
			Code:    CodeInvalidRequest,
			Message: "trailing data after request",
		}
	}
	if req.ID == "" || req.Op == "" {
		return req, &Error{
			Code:    CodeInvalidRequest,
			Message: "id and op are required",
		}
	}
	if req.Source != "" {
		if err := ValidateSource(req.Source); err != nil {
			return req, err
		}
	}
	return req, nil
}

// ValidateSource rejects sources over MaxSourceBytes before anything tries
// to transform them.
func ValidateSource(source string) error {
	if len(source) > MaxSourceBytes {
		return &Error{
			Code:    CodeSourceTooLarge,
			Message: fmt.Sprintf("source exceeds %d bytes", MaxSourceBytes),
		}
	}
	return nil
}
