// Package daemon dispatches decoded NDJSON requests to the right
// collaborator (transform, resolve, importer) and stamps every response
// with build/cache provenance — the daemon owns wiring and the wire
// contract; it does no transforming or resolving itself.
package daemon

import (
	"github.com/Margesh06/jiti-go-port/internal/importer"
	"github.com/Margesh06/jiti-go-port/internal/protocol"
	"github.com/Margesh06/jiti-go-port/internal/resolve"
	"github.com/Margesh06/jiti-go-port/internal/transform"
)

// transformResult is op=transform's success payload.
type transformResult struct {
	Code   string `json:"code"`
	Loader string `json:"loader"`
	Format string `json:"format"`
}

// resolveResult is op=resolve's success payload.
type resolveResult struct {
	Path string `json:"path"`
}

// importModuleEntry is one preloaded module in an import graph, tagged with
// its emitted format so the adapter can pick the matching eval strategy
// (compileFunction for CJS, vm.SourceTextModule for ESM).
type importModuleEntry struct {
	Code   string `json:"code"`
	Format string `json:"format"`
}

// importResult is op=import's success payload.
type importResult struct {
	Code    string                       `json:"code"`
	Path    string                       `json:"path"`
	Format  string                       `json:"format"`
	Modules map[string]importModuleEntry `json:"modules,omitempty"`
	// EntryPromoted flags an entry force-transformed from CJS to ESM
	// because a reachable sibling is ESM-format, or because the adapter
	// explicitly asked for it (ForceESM) — the adapter uses this to decide
	// whether evaluating the entry before its siblings is safe.
	EntryPromoted bool `json:"entryPromoted,omitempty"`
}

// optionsResult is op=options' success payload — an echo of the daemon's
// current runtime configuration after applying any changes this request
// carried, so the adapter can confirm what actually took effect.
type optionsResult struct {
	FsCache bool              `json:"fsCache"`
	Aliases map[string]string `json:"aliases"`
	Debug   bool              `json:"debug"`
}

// baseStamp is the provenance shared by every response from one process:
// which esbuild API and which build produced it. Cache is filled in
// per-response.
type baseStamp struct {
	EsbuildAPI string
	BuildID    string
}

// Manager owns the daemon's runtime configuration and dispatches requests
// to its collaborators.
type Manager struct {
	resolve   *resolve.Manager
	transform *transform.Manager
	importer  *importer.Manager

	baseStamp baseStamp
	aliases   map[string]string
	fsCache   bool
	debug     bool
}

// NewManager wires a daemon around already-constructed collaborators (the
// caller decides cache-dir/fsCache wiring — see cmd/jiti-go, which is also
// where BuildID/esbuild API version get read from protocol.BuildID /
// transform... via protocol.EsbuildAPIVersion).
func NewManager(
	resolveManager *resolve.Manager,
	transformManager *transform.Manager,
	importerManager *importer.Manager,
	esbuildAPI, buildID string,
) *Manager {
	return &Manager{
		resolve:   resolveManager,
		transform: transformManager,
		importer:  importerManager,
		baseStamp: baseStamp{EsbuildAPI: esbuildAPI, BuildID: buildID},
		aliases:   map[string]string{},
	}
}

// HandleLine decodes one NDJSON request line and returns one NDJSON
// response line (including its own trailing content — callers just write
// it out). A decode failure still gets a stamped response: even "your
// request was malformed" must carry provenance, so the client can tell a
// protocol violation from a build/cache mismatch.
func (m *Manager) HandleLine(line []byte) protocol.Response {
	request, err := protocol.Decode(line)
	if err != nil {
		return protocol.ErrorResponse(request.ID, err, m.stamp(protocol.CacheMiss))
	}

	switch request.Op {
	case protocol.OpHello:
		return m.helloResponse(request)
	case protocol.OpTransform:
		return m.transformResponse(request)
	case protocol.OpResolve:
		return m.resolveResponse(request)
	case protocol.OpImport:
		return m.importResponse(request)
	case protocol.OpOptions:
		return m.optionsResponse(request)
	case protocol.OpRefuse:
		return m.refuseResponse(request)
	default:
		return protocol.ErrorResponse(
			request.ID,
			&protocol.Error{Code: protocol.CodeUnsupportedOp, Message: "operation is unsupported"},
			m.stamp(protocol.CacheMiss),
		)
	}
}

