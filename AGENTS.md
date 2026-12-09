# Repository Guidelines

Write comments in English.

## Project Structure

* `README.md` Project description, DoD and requirements
* `cmd/cli/main.go` is the Go entry point for the CLI
* `cmd/server/main.go` is the Go entry point for Server
* `migration/migration.go` embeds SQL files from `migration/`. Put migration SQL alongside it so it matches the `*.sql` embed pattern.
* `internal/` directory for internal modules
* `internal/config/` package loads config with default values. For CLI it loads config from flags and overrides default values. For Server it loads config from `cmd/server/config.json`
* `cmd/server/sample.config.json` is config example for Server
* `internal/handler/` package with handlers for transport layer. Should implement: requests processing logic, incoming data validation, response formatting, calling services with business logic
* `internal/model/` package with models, structures describing main entities. Should not contain business logic.
* `internal/repo/` package for working with database, file system, external APIs. Should be abstraction for data sources. Should not contain business logic.
* `internal/service/` package contains business logic. Should not contain transport specific or data source specific logic.
* `mock/` directory for test mocks
* `compose.yml` defines local PostgreSQL, MinIO, and Kafka services.
* `.github/workflows/unittests.yml` defines pull request checks. Place new Go tests beside the code they exercise.

## Build and Local Development

Use Go 1.26. Go module commands need the module file, and builds or tests that compile `migration` also need a matching SQL file.
Use `Gin` as web framework for Server app. Use `zap` as logger package.
If You are working in Windows use WSL as base terminal.

* `sudo docker compose up` starts the local dependencies(Postgresql). `docker compose down` stops them.
* `go mod download` fetches module dependencies. `go build ./...` compiles all packages.
* `go run ./cmd/server` and `go run ./cmd/cli` execute the respective entry points once the module is in place.

Keep local credentials in ignored `.env` or `config.json` files. Use placeholder values in the checked-in sample configuration.

## Coding Style

Run `gofmt` on changed Go files. Follow `.editorconfig` with tabs for Go indentation, UTF-8 encoding, LF line endings, and a final newline. Use lowercase Go package names and capitalize identifiers only when exporting them. Run `go vet ./...` before opening a pull request.

## Testing

Use Go’s standard `testing` package with `*_test.go` files and `TestXxx` functions. Don't use table-driven tests. Run `go test -race -covermode=atomic -coverprofile=coverage.out ./...` to match CI. `mock/` should be excluded from coverage. Review per-function coverage with `go tool cover -func=coverage.out`. CI uploads the coverage report and defines no minimum threshold. Use `testify` library  for testing

## External API

External API should be called as an abstraction.
LLM and Speech-to-Text APIs are OpenAI-compatible.
