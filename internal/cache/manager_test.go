package cache

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"
)

func TestCacheKeyDeterministicAndSensitiveToEveryInput(t *testing.T) {
	t.Parallel()

	base := CacheKey("0.25.0", "build-1", "ts", "fp", "const x = 1")
	if base != CacheKey("0.25.0", "build-1", "ts", "fp", "const x = 1") {
		t.Fatal("same inputs produced different keys")
	}

	variants := []string{
		CacheKey("0.25.1", "build-1", "ts", "fp", "const x = 1"),
		CacheKey("0.25.0", "build-2", "ts", "fp", "const x = 1"),
		CacheKey("0.25.0", "build-1", "js", "fp", "const x = 1"),
		CacheKey("0.25.0", "build-1", "ts", "fp2", "const x = 1"),
		CacheKey("0.25.0", "build-1", "ts", "fp", "const x = 2"),
	}
	for i, v := range variants {
		if v == base {
			t.Fatalf("variant %d collided with base key", i)
		}
	}
}

func TestGetOrComputeCachesInMemory(t *testing.T) {
	t.Parallel()

	m := NewManager(false, "")
	var calls int32
	compute := func() (string, error) {
		atomic.AddInt32(&calls, 1)
		return "value", nil
	}

	v1, hit1, err := m.GetOrCompute("k", compute)
	if err != nil || hit1 || v1 != "value" {
		t.Fatalf("first call: v=%q hit=%v err=%v", v1, hit1, err)
	}
	if calls != 1 {
		t.Fatalf("compute called %d times, want 1", calls)
	}
}

func TestGetOrComputeSingleFlightUnderConcurrency(t *testing.T) {
	t.Parallel()

	m := NewManager(false, "")
	var calls int32
	release := make(chan struct{})
	compute := func() (string, error) {
		atomic.AddInt32(&calls, 1)
		<-release
		return "value", nil
	}

	const workers = 20
	var wg sync.WaitGroup
	results := make([]string, workers)
	wg.Add(workers)
	for i := range workers {
		go func(i int) {
			defer wg.Done()
			v, _, _ := m.GetOrCompute("shared-key", compute)
			results[i] = v
		}(i)
	}
	close(release)
	wg.Wait()

	if calls != 1 {
		t.Fatalf("compute ran %d times under %d concurrent callers, want 1", calls, workers)
	}
	for i, v := range results {
		if v != "value" {
			t.Fatalf("worker %d got %q", i, v)
		}
	}
}

func TestGetOrComputePropagatesError(t *testing.T) {
	t.Parallel()

	m := NewManager(false, "")
	wantErr := errors.New("boom")
	_, hit, err := m.GetOrCompute("k", func() (string, error) { return "", wantErr })
	if hit {
		t.Fatal("want hit=false for a fresh compute")
	}
	if !errors.Is(err, wantErr) {
		t.Fatalf("got %v, want %v", err, wantErr)
	}
}

func TestGetOrComputeFSCachePersistsAcrossManagers(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	first := NewManager(true, dir)
	var calls int32
	compute := func() (string, error) {
		atomic.AddInt32(&calls, 1)
		return "value", nil
	}

	if _, hit, err := first.GetOrCompute("k", compute); err != nil || hit {
		t.Fatalf("first manager: hit=%v err=%v", hit, err)
	}

	second := NewManager(true, dir)
	v, hit, err := second.GetOrCompute("k", compute)
	if err != nil {
		t.Fatalf("second manager: %v", err)
	}
	if !hit {
		t.Fatal("want fs-cache hit from a fresh Manager sharing the same dir")
	}
	if v != "value" {
		t.Fatalf("got %q", v)
	}
	if calls != 1 {
		t.Fatalf("compute ran %d times, want 1 (second manager should have hit the fs cache)", calls)
	}
}

func TestGetOrComputeWithoutFSCacheDoesNotPersist(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	first := NewManager(false, dir)
	first.GetOrCompute("k", func() (string, error) { return "value", nil })

	second := NewManager(false, dir)
	var calls int32
	_, hit, _ := second.GetOrCompute("k", func() (string, error) {
		atomic.AddInt32(&calls, 1)
		return "value", nil
	})
	if hit {
		t.Fatal("fs cache disabled but got a hit anyway")
	}
	if calls != 1 {
		t.Fatalf("compute ran %d times, want 1", calls)
	}
}
