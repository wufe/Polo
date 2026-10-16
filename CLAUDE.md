# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Project Overview

Polo is a **git-based reverse proxy** that enables serving different git commits/branches of a web application through a single HTTP interface. It handles the full lifecycle of application sessions including git checkout, build, startup, health checking, and cleanup.

## JavaScript dependencies: always `pnpm --ignore-scripts`

**This is of the utmost importance.** The npm ecosystem has been hit by many malicious packages that run code from `preinstall`/`postinstall` scripts. Install and add JavaScript dependencies with pnpm and lifecycle scripts disabled, every time:

- `pnpm install --ignore-scripts` (never plain `pnpm install`, `npm install` or `yarn`)
- `pnpm add --ignore-scripts <pkg>` / `pnpm add -D --ignore-scripts <pkg>`
- Don't run `npx`/`pnpm dlx` on packages that aren't already pinned in the lockfile.

If a package really needs its build script (a native module, for example), read the script first and run that one step by hand.

## Development Commands

All commands use yarn (node package manager) to orchestrate Go and Node tasks:

### Build
- `yarn build:prod` - Full production build (client + server)
- `yarn build:client:prod` - Build webpack client assets only
- `yarn build:server:prod` - Build Go server binary
- `yarn build:docker` - Build Docker image

### Development
- `yarn dev` - Start dev server (auto-reloads on Go file changes) + webpack dev server
- `yarn dev:server` - Start Go server with auto-reload (nodemon)
- `yarn start:server` - Run Go server once

### Testing
- `yarn test` - Run all tests in `./cmd/tests/...`
- `yarn test:file <path>` - Run tests in specific file
- `yarn test:watch` - Run all tests with auto-reload (uses `gow`)
- `yarn test:trace` - Run tests with diagnostics enabled (`POLO_DIAGNOSTICS=true`)
- `yarn test:trace:watch` - Watch mode with diagnostics
- `yarn test:prod` - Run all tests without verbose output

All test commands set `POLO_CWD=$INIT_CWD` and `GO_ENV=development`.

### Release Builds
- `yarn build:release` - Build all platform releases (Windows, macOS, Linux)
- Each platform has platform-specific scripts (e.g., `build:release:macos:arm64`)

### Cleanup
- `yarn clean` - Delete dist/, pkg/services/static, and release folders

## Codebase Architecture

### Dependency Injection Container
The application uses `go.uber.org/dig` for dependency injection. The DI container is initialized in `cmd/server/main.go` and all component registration happens in `pkg/dependency-injection.go`. Components are added in this order:
1. Environment & Logs
2. Factories (Mutex, Session, Application builders)
3. Git (Client, Repository Fetcher)
4. Configuration (YAML parsing)
5. Storage (Database, Application/Session storage)
6. Queues & Workers (Session/Application lifecycle management)
7. HTTP layer (Proxy, Router, REST handlers)
8. Services (Query, Request, Aliasing, Static file serving)

Key insight: the container only constructs the workers. `Startup.Start()` (`pkg/startup-service.go`) calls each worker's `Start()`, which launches a single goroutine reading from its queue. Queues are unbuffered request/response channels, so every worker handles one job at a time (long jobs are spawned in their own goroutine, e.g. `buildSession`).

### Session and Application Lifecycle

**Session** represents a temporary running instance of an application at a specific git commit.

**State Machine** (visible in README): Sessions flow through the phases `build` → `healthcheck` → `start` → `running` → `destroy` → `clean`, each handled by a worker consuming its queue. The persisted `SessionStatus` values (`pkg/models/session.go`) are `starting`, `started`, `degraded`, `stopping`, `stopped`, `start_failed` and `stop_failed`; a `KillReason` (`stopped`, `build_failed`, `healthcheck_failed`, `replaced`) decides whether a failed session gets retried.

**Application** represents the configured application with metadata about git remote, build commands, and other settings.

