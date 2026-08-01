// Command jiti-go is the daemon/CLI entry point: a long-lived NDJSON
// process over stdio, one request per line in, one response per line out.
package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"

	"github.com/Margesh06/jiti-go-port/internal/cache"
	"github.com/Margesh06/jiti-go-port/internal/daemon"
	"github.com/Margesh06/jiti-go-port/internal/importer"
	"github.com/Margesh06/jiti-go-port/internal/protocol"
	"github.com/Margesh06/jiti-go-port/internal/resolve"
	"github.com/Margesh06/jiti-go-port/internal/transform"
)

// maxLineBytes generously bounds one NDJSON line: a source up to
// MaxSourceBytes, plus JSON escaping overhead and the surrounding request
// envelope, so a maximally-sized legitimate request is never mistaken for a
// line that's too long to read.
const maxLineBytes = 6*protocol.MaxSourceBytes + 64*1024

func main() {
	if len(os.Args) < 2 || os.Args[1] != "daemon" {
		fmt.Fprintln(os.Stderr, "usage: jiti-go daemon")
		os.Exit(1)
	}
	runDaemon()
}

func runDaemon() {
	resolveManager := resolve.NewManager()
	transformManager := transform.NewManager()
	cacheDir, fsCache := cacheConfig()
	cacheManager := cache.NewManager(fsCache, cacheDir)
	importerManager := importer.NewManager(resolveManager, transformManager, cacheManager)
	manager := daemon.NewManager(
		resolveManager, transformManager, importerManager,
		protocol.EsbuildAPIVersion, protocol.BuildID,
	)

	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(make([]byte, 0, 64*1024), maxLineBytes)
	writer := bufio.NewWriter(os.Stdout)
	defer writer.Flush()

	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}
		response := manager.HandleLine(line)
		encoded, err := json.Marshal(response)
		if err != nil {
			// Marshaling our own Response type failing means a bug, not a
			// client-caused failure — there is no well-formed response to
			// send back, so surface it on stderr and keep the daemon alive
			// for the next line rather than crash the whole process over
			// one bad response.
			fmt.Fprintf(os.Stderr, "jiti-go: failed to encode response: %v\n", err)
			continue
		}
		writer.Write(encoded)
		writer.WriteByte('\n')
		writer.Flush()
	}
}

// cacheConfig reads JITI_GO_CACHE_DIR to opt into a filesystem-backed
// second cache tier; unset means in-memory-only for this process's
// lifetime (the daemon's default — a fresh process per test run should not
// need to manage a cache directory).
func cacheConfig() (dir string, enabled bool) {
	dir = os.Getenv("JITI_GO_CACHE_DIR")
	return dir, dir != ""
}
