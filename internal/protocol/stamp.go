package protocol

// BuildID identifies one built binary. Overridden at build time via
// `-ldflags "-X .../protocol.BuildID=<git sha or image tag>"` (see
// Dockerfile/Makefile); "dev" covers a plain `go run`/`go build` with no
// ldflags, so local runs still stamp something rather than an empty
// string.
var BuildID = "dev"

// EsbuildAPIVersion is the pinned esbuild module version, mirrored here so
// every stamp can report exactly which transform engine produced it
// without importing the transform package from protocol (would invert the
// dependency direction: transform already depends on protocol for error
// codes).
const EsbuildAPIVersion = "0.25.0"
