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

## Backward compatibility with v1

**This is of the utmost importance.** v2 keeps working for whoever runs v1: what v1 accepted, v2 accepts, and what v1 answered, v2 still answers. v2 **extends** Polo's interfaces, it does not replace them:

- **The YAML configuration**: new options are optional, with a default that behaves as v1 did. An option v1 had stays accepted, even when v2 no longer needs it (documented as unused in `docs/configuration.md`, at most a warning at load), never an error.
- **The HTTP interface**: the REST API, the routes (`/_polo_/…`, smart URLs `/s/`, permalinks `/p/`, forward links `/f/`) and the proxy's behaviour. New endpoints go next to the old ones; a JSON response may gain fields, never lose or rename one, nor change a field's type or meaning (the golden shapes of the black-box tests guard this).
- **The CLI and the environment variables** Polo reads.
- **What Polo keeps**: `polo.db`, the sessions folder. A v2 Polo opens what a v1 Polo left, and migrates it by itself.

When something really has to be replaced, it is replaced **with a migration**: the old form keeps working (read, translated to the new one, with a warning that names its replacement), the change and the way to move are written in `docs/configuration.md` (or the README for the API), and the stored data is migrated at start-up, never left for the person to fix. Ask Simone before a change that can't keep the old form working.

The guard is the black-box suite (`cmd/tests/blackbox`), run against v1 too: `POLO_BINARY=<a v1 build> POLO_BASELINE=1 POLO_CWD=$PWD GO_ENV=development go test ./cmd/tests/blackbox/` (build v1 from `main` in a temporary git worktree, never with `git stash`). A test of a behaviour that is new in v2 says so with `fixedSince(t, "…")`, so that the baseline run skips it; a test that fails on v1 for any other reason is a broken compatibility, to fix before committing.

## Development Commands

Scripts live in `package.json` and run with pnpm (Go commands work directly too):

### Build
- `pnpm build:prod` - Full production build (client + server) into `dist/polo`
- `pnpm build:client:prod` - Build the client with Vite into `pkg/services/static/` (embedded in the binary)
- `pnpm build:server:prod` - Build the Go server binary
- `pnpm build:docker` - Build the Docker image
- `pnpm typecheck` - Type-check the client (TypeScript 7)

### Development
- `pnpm dev` - Run Polo with `GO_ENV=development`: it starts Vite itself (`pnpm exec vite`, from the folder holding `vite.config.ts`), reads its port from the output and proxies `/_polo_/public/*` to it, HMR websocket included; `manager.html` gets the configuration injected on the way. Set `WDS_URL` to use a Vite you run yourself (`pnpm dev:client`) instead. Vite listens on 127.0.0.1 only.
- In production (no `GO_ENV`) the client is served from the files embedded in the binary.

### Testing
- `pnpm test` - Run all tests in `./cmd/tests/...` (or `POLO_CWD=$PWD GO_ENV=development go test ./cmd/tests/...`)
- `pnpm test:file <path>` - Run tests in a specific package
- `pnpm test:trace` - Run tests with diagnostics enabled (`POLO_DIAGNOSTICS=true`)
- Unit tests: `go test ./pkg/...`

All test scripts set `POLO_CWD` to the project root and `GO_ENV=development`.

### Release Builds
- `pnpm build:release` - Build all platform releases (Windows, macOS, Linux)

### Cleanup
- `pnpm clean` - Delete dist/, release/ and the built client (keeps `pkg/services/static/.gitkeep`)

## Codebase Architecture

### Composition root
`pkg.NewApp(pkg.AppOptions{})` (`pkg/app.go`) builds every component with plain constructors: environment and logs, git client and repository fetcher, configuration (YAML), storage, queues and workers, services, HTTP handlers, and the `Startup`. The server calls it with empty options; the test fixture (`internal/tests/fixture.go`) passes a test environment, an in-memory database, its applications and test doubles (git client, fetcher, command runner, port retriever). There is no separate test wiring to keep in sync.

Key insight: building the app runs nothing. `Startup.Start()` (`pkg/startup-service.go`) calls each worker's `Start()`, which launches a single goroutine reading from its queue. Queues are unbuffered request/response channels, so every worker handles one job at a time (long jobs are spawned in their own goroutine, e.g. `buildSession`). `Startup.Shutdown()` stops the servers, kills running commands (they live in their own process groups) and closes the database.

