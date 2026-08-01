// Package protocol defines the NDJSON wire contract between the jiti-go
// daemon and its Node adapter: one JSON request per line in, one JSON
// response per line out, every response carrying a provenance stamp.
package protocol

// ProtocolVersion is returned by op=hello so the adapter can refuse to talk
// to an incompatible daemon rather than guess.
const ProtocolVersion = 1

// MaxSourceBytes is the SOURCE_TOO_LARGE threshold (1 MiB).
const MaxSourceBytes = 1 << 20

// Ops the daemon understands over the wire.
const (
	OpHello     = "hello"
	OpTransform = "transform"
	OpResolve   = "resolve"
	OpImport    = "import"
	OpOptions   = "options"
	OpRefuse    = "refuse"
)

// Cache hit/miss values carried on Stamp.Cache.
const (
	CacheHit  = "hit"
	CacheMiss = "miss"
)

// Stable error codes. The adapter and tests key off these, never off
// message text, so wording can change without breaking anything upstream.
const (
	CodeInvalidRequest       = "INVALID_REQUEST"
	CodeSourceTooLarge       = "SOURCE_TOO_LARGE"
	CodePathOutsideRoot      = "PATH_OUTSIDE_ROOT"
	CodeModuleNotFound       = "MODULE_NOT_FOUND"
	CodeUnsupportedExtension = "UNSUPPORTED_EXTENSION"
	CodeUnsupportedOp        = "UNSUPPORTED_OP"
	CodeTransformFailed      = "TRANSFORM_FAILED"
	CodeCacheFailed          = "CACHE_FAILED"
	CodeStampMismatch        = "STAMP_MISMATCH"
	CodeInternalError        = "INTERNAL_ERROR"
)

// Request is one decoded NDJSON request line. Every field beyond id/op is
// optional and op-specific; Decode rejects anything not listed here so a
// typo'd or forged field fails loudly instead of being silently ignored.
type Request struct {
	ID       string            `json:"id"`
	Op       string            `json:"op"`
	Root     string            `json:"root,omitempty"`
	Path     string            `json:"path,omitempty"`
	Source   string            `json:"source,omitempty"`
	FsCache  *bool             `json:"fsCache,omitempty"`
	Aliases  map[string]string `json:"aliases,omitempty"`
	Debug    *bool             `json:"debug,omitempty"`
	ForceESM bool              `json:"forceESM,omitempty"`
}

// Stamp is mandatory provenance on every response: which esbuild API and
// build the daemon is running, and whether this specific answer was served
// from cache. The adapter pins the first stamp it sees and refuses any
// later response whose esbuild_api/build_id drifts (a rebuilt daemon mid
// test-run must not silently keep serving stale answers).
type Stamp struct {
	EsbuildAPI string `json:"esbuild_api"`
	BuildID    string `json:"build_id"`
	Cache      string `json:"cache"`
}

// ErrorBody is the payload on a failed response.
type ErrorBody struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// Response is one encoded NDJSON response line.
type Response struct {
	ID     string     `json:"id"`
	OK     bool       `json:"ok"`
	Result any        `json:"result,omitempty"`
	Error  *ErrorBody `json:"error,omitempty"`
	Stamp  Stamp      `json:"stamp"`
}

// HelloResult is op=hello's success payload.
type HelloResult struct {
	Protocol int   `json:"protocol"`
	Stamp    Stamp `json:"stamp"`
}

// Error is a protocol-level failure with a stable code, distinct from an
// arbitrary Go error so callers can always recover a wire-safe code/message
// pair to put in a Response.
type Error struct {
	Code    string
	Message string
}

func (e *Error) Error() string {
	if e.Message == "" {
		return e.Code
	}
	return e.Code + ": " + e.Message
}