func (m *Manager) helloResponse(request protocol.Request) protocol.Response {
	stamp := m.stamp(protocol.CacheMiss)
	return protocol.OKResponse(request.ID, protocol.HelloResult{Protocol: protocol.ProtocolVersion, Stamp: stamp}, stamp)
}

func (m *Manager) transformResponse(request protocol.Request) protocol.Response {
	if request.Root == "" || request.Path == "" {
		return m.invalidRequest(request.ID, "root and path are required")
	}
	path, err := protocol.PathWithinRoot(request.Root, request.Path)
	if err != nil {
		return protocol.ErrorResponse(request.ID, err, m.stamp(protocol.CacheMiss))
	}
	result, err := m.transform.Transform(path, request.Source)
	if err != nil {
		return protocol.ErrorResponse(request.ID, err, m.stamp(protocol.CacheMiss))
	}
	return protocol.OKResponse(
		request.ID,
		transformResult{Code: result.Code, Loader: result.Loader, Format: result.Format},
		m.stamp(protocol.CacheMiss),
	)
}

func (m *Manager) resolveResponse(request protocol.Request) protocol.Response {
	if request.Root == "" || request.Path == "" {
		return m.invalidRequest(request.ID, "root and path are required")
	}
	resolved, err := m.resolve.Resolve(request.Root, request.Root, request.Path, m.aliases)
	if err != nil {
		return protocol.ErrorResponse(request.ID, err, m.stamp(protocol.CacheMiss))
	}
	return protocol.OKResponse(request.ID, resolveResult{Path: resolved}, m.stamp(protocol.CacheMiss))
}

func (m *Manager) importResponse(request protocol.Request) protocol.Response {
	if request.Root == "" || request.Path == "" {
		return m.invalidRequest(request.ID, "root and path are required")
	}
	graph, err := m.importer.ImportGraph(
		request.Root, request.Root, request.Path, m.aliases,
		m.baseStamp.EsbuildAPI, m.baseStamp.BuildID, request.ForceESM,
	)
	if err != nil {
		return protocol.ErrorResponse(request.ID, err, m.stamp(protocol.CacheMiss))
	}
	return protocol.OKResponse(
		request.ID,
		importResult{
			Code:          graph.Code,
			Path:          graph.Path,
			Format:        graph.Format,
			Modules:       modulesFromGraph(graph.Modules),
			EntryPromoted: graph.EntryPromoted,
		},
		m.stamp(graph.CacheStatus),
	)
}

func (m *Manager) optionsResponse(request protocol.Request) protocol.Response {
	if request.FsCache != nil {
		m.fsCache = *request.FsCache
	}
	if request.Debug != nil {
		m.debug = *request.Debug
	}
	if request.Aliases != nil {
		m.aliases = request.Aliases
	}
	return protocol.OKResponse(
		request.ID,
		optionsResult{FsCache: m.fsCache, Aliases: m.aliases, Debug: m.debug},
		m.stamp(protocol.CacheMiss),
	)
}

// refuseResponse gives a Node-only surface (register hooks, native/Bun
// integration, etc.) a stamped, explicit rejection rather than a partial or
// silently-wrong emulation — honest refusal over a fake green.
func (m *Manager) refuseResponse(request protocol.Request) protocol.Response {
	return protocol.ErrorResponse(
		request.ID,
		&protocol.Error{Code: protocol.CodeUnsupportedOp, Message: "operation is refused by design"},
		m.stamp(protocol.CacheMiss),
	)
}

func (m *Manager) invalidRequest(id, message string) protocol.Response {
	return protocol.ErrorResponse(
		id,
		&protocol.Error{Code: protocol.CodeInvalidRequest, Message: message},
		m.stamp(protocol.CacheMiss),
	)
}

func (m *Manager) stamp(cache string) protocol.Stamp {
	return protocol.Stamp{EsbuildAPI: m.baseStamp.EsbuildAPI, BuildID: m.baseStamp.BuildID, Cache: cache}
}

// modulesFromGraph copies the importer's structured modules into the wire
// type, keeping the JSON tag surface entirely in this package rather than
// leaking `json:"..."` tags into importer.ModuleEntry (which has no
// business knowing about the wire format).
func modulesFromGraph(src map[string]importer.ModuleEntry) map[string]importModuleEntry {
	if len(src) == 0 {
		return nil
	}
	out := make(map[string]importModuleEntry, len(src))
	for path, entry := range src {
		out[path] = importModuleEntry{Code: entry.Code, Format: entry.Format}
	}
	return out
}