### Session and Application Lifecycle

**Session** represents a temporary running instance of an application at a specific git commit.

**State Machine** (visible in README): Sessions flow through the phases `build` → `healthcheck` → `start` → `running` → `destroy` → `clean`, each handled by a worker consuming its queue. The persisted `SessionStatus` values (`pkg/models/session.go`) are `starting`, `started`, `degraded`, `stopping`, `stopped`, `start_failed` and `stop_failed`; a `KillReason` (`stopped`, `build_failed`, `healthcheck_failed`, `replaced`) decides whether a failed session gets retried. A new commit of a watched branch replaces its session ("hot swap"): with `recycle.replace: overlap` (default) the old one stops once the new one is ready, with `stop_first` it stops right before the new one's server starts (`BeforeServing` hook of the runtimes). With `stop_first` and `confirm` a session asked for (manager, API, links) replaces the alive sessions of its checkout too (`acceptSessionBuild`, `GetReplaceableApplicationSessions`); with `overlap` it runs next to them, as in v1. `confirm` is `stop_first` holding there: the new session is *held* (`Session.Held`, status `starting`, nothing running; the old one has a `pendingReplacement`) until a builder confirms (`POST /_polo_/api/session/:uuid/confirm`, `ConfirmSession` queue), then its start resumes at the serving step (`StartHooks.FromServing`). Held sessions are persisted with the UUIDs they replace, so a restart holds them again (no health check, no rebuild); routing never picks them while the old one serves; a newer commit's held session stops the older one; one left with nothing alive to replace starts by itself (`watchHeldSessions`), while stopping the old session from the manager stops it too (the usual hot-swap rule).

