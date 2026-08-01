# syntax=docker/dockerfile:1
# One-command build for jiti-go. Fill at kickoff. No secrets.

FROM golang:1.22-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -ldflags="-X github.com/Suraj-H/jiti-go/internal/protocol.BuildID=$(git rev-parse --short HEAD 2>/dev/null || echo dev)" -o /out/jiti-go ./cmd/jiti-go

FROM debian:bookworm-slim
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates \
  && rm -rf /var/lib/apt/lists/*
COPY --from=build /out/jiti-go /usr/local/bin/jiti-go
WORKDIR /app
COPY adapter/ /app/adapter/
COPY tests/ /app/tests/
ENTRYPOINT ["/usr/local/bin/jiti-go"]
