package protocol

// OKResponse builds a successful response carrying result and stamp.
func OKResponse(id string, result any, stamp Stamp) Response {
	return Response{ID: id, OK: true, Result: result, Stamp: stamp}
}

// ErrorResponse builds a failed response from any error. A *Error keeps its
// own code/message; any other error (a bug, not a protocol-aware failure)
// is reported as INTERNAL_ERROR rather than leaking an unstable Go error
// string as if it were a stable wire code.
func ErrorResponse(id string, err error, stamp Stamp) Response {
	var protoErr *Error
	if pe, ok := err.(*Error); ok {
		protoErr = pe
	} else {
		protoErr = &Error{Code: CodeInternalError, Message: err.Error()}
	}
	return Response{
		ID:    id,
		OK:    false,
		Error: &ErrorBody{Code: protoErr.Code, Message: protoErr.Message},
		Stamp: stamp,
	}
}