**Background processes** (`fire_and_forget`, `session-command-execution.go`): each runs in its own process group under a shell that writes its exit code next to its output file (`<sessions>/<app>/.polo-background/<uuid>-<n>.log`, `.status`), so Polo knows how it ended after a restart too. A follower per process (`execution.FollowRotating`) reads the file into the session logs and rotates it by copy and truncate past `logs.rotate_size` (`.log.1`, see TD-014); a watcher sees the group end. One that ends by itself with a failure, or is stopped by the health check, leaves its last `logs.exit_lines` in `polo.db` (`background_exits`, `storage.BackgroundExits`, kept `logs.exit_retention` days; `GET /_polo_/api/application/:name/exits`, `/_polo_/api/exits/:id`) and 20 of them in Polo's log; the follower's `execution.CrashWatch` keeps the beginning of a Go crash too, which the stacks of the goroutines push out of the last lines, and `StopBackground` lists what ran in the group when the health check gave up (`execution.GroupProcesses`, ps: `Running when stopped: …`, the record's `processes`). `StopBackground` marks what Polo kills (`stopping`) and waits for the followers before deleting the files; `Startup.tidyBackgroundOutputs` expires the records and deletes the files of sessions gone, every hour.

**Application** represents the configured application with metadata about git remote, build commands, and other settings. A failed fetch of its remote tries again after 2, 5 and 15 seconds before it is reported (`fetchRetries`, `application-fetch-worker.go`): a remote that is away for a moment, as ibis behind this very Polo while it restarts, is not an error.

**Architecture Pattern**:
- **Queues** (`pkg/background/queues/`) - Store job items (simple message holders)
- **Workers** (`pkg/background/*-worker.go`) - Process jobs from queues, execute state transitions
- **Mediator** (`pkg/background/mediator.go`) - Central dispatcher for enqueueing jobs to queues
- **Event Bus** - Applications and sessions emit events (`ApplicationEventBus`, `SessionEventBus`)

### The repository manifest (polo.yaml)

`models/repository-configuration.go`: the **repository manifest** (the name the docs, the UI and the user use; the code says `Repository`/`RepositoryConfiguration`) is the `polo.yaml` (else `polo.yml`) of the application's folder; a session reads it (`RepositoryFolder`: the first of its `paths` as written, `ApplicationConfiguration.RepositoryPath`, set at load before `NormalizePaths` sorts them; else the root) once checked out (`takeRepositoryConfiguration`, build worker, before the start timeout is set: the file may change it), unless `repository_configuration: false` (shared: a branch rule too). It keeps the file as written (`Session.Repository`, persisted) and `getMatchingConfiguration` applies it over the branch rule's (`ApplyRepository`: `commands` whole, the rest as `OverrideWith`, `warmup` whole). Only `RepositoryKeys` (how it builds, runs and is reached, and `watch_ignore`) are taken; the others are warned about and left out, TCP/UDP forwards too (they open ports on Polo's host). A file Polo cannot take fails the session (never the application's commands instead); one with `global:`/`applications:` is a configuration of Polo itself, left out (v1 repositories change nothing). The editor's Detect (`rest/detect.go`, `detect-panel.tsx`) shows it with the presets of `pkg/detect`.

### Sub-applications

An application with `sub_applications` is a template (`models/sub-applications.go`, `ApplicationTemplate`): the loader (`ReadConfigurationContent`) keeps it apart (`RootConfiguration.Templates`, checked by building a sub-application of sample values), never an application. `services.SubApplications` lists the folders of each template's branch through the inspector (at start, every `fetch.interval`; the last listing cached in `<sessions_folder>/.inspect/templates`, so a restart loads them before `LoadSessions`) and makes their configurations (`Expand`: placeholders `${group}`/`${folder}` in every value, the folder as `paths`, the folder's own options of `sub_applications.applications` merged over; `Template`/`Folder` set). The watcher (`reloadSubApplications`) loads, changes or leaves them out (a taken name: an error, nothing renamed), and `removeApplication` takes away one whose folder is gone (`Application.Remove`: its fetch loops end; its sessions stop). A file's application named like a running sub-application takes it over. The administration: the configuration API lists a template with what it made (`templateSummary`, `rest/sub-applications.go`) and tries a draft on a branch (`POST /_polo_/api/configuration/sub-applications/test`, `SubApplications.Test`); the editor's Sub-applications tab (`sub-applications-tab.tsx`: the form, the tester, what it makes now); the Access API lists templates (`isTemplate`) and sub-applications (`template`, `folder`: a role is `set` when the folder's own options say it, `source: template` when the template does) and writes a sub-application's roles under `sub_applications.applications.<folder>`; the Access page inherits global → template → sub-application (`Access.parent`).

### Paths, credentials and remotes

- **`paths`** (an application's folders, `models/application-paths.go` validates them): sessions get git's sparse checkout of them in cone mode (`versioning/sparse.go`: the paths, the files at the root and directly in each folder above them), in clones that are partial (`--filter=blob:none`, commits and trees only) unless the remote is a folder of this machine (`IsLocalRemote`: git ignores the filter there). Polo writes `core.sparseCheckout`, `core.sparseCheckoutCone` and `.git/info/sparse-checkout` itself, never `git sparse-checkout`: that command turns `extensions.worktreeConfig` on and go-git then refuses to open `_base`. Sparse clones are made with `--no-checkout` (the reset to the session's commit checks out), `HardReset` skips its `stash -u` when there is no index, and submodules are checked out under the paths only (`UpdateSubmodules`; git would clone the others too). The file is also the record of what a clone has: a changed `paths` is applied in place (`GitClient.Sparse`, before the fetch for `_base`, after the reset for a session folder, which is cloned again if that fails); removing it downloads what the partial clone left out, once (`git fetch --refetch`, before the patterns go, so that a failure is tried again), checks every file out again (the index is made again: its skip-worktree bits survive `read-tree`) and drops the filter last (git's own fetches of missing contents set it again). The watch builds a branch again only when `ChangedFiles` (go-git's tree diff, no rename detection: that reads contents) between the commit of its last session and the new head holds a file `InSparseCheckout` that `watch_ignore` does not list (`versioning.ChangesToBuild`; the answer is kept per checkout, `changesToBuild`); when the two cannot be compared it builds. Each session keeps the paths it was checked out with (`Session.Paths`, persisted, set by the build worker; the filesystem worker checks out those, not the configuration's), and a watched branch whose last session has other paths than the configuration's is built again at the same commit, once: a folder added to the paths (one a build failed without) is not waited for. Such sessions live in folders of their own (`<commit>-<hash of the patterns>`, `commitFolderName`): the replaced session deletes its folder when it stops. A session's folder is moved aside (`.polo-removed-…`, `removeFolder`) before its files go, and left alone while another session of the same commit and paths is alive (stopped, then started again: it checks out the same folder) or stopping, not cleaned yet (its clean commands run there, its retry starts there again: `folderUser`); a folder without its `.git` is cloned again (`versioning.IsClone`). A session asked for is "already built" only with the same paths (`GetAliveApplicationSessionByCommitIDAndPaths`). The graph marks each commit (`touchesPaths`, only with paths; `watchIgnored`, only with `watch_ignore`) and the board dims those the watch skips and says when a session still serves the head.
- **`watch_ignore`** (an application's, or the repository manifest's, which replaces it; not a branch rule's): the watch reads the one of the last session of the checkout (`Session.WatchIgnore`: the manifest of the commit it was built from), and the manifest itself is never ignored (`RepositoryManifests`, the `Keep` of `versioning.WatchIgnore`), so that manifest is the head's too; the graph reads the same per ref (`GraphService.watchIgnore`). Gitignore patterns from the root of the repository (`models.NormalizeWatchIgnore` drops comments and invalid globs with a warning; `versioning.IgnoredFiles` matches with go-git's `plumbing/format/gitignore`, each changed file by its path, the last pattern wins, so `!` takes back a file of an ignored folder too). With it, a change of nothing (an empty commit) builds nothing either; without paths and `watch_ignore` everything builds, as in v1.
- **`credentials`** (`username`, default `git`; `password`, `${ENV}` read when used): only Polo's git commands sign in with them, through a credential helper configured in their environment (`versioning.credentialEnv`: `GIT_CONFIG_COUNT`, after what Polo's environment already sets), scoped to the remote's scheme and host, after an empty helper that keeps the user's own (osxkeychain) from being asked or told to store the key there. Never in argv, `.git/config`, logs or the API. Needs git 2.31 or later. The commands of the sessions run without any variable a secret of the configuration reads (`session-command-execution.go`, `SecretVariables`: `global.auth` tokens and cookie secret, OIDC and webhook secrets, every application's `credentials.password`), so a partial clone's lazy fetches from the build (`git show` of a file outside the paths) are not signed in (TD-007). A failed clone or fetch gets a hint (`withGitHint`): ibis answers 503, not 401, for an unknown key or a locked vault.
- **Masking:** `utils.RedactSecrets` masks a URL's password or token (`https://git:***@…`) wherever Polo shows, returns or logs a remote (the API's `configuration.remote`, the session log, MCP, git's error text in `execCommands`); a remote without one comes out unchanged. A secret left in a remote is warned about at load.

### Key Packages

- `pkg/models/` - Domain models (Session, Application, Configuration, output)
- `pkg/background/` - Workers, queues, and mediator for background job processing
- `pkg/services/` - Business logic (QueryService, RequestService, static file serving)
- `pkg/http/` - HTTP layer (proxy, REST handlers, routing)
- `pkg/storage/` - Persistence (database interface, application/session storage). The schema of `polo.db` is the numbered `migrations` of `database.go` (its version in `PRAGMA user_version`, each run once at start-up): add new ones at the end, never change one a release has run
- `pkg/execution/` - Command execution abstraction
- `pkg/versioning/` - Git operations (Polo's git commands look for the repository in their folder only, never above it: `ceilingEnv`, `GIT_CEILING_DIRECTORIES`); go-git reads a clone through `openRepository` (`open.go`: `git.PlainOpen` with the pack indexes read through a buffer, go-git decodes them 4 bytes a read), and never lists objects by type (`repo.TagObjects()` and the like read every object of the clone: the fetch takes the tags from their refs); `inspect.go` is the `Inspector` of the administration's Detect (and of the sub-applications): a bare clone per remote in `<sessions_folder>/.inspect` (blob:none unless local), its branches, folders, entries and files (a branch name is checked against the remote's before it reaches git)
- `pkg/detect/` - The presets Detect suggests from a folder's files (`Presets(tree, folder, name)`: node with its package manager found up to the workspace's lockfile, Dockerfile, Procfile, Go, Python, Rust, Ruby, static); each as the configuration writes it (commands from the root, `working_dir` the folder) and as a polo.yaml of the folder
- `pkg/integrations/` - External integrations support
- `pkg/mcp/` - The MCP server for coding agents (`global.mcp.enabled`, `/_polo_/mcp`): the official Go SDK's Streamable HTTP handler, stateless, JSON answers, tools only (`list_notes`, `get_note`, `reply_to_note`, `resolve_note`). Each request gets a server of its own, whose tools act as its sender (the SDK passes the tools the headers, not the request's context). Without `global.auth` it answers localhost only (the SDK's DNS rebinding protection); with it, a proxy in front of Polo too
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

Environment variable `POLO_CWD` must point to a writable folder for tests to work: the fixture creates `$POLO_CWD/.sessions` there (the pnpm scripts set it to the project root).

Black-box tests (`cmd/tests/blackbox`, harness in `internal/polotest`) run the compiled binary with real git repositories and a test application, through HTTP only, and compare JSON responses with golden shapes (`testdata/*.shape`, rewritten with `-update-shapes`). They define the interface v2 keeps: run them against another build with `POLO_BINARY=/path/to/polo POLO_BASELINE=1`.

### HTTP Handling

- `pkg/auth/` - Sign-in (the users of `polo.db`, `users.go`, with argon2id passwords, `password.go`; `global.auth`: tokens, OIDC), the roles anonymous/viewer/builder/admin and what each may per application (`capabilities.go`: `roles` of a branch rule, of the application, of `global.auth`, else the defaults: for anonymous `use` and `watch` when the setup kept the applications open, `visitorsKey` of `polo.db`, else nothing; admins everything; nobody signed in: everybody everything). Every check is `auth.Can(r, application, checkout, capability)` (the middleware puts the policy in the request's context): never compare roles in a handler. `visitors.go` is which of Polo's own routes anonymous requests reach, by capability; the handlers check the application. Whether Polo asks for a sign-in changes while it runs (`Authenticator.Enabled`: tokens, OIDC or a user; the first admin turns it on), so the router and MCP ask each time. While no admin exists, `setup.go` prints a setup code at start (and writes `setup-code` in Polo's folder) that creates one at `/_polo_/auth/setup`; an open Polo stays open until then. The cookie is a ticket naming a credential (`u:<id>`, `t:<hash of the token>`, `o:<e-mail>`, see `credential`), signed with HMAC(master key, credential + its stamp): the master key is `cookie_secret` or the `cookie` key of `polo.db` mixed with `cookie_epoch` (`SignOutEverybody`), a user's stamp changes with their password; the role is read from the store at each request, never from the cookie. The cookie also names its sign-in (`signins.go`, the `sign_ins` table: the browser, its stamp, last seen), which the admin page lists and signs out one by one; a password an admin gives may be temporary (`temporary_password`): the sign-in then asks for `new_password` (`replaceTemporary`, `routes.go`). `global.auth.users` (`configured.go`, credential `y:<name>`) sign in like the users of `polo.db`, which win on a name; `Promote` copies one into `polo.db` and removes it from the file (`storage.RemoveConfiguredUser`, yaml.v3: comments kept). Failed sign-ins (password, token, setup code) are counted per address and per address and name (`limits.go`, the address from `routing.ClientAddress`: X-Forwarded-For of the trusted proxies only). API keys (`keys.go`, the `api_keys` table: the hash, and the key sealed with a key from the cookies' base, shown again to its user only: `RevealAPIKey`) are made by a user of `polo.db` for machines; the account page (`admin/keys.tsx`) also says how to reach the MCP server with one: Bearer `polo_…` on Polo's paths, credential `k:<id>`, the user's role restricted to the key's capabilities (`Identity.Scopes`, `allows`) and maybe applications; `keyMay` lets a key reach the MCP server, the notes and the session actions (handlers check), the rest with `manager` only. The manager's sidebar (`home/sidebar.tsx`) leads to the sessions and, for admins, to the administration (`/_polo_/admin/…`, `admin/frame.tsx`: sidebar, crumbs, content): Applications (`admin/applications/`, design: Polo Admin Applications: the files and their applications, edited in tabs as a draft that Save sends as a JSON Patch to the configuration API, `draft.ts`; the tabs General, Run, Branches, Requests, Health & lifecycle, Checkout, YAML hold every option of an application but its `roles` (Access), their sections and the forms they share in `sections.tsx`, the field kinds in `fields.tsx`, a secret sent only when a new one is typed: the API shows it masked and refuses it back; a branch rule's own options, roles included, open under it (`rule-options.tsx`: the overridable ones only, the application's values as what it inherits)), Server (`admin/server-page.tsx`, the design's Server view: the global section with the same fields and draft, `PATCH /_polo_/api/configuration/global`, taken at the next start), Users, and Access (`access-page.tsx`, design: Polo Admin Access: the roles × capabilities of every application and of each, an application's role inheriting until it is set there, a draft saved per level, `pkg/http/rest/access.go`, written in the files with `storage.EditConfiguration`, yaml.v3 nodes; global roles are taken at once, `SetGlobalRoles`, the applications' when the watcher reads the file). Admins manage the users at `/_polo_/admin/users` (`client/manager/src/components/admin/`, the API in `pkg/http/rest/users.go`, the rules in `pkg/auth/admin.go`: never the last admin, a change signs the user out, `StaySignedIn` re-signs the admin who acts); each user of `polo.db` changes their password at `/_polo_/account`. `pkg/commands` are the subcommands of the binary (`polo users list|add|reset-password`, `polo hash-password`): they write `polo.db` while Polo runs (the users are read again every 10 seconds, `usersTTL`); any other arguments start the server, as before. The router decides that once it knows the application (`pkg/http/routing/access.go`: the middleware lets anonymous requests for the applications through), and the visitors' build pages ask the same through the session lookup of `pkg/app.go`; the sign-in page is the manager app (`/_polo_/auth/login`, `client/manager/src/components/sign-in/`, design: Polo Sign In), which reads `/_polo_/auth/methods` and posts the token to `/_polo_/auth/token` (JSON with `Accept: application/json`, redirects for a plain form); a failed sign-in comes back as `?error=<code>`, never as text. `permissions.go` keeps `CanAdminister` (managing Polo itself); the logs of the running application (`fire_and_forget` lines, `Log.Application`) need `logs`, else the build log only
- `pkg/http/routing/` - Router setup with REST endpoints; a request that is not a browser's (no `text/html` in `Accept`: git, a page's own fetch) on a session still starting gets a 503 with `Retry-After`, not the build page (Polo's links, smart URLs and permalinks, still lead there); `forwarded.go` sets `X-Forwarded-*` (`global.trusted_proxies`), the forward rules keep the client's `Host` with `preserve_host`; a request no session claims goes to the main branch of the application whose `default_hosts` lists its Host, else of the `is_default` one
- `pkg/http/rest/` - REST handler implementation (query, integrations); `notes.go` is the review notes of the helper (`/_polo_/api/session/:uuid/notes`, `/_polo_/api/notes/:id`): anybody signed in reads them, builders write them
- `pkg/http/proxy/` - HTTP reverse proxy logic for forwarding requests to running sessions
- `pkg/http/net/` - Network utilities (port retrieval)

### Configuration

Applications are configured via YAML files placed next to the Polo executable. See `examples/` folder for configuration examples. Configuration is parsed into `ApplicationConfiguration` models. Polo reads the files it found at start again every 2 seconds (`watchConfiguration`, `pkg/startup-service.go`): changed applications take their configuration, added ones are loaded; removed or renamed ones run until a restart (TD-010), and `global` is read at start only, but `max_concurrent_sessions` (`models.SessionsLimit`, which the build worker reads; Polo warns when the applications' own limits add up to more, `models.SessionsOverLimit`) and `auth.roles`. The administration changes the files through `pkg/http/rest/configuration.go` (admins, `/_polo_/api/configuration…`): JSON Patches (`storage.ApplyPatch`, `configuration-patch.go`) on the yaml.v3 nodes of an application or of `global`, checked as Polo would read them (`ReadConfigurationContent`; `auth.CheckConfiguration` for `global.auth`) before `storage.ChangeConfiguration` writes the file (one change at a time; `If-Match` against the file's `ConfigurationVersion`); secrets are shown masked (`storage.ApplicationSecrets`, `GlobalSecrets`) and refused when sent back masked.

`docs/configuration.md` is the reference of every option (type, default, what it does): keep it in step with the configuration structs (`pkg/models/configuration.go`, `application-configuration.go`, `shared-configuration.go`, `application-paths.go`, `kubernetes-configuration.go`) and their defaults whenever you add, change or remove an option.

### Static Files (client)

The client is one Vite project (`vite.config.ts`, root `client/`, base `/_polo_/public/`) with two pages:
`client/manager.html` (the manager, React 19 + TanStack Query + Zustand) and `client/session-helper.html`
(a fragment Polo injects into the HTML pages of the sessions). Server state comes from the REST API through
TanStack Query (`client/common/state/queries.ts`), refreshed by the event stream `GET /_polo_/api/events`
(`client/common/state/events.ts`); only UI state (notifications, toasts) is in Zustand.

The manager home (`client/manager/src/components/home/`, design system v2, dark only) is a board of the branches
over the last seven days: it reads `GET /_polo_/api/application/:name/graph` (recent commits of each ref, fork and
merge points, built by `pkg/versioning/graph.go`), looks commits up with `.../commit/:id` and fetches on demand with
`POST .../fetch`. It opens on the application whose `defaultHosts` lists the page's host (as the proxy does), else
the one chosen last in that browser, else the `is_default` one. A failed session shows on the board until it is
acknowledged (`POST /_polo_/api/failed/:uuid/ack`: opening its error does it, or Dismiss in its menu); a ref with several
gets one line above them (`FailuresRow`, `fixedFailures` of `model.ts`) that dismisses those a later build fixed (a session
of the ref runs at a commit made after theirs), else all of them, and the failures list of the top bar dismisses every one.
Dismissed failures stay in that list. Its sidebar is not ready: it shows only with `/_polo_/?sidebar`.

The build page (`client/manager/src/components/build/`) follows a session at `/_polo_/session/<uuid>/<path>`
until it opens `<path>` (after a 5 s countdown when the build was watched); `/_polo_/session/<uuid>/logs/<path>`
is the same page that never redirects (the helper's "View logs" opens it), and
`/_polo_/session/failing/<uuid>` shows a failed session the same way. It groups the log by command and reads the
phase from the log, the session's metrics (nanoseconds) and `GET .../session/:uuid/healthcheck`. The output keeps
its colours: Polo stores the lines as printed, and `build/ansi.tsx` draws their SGR sequences (the 16 colours in the
manager's tones, 256, truecolor) and drops the others; search reads the text without them. Most tools colour only
on a terminal: `global.force_colors` sets `FORCE_COLOR`/`CLICOLOR_FORCE` for the commands (unless `NO_COLOR`), and
the values Polo reads from the output (`polo[KEY=value]`, `output_variable`) are taken without the colours. The log is
virtualized (`@tanstack/react-virtual`, rows measured once drawn): only the rows in view are in the page, so keep
it that way. Polo keeps the last 10,000 lines of a session (`maxSessionLogs`); a page open during the build keeps
all it receives.

The helper's Review (`client/helper/src/components/review/`, design: Polo Review Notes; Alt+Shift+R starts and stops it,
Alt+Shift+P hides the helper, both taken in the capture phase but not while typing in the helper) leaves notes on the
elements of a session's page: while reviewing, the page's clicks are taken (window capture listeners), the
element under the pointer is outlined, and a click opens a note; the open notes whose element is on the page show as red
dents on its right edge, beside the scrollbar (the page's, or the one of the box that scrolls the element: `note-rail.tsx`),
where their elements are in the page, and a click scrolls there. A page that gets the helper carries Polo's ETag (the
application's validator with the helper's version, `pkg/http/routing/validators.go`) and `Cache-Control: no-cache`: the
browser checks it every time and gets the application's 304 while its copy has the helper of now, the page whole otherwise. `describe.ts` is what a note keeps of its
element (selector, DOM path, text, HTML, framework components and source file) and how it is found again on
the next commits. The notes belong to the application and the checkout of the session, with the commit they
were written on (`pkg/models/note.go`, the `notes` table of `polo.db`, `pkg/services/notes-service.go`, which
counts how many commits behind they are); coding agents read and resolve them through `pkg/mcp`. Images pasted
in a note or a reply (`review/images.ts` compresses them: WebP, else JPEG, 2560 px, ~1 MB) are listed in its JSON
and kept apart, in the `note_images` table (`models.ReadNoteImage` reads their type and size from the bytes:
WebP, JPEG, PNG only), deleted and expired with their note, served at `/_polo_/api/notes/:id/images/:image` to
who may read the note (visitors too: `visitorNoteImage`), and sent by `get_note` as MCP image content. They expire:
an open note a year after its last change, a resolved one 180 days after its resolution (checked every six
hours, `NotesService.ExpireNotes`, started by `Startup`).

The helper's activity (`helper.activity`: `off`, the default, `ring` or `expand`; design: Polo badge: session activity) says what the session replacing the page's does: the status of its session carries it (`activity`, `models.MapSessionActivity`: building, starting, switching, waiting, live, failed, from the replacement's progress, `session-progress.go`, which its event bus and `runCommands` note), the helper polls it (`use-activity.ts`) and turns the bloom ring around its dot (`.bloom` in `helper.css`, CSS only; live and failed get a whole ring of their colour in bloom, `.bloom.--settled`, nothing turning), unfolding the line by itself with `expand`. Pages that get the helper are asked in gzip or no encoding (`pageEncoding`): Polo decodes gzip only, and a page in Brotli passed through without the helper.

`vite build` writes into `pkg/services/static/`, which is embedded and served by `StaticService`. Keep `pkg/services/static/.gitkeep` committed: `//go:embed static/*` needs at least one file to compile on a fresh clone (the build writes it back after emptying the folder).

## Tech Debt

Known compromises and deferred work live in `docs/tech-debt/`: `README.md` is the register (one row per item), `TD-NNN-*.md` explains the items that need it. Read the register before changing the code an item names (each such place says `see TD-NNN`), and add an item whenever you take a shortcut on purpose. Never delete rows: mark them fixed.

## Important Patterns

1. **Thread Safety**: Use `utils.RWLocker` (either `sync.RWMutex` or deadlock-detecting version based on environment)
2. **Events**: Application and session changes emit events on EventBus for reactive updates
3. **Queues**: All long-running work (builds, health checks, cleanup) goes through queues + workers, not direct execution
4. **Logging and diagnostics**: Polo's own log (`pkg/logging`) is a line per record, for people: `13:47:13 INFO  [ibis 3f6cd9c1] Session available` (the first line of each day has the date; ANSI colours removed, line breaks written `\n`); `POLO_LOG_FORMAT=json` writes JSON lines. Info goes to stdout, warnings and errors to stderr. Levels: info by default, debug with `global.debug: true` or `GO_ENV=development`, trace with `POLO_DIAGNOSTICS=true` (or `GO_DEBUG=race`). The `session.Log*` methods write `[<app> <short uuid>] message` at their level; the output of the commands (`LogStdout`/`LogStderr`) is at debug only, since it is in the session logs already (kept exactly as printed, for the UI and the REST API). Reverse proxies get `proxy.HandleErrors` (errors through the logger, a request the client cancelled at debug, same answers as httputil's default), and the standard `log` package goes through Polo's logger (`logging.RedirectStandardLog`, in `NewApp`): don't use `log.Printf` in Polo's code.
5. **Git Operations**: Abstracted through `GitClient` and `RepositoryFetcher` interfaces for testability

## Code Generation and Build Steps

- Vite bundles the client into `pkg/services/static/`
- No code generation; dependencies come from `pnpm install --ignore-scripts` and `go mod tidy`

## Commit Hooks

`.husky/commit-msg` runs commitlint (Conventional Commits, lowercase subjects). Enable it once per clone with `git config core.hooksPath .husky` (nothing installs it: install scripts are off).
