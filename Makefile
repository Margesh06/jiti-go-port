# Judges need ONE obvious build path (Docker or make build); everything
# else here is a one-line entry point into the real command it wraps.

.PHONY: build daemon test smoke test-original fuzz-decode fuzz-path fuzz-differential bench bench-concurrency docker docker-smoke

build:
	go build -o bin/jiti-go ./cmd/jiti-go

daemon: build
	./bin/jiti-go daemon

test:
	go test ./... -race

smoke:
	npm run test:smoke

test-original: build
	npm run test:original

fuzz-decode:
	npm run fuzz:decode

fuzz-path:
	npm run fuzz:path

fuzz-differential: build
	npm run fuzz:differential

bench:
	npm run bench

bench-concurrency: build
	npm run bench:concurrency

docker:
	npm run docker:build

docker-smoke: docker
	npm run docker:smoke
