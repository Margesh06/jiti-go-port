// Package importer ties resolution, transformation, and caching together:
// one call resolves a specifier, transforms its content, and caches the
// result by exact content + transform provenance, so identical input never
// pays for esbuild twice.
package importer

import (
	"encoding/json"
	"os"

	"github.com/Margesh06/jiti-go-port/internal/cache"
	"github.com/Margesh06/jiti-go-port/internal/protocol"
	"github.com/Margesh06/jiti-go-port/internal/resolve"
	"github.com/Margesh06/jiti-go-port/internal/transform"
)

// Result is one resolved-and-transformed module.
type Result struct {
	Code        string
	Path        string
	CacheStatus string
	// Format is a deterministic function of the source (top-level-await
	// forces ESM), carried out of the importer so the daemon can tag each
	// graph entry with it and the adapter can pick the matching eval
	// strategy (compileFunction for CJS, vm.SourceTextModule for ESM).
	Format string
}

// Manager coordinates Resolve, Transform, and Cache for one daemon
// process's lifetime.
type Manager struct {
	Resolve   *resolve.Manager
	Transform *transform.Manager
	Cache     *cache.Manager
}

// NewManager wires the three collaborators together.
func NewManager(resolveManager *resolve.Manager, transformManager *transform.Manager, cacheManager *cache.Manager) *Manager {
	return &Manager{Resolve: resolveManager, Transform: transformManager, Cache: cacheManager}
}

// cachedModule is what one cache slot holds on disk/in memory. Format can't
// be recovered from the transformed code alone, so it round-trips through
// the cache alongside it, rather than being re-derived (which would mean
// re-running the CJS-then-maybe-ESM logic just to recover a tag already
// known at compute time) or re-keyed by format (which would double the
// cache's storage for every module that only ever needs one format).
type cachedModule struct {
	Code   string `json:"code"`
	Format string `json:"format"`
}

// Import resolves spec and returns its cached-or-fresh transform. The cache
// key folds in the transform provenance (esbuildAPI, buildID, loader,
// options fingerprint) alongside the source itself, so a rebuilt daemon or
// changed transform options never serves stale output under an old key.
func (m *Manager) Import(
	root, fromDir, spec string,
	aliases map[string]string,
	esbuildAPI, buildID string,
) (Result, error) {
	absPath, err := m.Resolve.Resolve(root, fromDir, spec, aliases)
	if err != nil {
		return Result{}, err
	}
	source, err := os.ReadFile(absPath)
	if err != nil {
		return Result{}, &protocol.Error{
			Code:    protocol.CodeInternalError,
			Message: "resolved module could not be read",
		}
	}
	loader, err := m.Transform.Loader(absPath)
	if err != nil {
		return Result{}, err
	}

	key := cache.CacheKey(esbuildAPI, buildID, loader, transform.OptionsFingerprint(), string(source))
	encoded, hit, err := m.Cache.GetOrCompute(key, func() (string, error) {
		result, transformErr := m.Transform.Transform(absPath, string(source))
		if transformErr != nil {
			return "", transformErr
		}
		payload, _ := json.Marshal(cachedModule{Code: result.Code, Format: result.Format})
		return string(payload), nil
	})
	if err != nil {
		return Result{}, err
	}

	var module cachedModule
	if err := json.Unmarshal([]byte(encoded), &module); err != nil {
		return Result{}, &protocol.Error{
			Code:    protocol.CodeCacheFailed,
			Message: "cached transform entry could not be decoded",
		}
	}

	status := protocol.CacheMiss
	if hit {
		status = protocol.CacheHit
	}
	return Result{Code: module.Code, Path: absPath, CacheStatus: status, Format: module.Format}, nil
}
