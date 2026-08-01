# syntax=docker/dockerfile:1
# One-command build for jiti-go's daemon: `docker build -t jiti-go .` /
# `make docker`. The image ships only the static binary — everything a
# `daemon` process over stdio needs, nothing a Node adapter/tests would
# (those run from the host, against `docker run ... daemon`).

FROM golang:1.22-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
# Threaded through from --build-arg (package.json's docker:build/docker:smoke
# scripts pass one), not derived from `git rev-parse` inside the build
# context — the build stage has no .git-aware git identity guarantee, and a
# silently-wrong fallback here would mean every image stamps "dev" regardless
# of what BUILD_ID was actually asked for.
ARG BUILD_ID=dev
RUN CGO_ENABLED=0 go build -ldflags="-X github.com/Margesh06/jiti-go-port/internal/protocol.BuildID=${BUILD_ID}" -o /out/jiti-go ./cmd/jiti-go

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/jiti-go /usr/local/bin/jiti-go
ENTRYPOINT ["/usr/local/bin/jiti-go"]
