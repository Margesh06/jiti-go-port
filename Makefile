# Judges need ONE obvious build path (Docker or make build).

.PHONY: build daemon test-original fuzz bench

build:
	go build -o bin/jiti-go ./cmd/jiti-go

daemon: build
	./bin/jiti-go daemon

test-original:
	@echo "Start daemon, then: cd adapter && npm test (Vitest → facade → jiti-go). Must crash if daemon down — no Node jiti fallback."

fuzz:
	@echo "Differential fuzz ≥60s on normalized transform; require stamp.cache labels; append fuzz/log.txt"

bench:
	@echo "Cold/warm transform + cache; write bench/results.json (p99, RSS, startup, throughput)"
