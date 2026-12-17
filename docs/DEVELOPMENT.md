# Development & Build Guide

This guide covers building `dgate` from source, cross-compiling release binaries, and running the test suite. For end-user usage and configuration, see [`README.md`](../README.md).

## Project Layout

```text
dgate/
├── cmd/dgate/main.go               # Thin CLI entrypoint
├── internal/dgate/
│   ├── cli.go                      # Main CLI pipeline, flags, and precedence
│   ├── config.go                   # Global ~/.config/dgate/config.toml & [[scopes]]
│   ├── project.go                  # Whitelisted <repo>/.dgate/project.toml & [[paths]]
│   ├── local.go                    # Layer 1 deterministic diff scanner & @invariant lock
│   ├── rules.go                    # Layer 2 semantic question builder
│   ├── git.go                      # Git diff, base-file, doc discovery, lint reminders
│   ├── client.go                   # Decisions API HTTP client & .git/.dgate_cache.json
│   ├── audit.go                    # Global JSONL audit log & `dgate log`
│   ├── hook_agy.go                 # Antigravity native protojson hook adapter
│   └── dgate_e2e_test.go           # End-to-end test suite (local httptest mock)
├── examples/                       # Example global and project TOML configs
├── hooks/                          # Host-agent hook templates
└── docs/                           # Design, scope, features, and development docs
```

## Prerequisites

- Go `1.19+` (tested with Go `1.22`)
- Only one third-party dependency: `github.com/BurntSushi/toml` (pure Go, zero transitive dependencies)

## Building from Source

```bash
# Install `dgate` into $GOBIN / $GOPATH/bin
go install ./cmd/dgate

# Or build / install via Makefile
make build
make install

# Cross-compile static single binaries for macOS, Linux, and Windows (output to dist/)
make cross

# Remove local build artifacts
make clean
```

## Running Tests & Static Checks

All Go identifiers, comments, and test fixtures must remain ASCII English. Tests isolate `DGATE_CONFIG_FILE` and `DGATE_LOG_FILE` to temporary directories and use a local `httptest` mock server (no external network calls).

```bash
gofmt -l cmd internal
go vet ./...
go test -v ./...
```

### Containerized Build & Test (No Host Go Toolchain Required)

```bash
docker run --rm -u "$(id -u):$(id -g)" \
  -v "$PWD":/work -w /work \
  -e HOME=/tmp -e GOCACHE=/tmp/gocache -e GOMODCACHE=/tmp/gomodcache \
  golang:1.22 bash -c 'go vet ./... && go test -v ./... && CGO_ENABLED=0 make build'
```

## Publishing a Release

Pushing a version tag matching `v*` triggers [`.github/workflows/release.yml`](../.github/workflows/release.yml), which runs `go vet` and `go test`, cross-compiles all 5 static binaries (`darwin/arm64`, `darwin/amd64`, `linux/arm64`, `linux/amd64`, `windows/amd64`) plus `SHA256SUMS.txt`, and publishes a GitHub Release automatically:

```bash
git tag v0.1.0
git push origin v0.1.0
```
