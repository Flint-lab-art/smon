# Repository Guidelines

## Project Structure & Module Organization

`smon` is a Go service and CLI. The executable entry point is `cmd/smon/main.go`; implementation packages live under `internal/`: configuration, monitoring, backup, notifications, persistence, and Docker helpers. `config.yaml.example` is the reference configuration. Build output is written to `bin/` and should not be committed. Tests belong beside the package they exercise, using Go's `_test.go` convention.

## Build, Test, and Development Commands

- `go run ./cmd/smon <command>` runs the CLI directly while developing.
- `make build` creates a stripped Linux amd64 binary at `bin/smon`.
- `make test` runs all package tests with `go test ./...`.
- `make vet` runs `go vet ./...` for static checks.

Use the Go version declared by `go.mod`; keep `go.mod` and `go.sum` in sync when changing dependencies.

## Coding Style & Naming Conventions

Format Go changes with `gofmt` (tabs for indentation) and keep package names short, lowercase, and descriptive. Exported identifiers use `PascalCase`; internal identifiers use `camelCase`. Keep implementation details inside `internal/` and return errors with enough context for callers to diagnose failures. Prefer focused functions and follow existing package boundaries.

## Testing Guidelines

Use Go's standard `testing` package. Name test files `*_test.go` and test functions `TestThing`. Add or update tests for behavior changes, especially configuration parsing, backup execution, and notification flows. Run `make test` before submitting; run `make vet` when changing interfaces or error handling.

## Commit & Pull Request Guidelines

This checkout does not include Git history, so no repository-specific commit convention can be confirmed. Use concise imperative commit subjects, such as `Add backup job validation`. Pull requests should describe the behavior change, list validation commands and results, link relevant issues, and include configuration examples when changing `config.yaml.example` or runtime settings.

## Security & Configuration

Use `config.yaml.example` as the schema reference and avoid committing real credentials, tokens, or host-specific configuration. Keep secrets out of logs and error messages; provide sensitive values through local configuration or environment-specific deployment settings.
