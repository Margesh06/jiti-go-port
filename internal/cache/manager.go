// Package cache provides a single-flight, content-addressed compute cache
// with an optional filesystem-backed second tier — the importer's own
// caching layer, not something transform/resolve need to know about.
package cache

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"sync"
)

// CacheKey derives a stable, content-addressed key from every input that
// can change the transform's output: which esbuild API/build produced it,
// the loader identity, the exact option set in play, and the source text
// itself. Any one of these changing must change the key — a stale hit
// serving output from a different esbuild pin or option set would be a
// silent correctness bug, not a performance one.
func CacheKey(esbuildAPI, buildID, loader, optionsFingerprint, source string) string {
	h := sha256.New()
	for _, part := range []string{esbuildAPI, buildID, loader, optionsFingerprint, source} {
		h.Write([]byte(part))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

// call is one in-flight (or just-finished) compute, shared by every caller
// that asks for the same key while it's running.
type call struct {
	done  chan struct{}
	value string
	err   error
}

// Manager is a single-flight compute cache with an optional filesystem
// second tier. Safe for concurrent use: the daemon may have several
// requests resolving the same import concurrently (a fixture that's
// required from more than one place in its own graph), and each should
// compute the transform exactly once, not once per caller.
type Manager struct {
	mu        sync.Mutex
	completed map[string]string
	inFlight  map[string]*call

	fsCache bool
	dir     string
}

// NewManager returns a Manager. When fsCache is true, computed values also
// persist under dir (keyed by the same content-addressed key), surviving
// process restarts; when false, caching is in-memory-only for this
// process's lifetime — but still persists for the lifetime of this Manager
// (completed results are never evicted), not just for the duration of one
// in-flight computation.
func NewManager(fsCache bool, dir string) *Manager {
	return &Manager{
		completed: make(map[string]string),
		inFlight:  make(map[string]*call),
		fsCache:   fsCache,
		dir:       dir,
	}
}

// GetOrCompute returns the cached value for key, computing it via compute
// exactly once even under concurrent callers, and reusing that result for
// every later, non-concurrent caller too. hit reports whether this specific
// call avoided running compute itself — because a prior completed result
// was already in memory, another concurrent caller's in-flight computation
// was reused, or a filesystem-cached value from an earlier process was
// found.
func (m *Manager) GetOrCompute(key string, compute func() (string, error)) (value string, hit bool, err error) {
	m.mu.Lock()
	if v, ok := m.completed[key]; ok {
		m.mu.Unlock()
		return v, true, nil
	}
	if existing, ok := m.inFlight[key]; ok {
		m.mu.Unlock()
		<-existing.done
		return existing.value, true, existing.err
	}
	if m.fsCache {
		if cached, ok := m.readFS(key); ok {
			m.completed[key] = cached
			m.mu.Unlock()
			return cached, true, nil
		}
	}
	c := &call{done: make(chan struct{})}
	m.inFlight[key] = c
	m.mu.Unlock()

	c.value, c.err = compute()
	if c.err == nil && m.fsCache {
		m.writeFS(key, c.value)
	}
	close(c.done)

	m.mu.Lock()
	delete(m.inFlight, key)
	if c.err == nil {
		m.completed[key] = c.value
	}
	m.mu.Unlock()

	return c.value, false, c.err
}

func (m *Manager) readFS(key string) (string, bool) {
	data, err := os.ReadFile(filepath.Join(m.dir, key))
	if err != nil {
		return "", false
	}
	return string(data), true
}

func (m *Manager) writeFS(key, value string) {
	if err := os.MkdirAll(m.dir, 0o755); err != nil {
		return
	}
	// Best-effort: a failed cache write must never fail the request that
	// triggered it — the value it's trying to persist has already been
	// computed and is being returned regardless.
	_ = os.WriteFile(filepath.Join(m.dir, key), []byte(value), 0o600)
}