**Architecture Pattern**:
- **Queues** (`pkg/background/queues/`) - Store job items (simple message holders)
- **Workers** (`pkg/background/*-worker.go`) - Process jobs from queues, execute state transitions
- **Mediator** (`pkg/background/mediator.go`) - Central dispatcher for enqueueing jobs to queues
- **Event Bus** - Applications and sessions emit events (`ApplicationEventBus`, `SessionEventBus`)

### Key Packages

- `pkg/models/` - Domain models (Session, Application, Configuration, output)
- `pkg/background/` - Workers, queues, and mediator for background job processing
- `pkg/services/` - Business logic (QueryService, RequestService, static file serving)
- `pkg/http/` - HTTP layer (proxy, REST handlers, routing)
- `pkg/storage/` - Persistence (database interface, application/session storage)
- `pkg/execution/` - Command execution abstraction
- `pkg/versioning/` - Git operations
- `pkg/integrations/` - External integrations support
- `pkg/utils/` - Utilities (environment detection, mutex builders, etc.)

### Testing Structure

Tests are in `cmd/tests/` organized by feature area (e.g., `session-build/`, `session-healthcheck/`). Each test directory has a `*_test.go` file.

**Test Fixture Pattern**:
```go
di := tests.Fixture(&tests.InjectableServices{
  RepositoryFetcher: fetcher,
  GitClient: gitClient,
}, applicationConfig)
```

Tests use:
- `versioning_fixture.NewRepositoryFetcher()` - In-memory git repository for testing
- `versioning_fixture.NewGitClient()` - Mock git client
- `events_assertions.AssertApplicationGetsInitializedAndFetched()` - Event stream assertions
- Mediator for enqueueing jobs: `di.GetMediator().ApplicationFetch.Enqueue(...)`

Environment variable `POLO_CWD` must point to a writable folder for tests to work: the fixture creates `$POLO_CWD/.sessions` there (the yarn scripts set it to the project root).

`internal/tests/di_fixture.go` is a hand-maintained copy of `pkg/dependency-injection.go` with test doubles swapped in: when you add or change a provider in one, mirror it in the other.

### HTTP Handling

- `pkg/http/routing/` - Router setup with REST endpoints
- `pkg/http/rest/` - REST handler implementation (query, integrations)
- `pkg/http/proxy/` - HTTP reverse proxy logic for forwarding requests to running sessions
- `pkg/http/net/` - Network utilities (port retrieval)

### Configuration

Applications are configured via YAML files placed next to the Polo executable. See `examples/` folder for configuration examples. Configuration is parsed into `ApplicationConfiguration` models.

### Static Files

Client assets are built by webpack into `pkg/services/static/` which is embedded and served by `StaticService`. Keep `pkg/services/static/.gitkeep` committed: `//go:embed static/*` needs at least one file to compile on a fresh clone, and `yarn clean` deletes it (restore it with `git checkout -- pkg/services/static/.gitkeep`).

## Important Patterns

1. **Thread Safety**: Use `utils.RWLocker` (either `sync.RWMutex` or deadlock-detecting version based on environment)
2. **Events**: Application and session changes emit events on EventBus for reactive updates
3. **Queues**: All long-running work (builds, health checks, cleanup) goes through queues + workers, not direct execution
4. **Diagnostics**: Set `POLO_DIAGNOSTICS=true` env var to enable detailed logging for debugging
5. **Git Operations**: Abstracted through `GitClient` and `RepositoryFetcher` interfaces for testability

## Code Generation and Build Steps

- Webpack bundles client code into `pkg/services/static/`
- No special code generation needed; dependencies installed via `yarn` and `go mod tidy`

Note: There is a go.mod tidiness issue - `github.com/fatih/color` should be marked as a direct dependency.

## Commit Hooks

Husky runs two hooks: `commit-msg` enforces Conventional Commits via commitlint, and `pre-commit` (`scripts/check-settings.mjs`) refuses to commit while `.vscode/settings.json` has local changes (the `pro:link` / `pro:unlink` scripts rewrite it).
