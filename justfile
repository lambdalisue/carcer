# Run `nix develop` (or use direnv) first so every tool is on PATH.

set shell := ["bash", "-euo", "pipefail", "-c"]

# List the recipes.
default:
    @just --list

# Format every source.
fmt:
    gofmt -w .
    nix fmt flake.nix

# Check formatting without changing files.
fmt-check:
    files=$(gofmt -l .); if [[ -n "$files" ]]; then echo "not formatted: $files" >&2; exit 1; fi

# Lint with every warning as an error.
lint:
    go vet ./...
    staticcheck ./...
    shellcheck internal/tart/guest/*.sh internal/tart/testdata/tart

# Run the tests.
test:
    go test -race ./...

# Build the binary the way it ships: for a Mac, from any OS.
build:
    GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -o /dev/null ./cmd/carcer

# Everything CI runs.
ci: fmt-check lint test build
