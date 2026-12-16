# Configuration reference

Polo reads its configuration from YAML files (`polo.yml`, or any name ending in `.yml` or `.yaml`). A
file has two top-level keys: `global:`, the settings of Polo itself, and `applications:`, the list of the
applications Polo serves, each with its git remote, the commands that build and run it, and the rules of
its branches.

This document follows the configuration structs (`pkg/models/configuration.go`,
`application-configuration.go`, `shared-configuration.go`, `application-paths.go`,
`kubernetes-configuration.go`) and the code that loads them (`pkg/storage/configuration-loader.go`).
Durations are in seconds unless the option says otherwise.

## Where the files go

Polo reads every file ending in `.yml` or `.yaml` of two folders, in this order:

1. The configuration folder built into the binary: `/etc/polo` for the Linux releases and the Docker
   image, `/usr/local/etc/polo` for the macOS releases, none for the Windows release or a plain `go build`.
2. The folder of the executable. `POLO_CWD`, when set, takes its place; with `GO_ENV=development` it is
   the working directory.

Polo logs both (`Looking for configuration in folder: …`) and each file it finds. The files of a folder
are read in alphabetical order, each once: when the two folders are one, or a link leads to a file read
already, it is not read again. A YAML file with neither `global:` nor `applications:` at its top level is
not a configuration of Polo (`pnpm-lock.yaml`, a compose file): Polo skips it, with a line in the log.

- **Applications add up**: each file may list some, and Polo serves all of them. Polo tells them apart by
  `name`.
- **`global:` does not merge**: the last file read that has a `global:` section replaces the earlier ones
  whole. Keep it in one file: when more than one has it, Polo warns, naming the files and the one that
  applies.
- **A YAML syntax error skips the file whole**, its `global:` too. The error is in the log.
- **An application that fails validation is left out alone** (no `name`, no `remote`, no start
  command, an invalid `test` regex, an unknown `recycle.replace` or role, a `forwards` pattern
  that does not compile…): the rest of its file, `global:` and the other applications, loads. The
  error names the file, the application (or its position, `#2`, when it has no name) and the reason.
- **Unknown keys and values of the wrong type** do not stop the file: each is logged as a warning and
  ignored. A misspelled key does nothing, so read the warnings after a change.

### Reloading

Every two seconds Polo reads again the configuration files it read at start. When an application's
section changed (matched by `name`), the new configuration replaces the old one, and its sessions take
it, with the overrides of their branch worked out again. What the sessions read when they use it applies
from then on: the proxying (`target`, `host`, `headers`, `forwards`, `helper`) at the next request, the
commands at the next start or stop, the health check at the next session, `fetch.interval` after the
current wait. An application added to one of these files is loaded, fetched and watched as at start.

An edit that makes the file unreadable (a YAML syntax error) is ignored, and so is one that makes an
application invalid: the application keeps its previous configuration until it is fixed (the error is
logged once), while the other applications of the file take their changes. An application added with
the name of one Polo has already (names are compared without case) is left out. These need a restart
of Polo:

- anything in `global:` (including `auth`, `mcp`, `webhooks`, `subdomains`), but its `auth.roles` when
  the manager writes them, and `max_concurrent_sessions`, taken at once (a session past the new limit
  fails as before; the sessions alive past a lower one keep running);
- a new configuration file;
- removing an application, or renaming one: the old one keeps running until the restart (the new name
  is a new application, loaded at once).

### Changing it from the manager

Admins change the configuration from the manager's administration, which writes the files: Polo edits
them as YAML nodes, so what a change does not touch stays as written, comments included (in Polo's
layout: two spaces). Its Applications page edits the applications (every option, the [branch rules](#branches)' own under
their Options, but an application's `roles`, which its Access page sets), its Server page the options of
[`global:`](#global) (the rest of the section, such as `auth` and `webhooks`, it shows as written, secrets
hidden). An application's Sub-applications tab makes it a [template](#sub-applications), with a tester that
reads a branch as the page says it (the folders the pattern matches, the names and hosts they would get,
those left out) before anything is saved; the list shows each template's sub-applications under it, and
the Access page gives each its own roles (written in the template, under its folder). Its Detect, on an application, reads the remote at a branch: the [repository manifest](#repository-manifest-poloyaml) (`polo.yaml`) of
the application's folder, which comes before what the page sets (it says so), and the presets the folder's
files suggest (Vite, Next.js, Nuxt, Astro, SvelteKit, React Router, a start script, a Dockerfile, a
Procfile, Go, Django, FastAPI, Flask, Rust, Rails, Rack, static files), each with what suggests it: Use puts
one in the draft, Copy as polo.yaml gives the same for the repository. Its API, for admins only:

| Endpoint | What it does |
|---|---|
| `GET /_polo_/api/configuration` | The files Polo reads, each with its applications: whether Polo has each (`loaded`) and runs it as the file writes it (`applied`), why it leaves one out (`error`), the file's `warnings` about it; a [template](#sub-applications) also has `template` (the `branch`, `commit`, `listedAt` and `error` of its last listing, the `excluded` folders) and `subApplications` (each `name`, `folder`, whether Polo has it, `loaded`, and why it is left out, `error`); `globalFile`; `removed`, the applications Polo keeps until it restarts though no file has them. |
| `GET /_polo_/api/configuration/applications/:name` | An application as its file writes it (`set`), what Polo makes of it (`effective`, with the defaults; `null` when it is left out), what it uses for a key left out (`defaults`), and its `yaml`; keys as in the file. The `ETag` is the file's `version`. |
| `PATCH /_polo_/api/configuration/applications/:name` | Changes it with a [JSON Patch](https://www.rfc-editor.org/rfc/rfc6902) (`[{"op": "replace", "path": "/healthcheck/url", "value": "/ready"}]`), paths under the application. The answer comes once Polo runs the change (6 seconds at most). |
| `POST /_polo_/api/configuration/applications` | Adds `{"file": "polo.yml", "application": {"name": …, "remote": …, "commands": …}}` at the end of a file's applications (the file by its path or its name). |
| `GET /_polo_/api/configuration/global`, `PATCH …/global` | The global section, likewise: `restart` says the file differs from what Polo runs with. A change of `auth.roles` or `max_concurrent_sessions` applies at once, the rest at the next start. It goes to the file of the global section, else to the first file. |
| `POST /_polo_/api/configuration/sub-applications/test` | A template's tester: `{"template": {…as its file would write it}, "application": …, "branch": …}` answers the `branches`, the `branch` read, its `commit`, how many `folders` it has, the `excluded` ones, the template's `warnings`, and the `candidates`: each folder the pattern matches, its `captures`, the `name`, `hosts` and `paths` of its sub-application, and its `state` (`new`, `loaded` from this template, `taken` by another application's name, `error`). An `application` named lends the saved template's secrets the editor has masked. Nothing is saved. |
| `POST /_polo_/api/configuration/detect` | Detect: reads a branch of a remote, `{"remote": …, "paths": […], "branch": …, "main": "^main$", "application": …, "credentials": {…}}`, and answers its `branches`, the `branch` read (the one asked, else the first the `main` test matches, else the remote's HEAD), its `commit`, the application's `folder` and its `entries`, the folder's `repositoryFile` (the [repository manifest](#repository-manifest-poloyaml) the sessions would take, its `warnings`, the `error` a session would fail on, `ignored` for a configuration of Polo itself) and the `presets` its files suggest. An `application` named lends its saved credentials when the request leaves the password out or masked. Polo keeps a clone of each remote it reads, in `<sessions_folder>/.inspect` (commits and trees only, when the remote serves partial clones); nothing runs. |

Two differences from JSON Patch, for keys that may be left to their defaults: `add` and `replace` both
set a key, making the mappings missing on the way, and `remove` of a key that is not set does nothing
(the mappings it leaves empty go too). `move`, `copy` and `test` are as in the RFC.

A change Polo would not read as it is written is not written, and answered `422` with the reason: an
application it would leave out (a required key missing, a pattern that is not a regex), a name another
application has, a key it would ignore (misspelled, or a value of the wrong type), or a `global.auth` that
would stop it at its start. A malformed patch is `400`. With `If-Match: "<version>"` a change made on a
file that changed since gets `412`. Secrets are shown masked (`***`: `credentials.password`, the passwords
and tokens of the remotes, the secrets of `auth` and `webhooks`; a `${VAR}` as written): a change that
sends one back masked is refused (`400`), one that sends a new value writes it.

Changing an application's `remote` does not reach its existing clone (see TD-003 in
[the tech debt register](tech-debt/README.md)).

## A minimal configuration

```yaml
applications:
  - name: web
    remote: https://github.com/acme/web
    commands:
      start:
        - command: npm ci
        - command: npm start -- --port {{port}}
          fire_and_forget: true      # the server: Polo keeps it running and stops it with the session
    healthcheck:
      retry_interval: 2              # the first probe waits this long (default 30)
    branches:
      - test: ^main$
        main: true                   # requests no session claims go to this branch
        watch: true                  # started by itself, rebuilt at each new commit
```

With no `global:`, Polo listens on `0.0.0.0:8888`. `{{port}}` is a free port Polo picks for each session;
the default `target` (`http://127.0.0.1:{{port}}`) proxies to it.

## `global:`

### Server

| Option | Type | Default | What it does |
|---|---|---|---|
| `host` | string | `0.0.0.0` | The address Polo listens on. |
| `port` | int | `8888` | The port Polo listens on. With `443` Polo serves HTTPS, with `tls_cert` and `tls_key`. |
| `tls_cert`, `tls_key` | path | | The certificate and key of the HTTPS server. Read only when `port` is `443`. |
| `public_url` | string | | Unused: still accepted, for the configurations of v1, but nothing in Polo reads it. The URL the manager links to for the integrations is `integrations.server.public_url`. |
| `debug` | bool | `false` | Serves pprof on `127.0.0.1:7779` and logs the debug lines (the output of the commands). `GO_ENV=development` turns the debug lines on too. |
| `force_colors` | bool | `false` | Sets `FORCE_COLOR=1` and `CLICOLOR_FORCE=1` for every command, so that tools colour their output when it is not a terminal (the manager draws the colours). Not set when `NO_COLOR` is, in Polo's environment or the command's. |

### Sessions

| Option | Type | Default | What it does |
|---|---|---|---|
| `sessions_folder` | path | `<executable folder>/.sessions` | Where the clones of the applications and the folders of the sessions go. A relative path is relative to the folder of the executable (`POLO_CWD` when set, the working directory with `GO_ENV=development`), where `polo.db` is too: not to the working directory (`/` under launchd), nor to the folder of the file that sets it (`/etc/polo` is read-only in the Docker image and the Helm chart). An absolute path is used as it is. A folder that Polo before v2 left in the working directory stays in use while the executable's folder has none, with a warning (see [Changes from v1](#changes-from-v1)). |
| `max_concurrent_sessions` | int | `10` | The alive sessions of all applications together. A new session past it fails ("Reached global maximum concurrent sessions"). The sessions a `stop_first` replacement is about to stop don't count. Taken at once when the file changes, without a restart. When the applications' own `max_concurrent_sessions` add up to more, Polo warns (in its log and on the Server page): a commit that rebuilds several of them at once may then fail. |

### Proxying

| Option | Type | Default | What it does |
|---|---|---|---|
| `trusted_proxies` | list of strings | `[private_ranges]` | The proxies in front of Polo whose `X-Forwarded-For`, `-Host` and `-Proto` reach the sessions as they are: CIDRs (`203.0.113.0/24`), addresses, or `private_ranges` (loopback, 10/8, 172.16/12, 192.168/16, fc00::/7). The headers of anybody else are replaced by what Polo sees. An empty list (`[]`) trusts nobody. |
| `subdomains.domain` | string | off | Routes requests by host: `<alias>.<domain>` is a session (`brave-turing.preview.example.com`), `<branch or tag>.<domain>` the session of that checkout (`feature-login.preview.example.com`), built on demand like a smart URL. Two sessions then open side by side in one browser. Needs a wildcard DNS record and a wildcard certificate. |

### Sign-in (`auth`)

Without users, `tokens` and `oidc`, Polo asks nobody to sign in, as before v2. With any of them, the
manager, the API and the builds need a sign-in, and so do the sessions unless the
[roles](#who-may-do-what-roles) open them to visitors. A signed-in person is an **admin** (what a builder does, and manages
the users), a **builder** (creates and deletes sessions, writes review notes) or a **viewer** (looks). A
mistake in `auth` stops Polo at startup, so that it never starts open by accident.

**The first admin.** While Polo has no admin, it prints a setup code in its log when it starts, and
writes it in the file `setup-code` in its folder (next to `polo.db`):

```
INFO  No admin yet: create one at https://polo.example.com/_polo_/auth/setup with the code 7KQ2-M9XD-4TPH (also in /var/lib/polo/setup-code)
```

Whoever has the code opens `/_polo_/auth/setup` and creates the admin, with a name and a password (10
characters at least); a new code at each start, until then. Polo works as configured meanwhile: a Polo
open to everybody stays open until the admin exists, and its setup page can keep the applications open to
visitors: the default of the `anonymous` role is then `use` and `watch` (kept in `polo.db`), until
`roles` say otherwise. The users are kept in `polo.db` (their passwords as argon2id
hashes), and sign in with their name and password on the sign-in page. `tokens` and `oidc` keep working
next to them.

**Managing the users.** Admins manage the users of `polo.db` at `/_polo_/admin/users` (Administration →
Users, in the manager's sidebar): add one, change their role (it counts at once: Polo reads it at each
request), see the browsers each is signed in with and when they were last seen, sign them out of one
browser or of all, set their password, disable them (which signs them out), delete them; Polo never lets
the last admin go. A password an admin gives (to a new user, or a new one) is **temporary** unless they
say otherwise: at their next sign-in the user chooses one of their own before getting in. There admins
also promote the users of the configuration (below) and sign everybody out (a new key for the cookies:
everybody signs in again, the admin who asks excepted; tokens keep working). Each user of `polo.db`
changes their own password at `/_polo_/account`, which signs out their other browsers. Behind the pages,
for scripts with an admin's token:

| Request | What it does |
|---|---|
| `GET /_polo_/api/users` | The users of `polo.db` (with their `browsers`, `lastSeenAt`, `temporaryPassword`, `disabledAt`, `createdBy`, `passwordChangedAt`), and the ones of the configuration that can be promoted. |
| `POST /_polo_/api/users` | Adds a user: `{"name", "password", "role", "temporary"}`. |
| `PATCH /_polo_/api/users/:id` | Changes `role`, `disabled` or `password` (with `temporary`, and `signOut` to sign them out of their browsers); disabling signs them out. |
| `DELETE /_polo_/api/users/:id` | Deletes a user. |
| `DELETE /_polo_/api/users/:id/sign-ins` | Signs a user out everywhere. |
| `DELETE /_polo_/api/users/:id/sign-ins/:browser` | Signs a user out of one browser (an ID of their `browsers`). |
| `POST /_polo_/api/configured-users/:name/promote` | Moves a user of the configuration into `polo.db`; `removed` tells whether Polo removed it from the file. |
| `DELETE /_polo_/api/sign-ins` | Signs everybody out. |
| `POST /_polo_/api/account/password` | The user's own new password: `{"current", "password"}` (anybody signed in as a user of `polo.db`). |

A refusal says why in `reason`: `invalid_name`, `weak_password`, `invalid_role`, `name_taken`,
`last_admin`, `wrong_password`, `too_many`, `not_a_user`. The sign-in with a temporary password
(`POST /_polo_/auth/password`) answers `409` `password_change` until it also sends `new_password`
(`weak_password`, `same_password` when it is refused).

**API keys.** Each user of `polo.db` makes keys for machines in their account page (`/_polo_/account`,
or `POST /_polo_/api/account/keys` with `{"name", "capabilities", "applications", "expiresInDays"}`): a
coding agent, a script. A key goes as `Authorization: Bearer polo_…` on Polo's own paths and acts as
its user, restricted to the capabilities it was given (among the ones the user's role has somewhere,
and `manager` for the manager, its status, events and graphs) and maybe to some applications: it may
what the role may there and what the key says, both. Polo knows a key by its hash and keeps it sealed
(AES-GCM, with a key made from `cookie_secret`, else from the cookies' key of `polo.db`), so that its user
sees it again in the account page (`GET /_polo_/api/account/keys/:id/key`; never to a key). A key made
before Polo sealed them, or under another `cookie_secret`, has its hash only (`kept: false`, `key_not_kept`):
it still works, and a new one shows. A key ends when its user revokes it, when it expires, and with its
user (disabled, deleted). Keys do not manage users or keys.

**Users in the configuration.** `users` lists people who sign in with a name and a password too, for a
Polo configured by files (a ConfigMap): their hashes come from `polo hash-password`. A user of `polo.db`
with the same name wins (Polo warns). From the admin page an admin **promotes** one into `polo.db`, where
they can be managed: Polo then removes them from the configuration file, or says to when it cannot write
it.

**Failed sign-ins** slow down whoever sends them: after 5 failures of a name from an address, each one
more makes it wait twice as long (from a second up to 15 minutes), and 20 failures from an address make it
wait 15 minutes (`429`, `Retry-After`). The address is the client's as `trusted_proxies` tells it. A sign-in
that succeeds clears its name's count; no account is ever locked from every address.

**The way back in.** On the machine Polo runs on, the `polo` binary manages the users of `polo.db`, even
while Polo runs (it sees the changes within 10 seconds):

```sh
polo users list
polo users add simone --role admin      # asks for the password; or reads it from the input
polo users reset-password simone        # signs simone out everywhere
polo hash-password                      # prints a hash for users[].password_hash
```

They read `polo.db` in Polo's folder (`POLO_CWD`, else the executable's); `--folder` names another.

**The cookie.** A sign-in lasts `session_ttl`. The cookies are signed with `cookie_secret`, else with a
key Polo makes once and keeps in `polo.db`, so a restart signs nobody out, and with a stamp of each
credential: a user's new password signs them out everywhere, and a token's cookies end with the token.
Each cookie also names its **sign-in**, a row of `polo.db` with the browser (its user agent and address)
and when it was last seen (written at most once a minute): deleting it signs that browser out. A cookie
made before Polo kept them names none, and works until it expires.

The secrets (`tokens[].token`, `users[].password_hash`, `cookie_secret`, `oidc.client_secret`) may be written `${ENV_VAR}`: Polo
reads them from its environment, and leaves those variables out of the commands of the sessions (see
[Secrets](#secrets)).

| Option | Type | Default | What it does |
|---|---|---|---|
| `tokens` | list | | API keys (CI, agents, small teams): `Authorization: Bearer <token>`, or pasted in the sign-in page. |
| `tokens[].name` | string | required | Who the token is: the name shown for what it does. |
| `tokens[].token` | string | required | 16 characters at least. |
| `tokens[].role` | string | `builder` | `admin`, `builder` or `viewer`. With an admin token, Polo offers no setup code. |
| `users` | list | | People who sign in with a name and a password, next to the users of `polo.db`. |
| `users[].name` | string | required | What they sign in with: 1 to 64 characters, unique without regard to case. |
| `users[].password_hash` | string | required | An argon2id hash in the PHC format, as `polo hash-password` prints it. May be `${ENV_VAR}`. |
| `users[].role` | string | `builder` | `admin`, `builder` or `viewer`. With an admin, Polo offers no setup code. |
| `oidc` | object | | Signs people in with an identity provider (Google, Keycloak, GitLab…). |
| `oidc.issuer` | string | required | The issuer URL; Polo discovers the provider from it. |
| `oidc.client_id` | string | required | |
| `oidc.client_secret` | string | | |
| `oidc.redirect_url` | string | required | `<URL of Polo>/_polo_/auth/callback`. |
| `oidc.scopes` | list | `[openid, email, profile]` | |
| `oidc.allowed` | list | anyone the provider accepts | Who may sign in: e-mail addresses, or domains written `@example.com`. The provider must return a verified e-mail address. |
| `oidc.builders` | list | all of them | Who of them is a builder, same format; the others are viewers. |
| `oidc.provider_name` | string | | Shown on the sign-in button. |
| `cookie_secret` | string | kept in `polo.db` | Signs the sign-in cookies, and seals the API keys Polo shows again: 32 characters at least. When missing, a key made once and kept in `polo.db`. Changing it signs everybody out, and the keys made before work but are no longer shown. |
| `cookie_domain` | string | the host | Shares the sign-in between hosts: `example.com` covers `polo.example.com` and the session subdomains. |
| `session_ttl` | int (hours) | `12` | How long a sign-in lasts. |
| `roles` | map | | What each role (`anonymous`, `viewer`, `builder`) may do with every application, unless an application or a branch rule names that role: see [Who may do what](#who-may-do-what-roles). |

```yaml
global:
  auth:
    cookie_secret: ${POLO_COOKIE_SECRET}
    cookie_domain: example.com
    tokens:
      - name: ci
        token: ${POLO_CI_TOKEN}
        role: builder
    users:
      - name: simone
        password_hash: $argon2id$v=19$m=19456,t=2,p=1$c29tZXNhbHRzb21lc2FsdA$3wB2…   # polo hash-password
        role: admin
    oidc:
      issuer: https://accounts.google.com
      client_id: polo
      client_secret: ${POLO_OIDC_SECRET}
      redirect_url: https://polo.example.com/_polo_/auth/callback
      provider_name: Google
      allowed: ["@example.com"]
      builders: [lead@example.com]
```

### Webhooks

Git hosts announce pushes and pull requests at `/_polo_/webhooks/github` and `/_polo_/webhooks/gitlab`:
the applications whose `remote` is that repository fetch right away (instead of at their next
`fetch.interval`), its [templates](#sub-applications) look for their folders again, and the sessions of
a closed pull request stop. An endpoint without a secret is off.

| Option | Type | Default | What it does |
|---|---|---|---|
| `webhooks.github.secret` | string | off | The secret that signs GitHub's payloads (`X-Hub-Signature-256`). May be `${ENV_VAR}`. |
| `webhooks.gitlab.secret` | string | off | GitLab's secret token (`X-Gitlab-Token`). May be `${ENV_VAR}`. |

### MCP server

| Option | Type | Default | What it does |
|---|---|---|---|
| `mcp.enabled` | bool | `false` | Serves an MCP server for coding agents at `/_polo_/mcp` (Streamable HTTP): they read the review notes left on the pages of the sessions, reply to them and resolve them. Once somebody signs in it takes an [API key](#sign-in-auth) (or a token): `list_notes` and `get_note` need `read_notes`, `reply_to_note` `reply_notes`, `resolve_note` `resolve_notes`, per application; without any sign-in it answers localhost only. |

```sh
claude mcp add --transport http polo https://polo.example.com/_polo_/mcp --header "Authorization: Bearer polo_…"
```

### Integrations

A second server, next to the main one. Its only integration is Tilt: when a command of a session prints
`Tilt started on <url>`, the build page links to that Tilt dashboard through this server.

| Option | Type | Default | What it does |
|---|---|---|---|
| `integrations.enabled` | bool | `false` | Starts the integrations server. |
| `integrations.server.host` | string | `0.0.0.0` | Its address. |
| `integrations.server.port` | int | `8889` | Its port (plain HTTP). |
| `integrations.server.public_url` | string | `http://127.0.0.1:<port>` | The URL the manager links to (`<public_url>/tilt/<session>/<dashboard>`). |
| `integrations.tilt.enabled` | bool | `false` | Proxies the Tilt dashboards of the sessions. |

### Preview features

| Option | Type | Default | What it does |
|---|---|---|---|
| `features_preview.advanced_terminal_output` | bool | `false` | Runs the commands of the sessions in a pseudo-terminal, and the build page shows that terminal's output. A preview. |

## Applications

Each item of `applications:` is one application. The options marked *shared* can also be set per
branch (see [Branches](#branches)); the others belong to the application only.

### Identity and routing

| Option | Type | Default | What it does |
|---|---|---|---|
| `name` | string | required | The name of the application. Polo derives its id (folder names, the Helm release) from it. |
| `is_default` | bool | `false` | The application whose main branch gets the requests no session claims (no cookie, no smart URL) on the hosts no `default_hosts` lists. A smart URL naming no application (`/s/<branch>`) names one of its checkouts, and a session subdomain (`<branch>.<domain>`) looks in it first. |
| `default_hosts` | list of hosts | | The hosts this application is the default one on: there, what no session claims goes to its main branch, never to the `is_default` application's. Host names only (`app.example.com`; port and case ignored, a URL is skipped with a warning). When two applications list a host, the first one loaded gets it. A proxy in front of Polo must keep the client's `Host`. |
| `target` | URL | `http://127.0.0.1:{{port}}` | Where Polo proxies the requests of a session. Accepts placeholders. *shared* |
| `host` | string | the host of the target | The `Host` header the session gets. Wins over `preserve_host`. *shared* |
| `preserve_host` | bool | `false` | The session gets the `Host` the client asked for (`app.example.com`) instead of the host of its target. *shared* |
| `headers` | object | | Changes to the headers of the requests sent to the session (below). *shared* |
| `forwards` | list | | Requests sent elsewhere than the target, and TCP/UDP ports forwarded (below). *shared* |
| `helper` | object | | The helper Polo injects into the HTML pages of the sessions (below). *shared* |

**`headers`** holds four lists, applied in this order: `replace`, `add`, `set`, `del`. Each entry of the
first three is `Name=value` (split at the first `=`, so the value may hold more); a malformed one is
skipped with a warning. The same headers go with the health check and warmup requests.

| Option | Type | What it does |
|---|---|---|
| `headers.replace` | list of `Name=value` | Sets the header only when the request has it already. |
| `headers.add` | list of `Name=value` | Adds a value to the header. |
| `headers.set` | list of `Name=value` | Sets the header, replacing its values. |
| `headers.del` | list of names | Removes the header. |

**`forwards`** are checked in order before the target. An HTTP forward (the default `protocol`) matches
the path and query of the request:

| Option | Type | Default | What it does |
|---|---|---|---|
| `protocol` | string | `HTTP` | `HTTP`, `HTTPS`, `TCP` or `UDP`. |
| `pattern` | regex | required (HTTP) | Matched against the path and query of the request. |
| `to` | URL or path | required (HTTP) | Where the request goes: an absolute URL, or a path on the target. `$1`, `$2`… are the groups of `pattern`; accepts placeholders. |
| `host` | string | | The `Host` header of the forwarded request. Without it, the host of `to` (or the client's, with `preserve_host`). |
| `headers` | object | | Header changes for this forward, as above. |

A TCP or UDP forward makes Polo listen on a port once the session has started and pass the connections
to the session (a connection counts as using the session, for `recycle.inactivity_timeout`):

| Option | Type | Default | What it does |
|---|---|---|---|
| `source_host` | string | `0.0.0.0` | Where Polo listens. Accepts placeholders. |
| `source_port` | string | required | The port Polo listens on. Accepts placeholders. |
| `destination_host` | string | required | Where the connections go. Accepts placeholders. |
| `destination_port` | string | required | Accepts placeholders (`{{port2}}`). |

A `{{port2}}` (or any `{{portN}}`) in a forward has a value only when a start command used it first:
forwards don't pick ports.

```yaml
forwards:
  - pattern: ^/api/(.*)$
    to: http://127.0.0.1:{{port2}}/$1
  - protocol: TCP
    source_port: "5433"
    destination_host: 127.0.0.1
    destination_port: "{{port3}}"
```

**`helper`**:

| Option | Type | Default | What it does |
|---|---|---|---|
| `helper.position` | string | `bottom-left` | `bottom-left`, `bottom-right`, `top-left` or `top-right`. |
| `helper.activity` | string | `off` | What the helper shows while the session that replaces its own (a new commit of a watched branch, or a session asked for with `recycle.replace: stop_first` or `confirm`) builds, starts, waits to be switched to, serves or fails. `off`: nothing more than before. `ring`: a ring of light turns around its dot, and hovering it shows a line saying what happens (`Building 5e8518a 0:42`, `Switching to 5e8518a`, `5e8518a is live`…). `expand`: the ring, and the line unfolds by itself, with a button when there is something to do: Switch (`confirm`, for builders), Reload (the new commit serves), Logs (it failed, for who may `watch`). The program the build runs and its step show on hover to who may `watch`. Another value is ignored with a warning. |
| `helper.injection.always` | bool | `false` | Also injects the helper into HTML responses that have no `<body>` tag (fragments), wrapping them in one. Pages with a `<body>` always get it. |
| `helper.injection.only` | list of regexes | | The same, only for the paths that match one of these. An invalid regex is skipped with a warning. |

### The repository

| Option | Type | Default | What it does |
|---|---|---|---|
| `remote` | string | required | The git repository: a URL (`https://`, `git@`) or a folder of this machine. Put no password in it: use `credentials`. *shared* |
| `credentials` | object | | Signs Polo's own git commands in to an `http(s)` remote (below). |
| `paths` | list of folders | the whole repository | The folders of the repository the sessions get (below). |
| `watch_ignore` | list of patterns | none | The files whose changes don't build a watched branch again, as a `.gitignore` writes them (below). |
| `fetch.interval` | int | `60` | How often Polo fetches the remote. |
| `disable_terminal_prompt` | bool | `true` | Runs Polo's git commands with `GIT_TERMINAL_PROMPT=0`, so that a remote asking for a password fails instead of waiting. *shared* |
| `recurse_submodules` | bool | `true` | Clones the submodules too. *shared* |
| `use_folder_copy` | bool | `false` | Builds the folder of a session by copying the application's own clone instead of cloning it. |
| `clean_on_exit` | bool | `true` | Deletes the folder of a session when the session goes away (not while a failed session is about to be retried). |
| `repository_configuration` | bool | `true` | The sessions take the repository manifest, the `polo.yaml` of the application's folder in the repository, over the options below ([Repository manifest](#repository-manifest-poloyaml)). `false` leaves it out. *shared* |

**`credentials`** are what Polo's own git commands (clone, fetch, reset) sign in to an `http(s)`
remote with, so that the remote's URL holds no secret. The commands of the sessions never get them.
Only the remote's host gets them (git 2.31 or later). A password left in the `remote` URL is masked
wherever Polo shows it, but git keeps it in `.git/config` of every clone, where builds can read it:
Polo warns about it at load.

| Option | Type | Default | What it does |
|---|---|---|---|
| `credentials.username` | string | `git` | Some servers (ibis) ignore it. |
| `credentials.password` | string | required | The password or API key, usually `${ENV_VAR}`. Empty, the credentials are ignored with a warning; also ignored for a remote that is not `http(s)`. |

**`paths`** suit monorepos. Only the listed folders, the files at the root of the repository and those
directly in the folders above them are checked out (git's sparse checkout, cone mode), and only their
contents are downloaded (a partial clone, when the remote is not a folder of this machine and serves
one). A watched branch is built again only for the commits that change something under the paths, and
once when the paths change; any commit can still be built by hand. The commands still run from the root
of the repository. Each path is a folder relative to the root of the repository: no leading `/`, no
`..`, no patterns (`*`, `?`, `[ ]`, `\`, `!`); invalid entries, and a folder inside another listed one,
are dropped with a warning. The application's own git commands that need contents outside the paths
(`git show`, `git log -p`) fetch them from the remote without the credentials (TD-007).

```yaml
remote: https://git.example.com/acme/monorepo
credentials:
  password: ${GIT_PASSWORD}
paths:
  - apps/web
  - packages/ui
```

**`watch_ignore`** lists the files whose changes don't build a [watched](#branches) branch again, in
the format of a `.gitignore` at the root of the repository: a pattern without a slash (`*.md`,
`docs/`) matches at any depth, one with a slash at the start or in the middle (`/CHANGELOG.md`,
`apps/web/*.snap`) from the root; a trailing `/` is a folder and all it holds, `**` any number of
folders, `!` takes back a file a pattern before it listed, and an entry starting with `#` is a comment.
When a branch gets new commits, Polo compares its head with the commit its session was built from: if
every file that changed (under the `paths`, with them) is listed, the session keeps serving and nothing
is built. The next commit that changes another file builds the head as usual, the ignored changes with it.
The board dims the commits the watch skips. Any commit can still be built by hand, and a watched branch
without a session gets one whatever its commits change. Unlike git, which never looks inside a folder it
ignores, `!` takes back a file of an ignored folder too (`docs/`, then `!docs/api.md`); a commit that
changes nothing (`git commit --allow-empty`) builds nothing either. An invalid pattern (an unclosed `[`)
is left out with a warning. Quote the patterns that start with `*` or `!`: YAML reads them otherwise.
A [repository manifest](#repository-manifest-poloyaml) may set its own, which replaces this one.

```yaml
watch_ignore:
  - '*.md'
  - docs/
  - .github/
  - '!docs/api.md'
```

### Repository manifest (`polo.yaml`)

A **repository manifest** is a `polo.yaml` that a repository keeps next to the application's code, to
say itself how the application builds, runs and is watched. It goes in the application's folder: the
first of its `paths` as written (put the application's own folder first), else the root of the
repository. A `polo.yml` is read when there is no `polo.yaml`.

Each session reads the manifest at its commit, once checked out, and what it says comes **before** the
application's options and its branch rule's: what Polo's configuration says applies to the commits
whose folder has none. A commit that changes the manifest is always built again, like any other change
under the paths, even when `watch_ignore` lists it. The build page shows which file a session took, and
the editor's Detect reads it from a branch of the remote (and copies a preset as one).

```yaml
# apps/web/polo.yaml: the manifest of an application whose first path is apps/web
commands:
  start:
    - command: pnpm install --frozen-lockfile --ignore-scripts
    - command: pnpm run build
    - command: pnpm exec vite preview --host 127.0.0.1 --port {{port}} --strictPort
      fire_and_forget: true
healthcheck:
  url: /
startup:
  timeout: 600
watch_ignore:                 # from the root of the repository, not from apps/web
  - '*.md'
  - apps/web/stories/
```

A manifest is the same YAML as an application of Polo's configuration, without the application around
it (no `name`, no `applications:`), and holds only these keys, with the same syntax and placeholders
(`{{port}}`, `{{commit}}`…, [Placeholders](#placeholders)):

| Key | Syntax | Over the application's |
|---|---|---|
| `commands` | [`commands`](#commands): `start`, `stop`, `clean` | Replaces them whole (below). |
| `healthcheck` | [`healthcheck`](#healthcheck-shared) | Field by field. |
| `startup` | [`startup`](#startup-shared) | `timeout`, `retries`: each, when not zero. |
| `warmup` | [`warmup`](#warmup) | Replaces it whole. |
| `target`, `host`, `preserve_host` | [Identity and routing](#identity-and-routing) | Each, when set. |
| `headers` | [`headers`](#identity-and-routing) | Each list, when not empty. |
| `forwards` | [`forwards`](#identity-and-routing), HTTP only | The whole list, when not empty. |
| `helper` | [`helper`](#identity-and-routing) | As a [branch rule](#branches)'s. |
| `port` | [`port.except`](#port-shared) | When not empty. |
| `watch_ignore` | [`watch_ignore`](#the-repository): gitignore patterns | Replaces it whole, when set (`[]`: every change builds). |

- The other options stay with Polo's configuration (`remote`, `credentials`, `paths`, `default_hosts`,
  `roles`, the limits, `branches`, `recycle`, `fetch`, `runtime`…): the session's log warns about one
  the manifest sets, and leaves it out.
- Its `commands` replace the application's whole, `start`, `stop` and `clean`: `start` is required, and
  `stop` too unless a start command is `fire_and_forget`; without `clean`, none runs. They run from the
  folder of the manifest: a relative `working_dir` is relative to it. The `clean` commands run when the
  session is cleaned up, before Polo deletes its folder: the place to free what a build keeps outside
  it (a build tool's caches or server).
- Its `watch_ignore` patterns are read from the root of the repository, as the application's are (not
  from the folder of the manifest, unlike its commands). The watch reads the manifest of the commit the
  running session was built from; since a commit that changes the manifest is always built, that is the
  manifest of the branch's head too.
- `forwards` of the TCP and UDP protocols are left out with a warning: they open a port on Polo's host,
  which only Polo's configuration may.
- A manifest Polo cannot take (not YAML, `commands` without `start`) fails the session, with the reason
  in its log: the application's own commands do not run in its place. What Polo cannot read in it (an
  invalid forward, regex or pattern, malformed headers) is left out, with a warning in the session's log.
- A `polo.yaml` that is a configuration of Polo itself (with `global:` or `applications:`, as a
  repository may hold for a Polo of its own) is not a manifest: it is left out, with a warning.
- `repository_configuration: false`, on the application or on a branch rule, leaves the manifest out.

Whoever may push to a branch decides what its sessions run, manifest or not (the build runs the
repository's scripts): the manifest only lets them say it in the repository too.

### Who may do what (`roles`)

Once somebody has to sign in, every request has a **role**: `anonymous` (who did not sign in),
`viewer`, `builder` or `admin`. `roles` (*shared*: a branch rule may set its own) says what each role may
do with the application, as a list of **capabilities**:

| Capability | What it lets do |
|---|---|
| `use` | Open its sessions: their pages, its smart URLs and permalinks of running sessions, its main branch, its subdomains. |
| `watch` | Follow the start of a session and its failure: the build page, the build log, the health check. |
| `helper` | The session helper in its pages: the status of the session (also once it stopped: with `helper.activity`, a page whose session a new commit replaced says when the new one serves), its exit. Its Logs (the build log of the running session) needs `watch` too. |
| `logs` | The application's own output (the lines of the `fire_and_forget` commands); without it, the build log only. |
| `build` | Start sessions (the API, smart URLs, permalinks, subdomains), stop and switch them, fetch the remote. |
| `read_notes` | Read the review notes (the helper, the REST API, the MCP server's `list_notes` and `get_note`). |
| `write_notes` | Leave a note. |
| `reply_notes` | Answer a note (`reply_to_note`). |
| `resolve_notes` | Resolve or reopen a note (`resolve_note`). |
| `delete_notes` | Delete a note. |

```yaml
roles:
  anonymous: [use, watch]      # visitors use it and watch its sessions start
  viewer: [use, read_notes]
```

A role the application names replaces, there, what `global.auth.roles` (or the default) gives it; the
roles it does not name keep theirs. A branch rule's roles replace the application's the same way.
Who may not read the manager (visitors, an API key without `manager`) reads of a session its build
only: its `target`, `port`, `folder`, `variables` and `integrations` come empty.
**Defaults**: `builder` may everything, `viewer` `use`, `watch`, `helper`, `logs` and `read_notes`,
`anonymous` nothing (`use` and `watch` when the setup kept the applications open); `admin` may everything, always (it cannot be configured). Anonymous may not write,
answer, resolve or delete notes (a note is signed by who wrote it). The manager (its status, events and
graphs) is for the signed-in roles. While nobody has to sign in (no users, tokens or OIDC), everybody may
everything, as before.

Admins set the roles of every application and of each one in the manager, at **Administration →
Access** (`/_polo_/admin/access`, and `/_polo_/admin/access/<application>`): a grid of the roles and the
capabilities, where a role of an application inherits from every application until it gets rules of its
own there. Its API: `GET /_polo_/api/access` (each role's capabilities and where they come from, and its
`members`: the people and the tokens with that role), `PUT /_polo_/api/access/global` and
`PUT /_polo_/api/access/applications/:name` with `{"roles": {"anonymous": ["use"], "viewer": null}}`, null
giving a role back to the level above. Polo writes them in the configuration files, and takes them at
once. The branch
rules' roles are written in the files by hand.

### The session lifecycle

#### `commands`

| Option | Type | Default | What it does |
|---|---|---|---|
| `commands.start` | list of commands | required | Build and run the session, one after the other. *shared* |
| `commands.stop` | list of commands | required, unless a start command is `fire_and_forget` | Stop the session. Polo then stops what `fire_and_forget` commands started. All of them run, unless one fails without `continue_on_error`. *shared* |
| `commands.clean` | list of commands | | Run when a session is cleaned up: after it stopped or failed. A branch cannot override them. |

Each command:

| Option | Type | Default | What it does |
|---|---|---|---|
| `command` | string | required | Run with `/bin/sh -c` (`cmd /S /C` on Windows). Accepts placeholders. |
| `environment` | list of `NAME=value` | | Added to Polo's environment for this command (the last of two with the same name counts). Values accept placeholders, and `${VAR}`, read from Polo's environment, secrets included (see [Secrets](#secrets)); `$${VAR}` is the text `${VAR}` as written. |
| `working_dir` | path | the folder of the session | A relative path is relative to the folder of the session; an absolute one is used as it is. |
| `output_variable` | string | | Stores the last line the command printed in this variable (`{{container_id}}`). See [Output variables](#output-variables). |
| `continue_on_error` | bool | `false` | A failure is logged, and the next command runs. Without it, a failing start command fails the session. |
| `timeout` | int | none | Kills the command after this many seconds. Not for `fire_and_forget` commands. |
| `start_healthchecking` | bool | `false` | Starts the health check once this command is done, while the next commands run. |
| `fire_and_forget` | bool | `false` | The command is the server: Polo leaves it running, follows its output into the session logs, and stops it (with the processes it started) when the session goes away: SIGTERM to its process group, SIGKILL 5 seconds later. Several stop in the reverse order of their start, each once the one started after it is gone: a server goes before the database it started after, and drains with it. Its output file and what Polo keeps when it fails: see [`logs`](#logs). |

The first command that is `fire_and_forget` or `start_healthchecking` is the one that starts serving:
`recycle.replace: stop_first` stops the old session right before it. With neither, that is the first
start command.

#### `healthcheck` (*shared*)

Polo probes the target until the session answers, then keeps probing while it runs. A session that
fails `max_retries` probes in a row is destroyed (and restarted as `startup.retries` allows); a running
one is `degraded` in the meantime.

| Option | Type | Default | What it does |
|---|---|---|---|
| `enabled` | bool | `true` | `false`: no health check; the session is started as soon as its start commands succeed. |
| `method` | string | `GET` | |
| `url` | path | `/` | Joined to the path of the target. |
| `status` | int | `200` | The status a healthy session answers. |
| `timeout` | int | `20` | The time one probe may take. |
| `max_retries` | int | `5` | Failed probes in a row before the session is destroyed. |
| `retry_interval` | number | `30` | The wait before the first probe and between probes (decimals allowed: `0.5`). |

A branch overrides the health check field by field: setting only `url` keeps the rest of the
application's.

#### `startup` (*shared*)

| Option | Type | Default | What it does |
|---|---|---|---|
| `startup.timeout` | int | `300` | The time the start commands and the warmup may take together. |
| `startup.retries` | int | `0` | How many times a session whose build or health check failed is started again. |

#### `warmup`

Requests Polo sends once the start commands are done, before the session is health-checked (to fill a
cache, compile pages on demand). A warmup that keeps failing is logged; the session goes on.

| Option | Type | Default | What it does |
|---|---|---|---|
| `warmup.max_retries` | int | `0` | Attempts per URL (`0` and `1`: one). |
| `warmup.retry_interval` | int | `5` | The wait between attempts; `-1` for none. |
| `warmup.urls[].url` | URL | | The whole URL, with placeholders: `http://127.0.0.1:{{port}}/`. |
| `warmup.urls[].method` | string | `GET` | |
| `warmup.urls[].status` | int | `200` | |
| `warmup.urls[].timeout` | int | `20` | |

`warmup` is in the shared struct, so a branch accepts the key, but it does not override the
application's.

#### `recycle` (*shared*)

| Option | Type | Default | What it does |
|---|---|---|---|
| `recycle.inactivity_timeout` | int | `3600` | A session nobody used for this long stops. The sessions of watched branches never do. A negative value turns it off. |
| `recycle.replace` | string | `overlap` | How a new commit of a watched branch replaces its session: `overlap`, `stop_first` or `confirm`. |

**`recycle.replace`**:

- `overlap` starts the new session next to the old one; the old one stops once the new one is ready.
- `stop_first` builds the new session, then stops the old one right before the new one starts serving
  (see `fire_and_forget` and `start_healthchecking` above). For applications that cannot run twice at
  once (one database, one data folder). The session being stopped does not count against
  `max_concurrent_sessions`.
- `confirm` is `stop_first` waiting, once built, for a builder to switch to the new session (from the
  manager, the build page or the helper). The old session serves until then; a restart of Polo waits
  again; a newer commit takes its place; it starts by itself if the old session is gone.

With `stop_first` and `confirm`, a session asked for (from the manager, the API, a link) replaces the
running sessions of its branch the same way, instead of starting next to them: the watch builds a
commit once, so when its session is stopped while it builds, the one asked for at that commit is
what replaces the old one. With `overlap` it starts next to them, as it always did.

#### `port` (*shared*)

| Option | Type | Default | What it does |
|---|---|---|---|
| `port.except` | list of ints | | Ports Polo never picks for `{{port}}`, `{{port2}}`…. |

#### `logs`

A `fire_and_forget` command writes its output to a file of the sessions folder
(`<sessions_folder>/<application>/.polo-background/<session>-<n>.log`), which Polo follows into the
session logs (the last 10,000 lines, in memory) and reads again after a restart of its own. The file
goes with the session.

| Option | Type | Default | What it does |
|---|---|---|---|
| `logs.rotate_size` | int (MB) | `5` | Past this size the file starts over, the part before kept next to it (`….log.1`, replacing the one before): at most twice the size on disk for each command. A change is taken by the running sessions at once. `-1`: never. |
| `logs.exit_lines` | int | `1000` | When the command fails, its last lines are kept in `polo.db`: when it exits by itself (it crashed, it was killed by something other than Polo) with a status other than 0, or when Polo stops it because the health check failed. When the beginning of a Go crash (`panic:`, `fatal error:`, `SIGABRT: abort`…) is further back, pushed out by the stacks of the goroutines, a quarter of them are the lines before it, a quarter its first lines, then a line saying how many were left out, and the last ones. `-1`: none. |
| `logs.exit_retention` | int (days) | `14` | How long they are kept. |

Polo's log says how a command ended (`Background command (pid 123) exited by itself: exit status 2`,
`killed by SIGKILL`, `exit status 137 (SIGKILL)`) with 20 of its lines (from where it crashed, else
the last); the session log says it too, with where the lines are kept. When the health check gives
up on a session whose command still runs, the session log lists what ran in its process group before
Polo stopped it (`Running when stopped: pid 123, up 01:00, cpu 0:42.11: go run .`; Unix only): a
server still compiling or waiting on something, rather than one that crashed. The command runs under a shell that writes its exit status
next to the file, so Polo knows it after a restart too, when it is not its parent any more. The
health check's lines say why the last probe failed (`… Retrying in 30.00 seconds: Get "http://…":
connection refused`).

What was kept is read, by who may read the application's logs, at:

- `GET /_polo_/api/application/:name/exits`, optionally `?session=<uuid>`: the last 100, newest
  first, without their lines (`lineCount` says how many).
- `GET /_polo_/api/exits/:id`: one, with its `lines`.

Each has `application`, `session`, `checkout`, `commit`, `pid`, `command` (secrets masked),
`reason` (`exited` or `healthcheck_failed`), `status` (as written above), `code` and `signal` when
known, `at` and `expiresAt`, and `processes` (what ran in its group, as above) for a command the
health check gave up on.

The files of sessions that are gone (a crash of Polo, a folder left behind) are deleted within the
hour, and what `polo.db` kept once it expires.

### Limits

| Option | Type | Default | What it does |
|---|---|---|---|
| `max_concurrent_sessions` | int | `5` | The alive sessions of this application. A new session past it fails ("Reached maximum concurrent sessions for this application"). |

### Runtime

| Option | Type | Default | What it does |
|---|---|---|---|
| `runtime` | string | `shell` | `shell`: the commands run on this host. `kubernetes`: each session is a Helm release in a namespace of its own. |
| `kubernetes` | object | | Required with `runtime: kubernetes` (below). |

With `runtime: kubernetes` Polo drives `helm` and `kubectl` (on the `PATH`, or `POLO_HELM` and
`POLO_KUBECTL`). The start commands, now optional, run on this host first (to build an image, say);
then Polo creates the namespace, installs the release (`helm upgrade --install`) and waits for its
deployments, then for the health check (unless `healthcheck.enabled: false`). Stopping uninstalls the
release and deletes the namespace, then runs the stop commands.

| Option | Type | Default | What it does |
|---|---|---|---|
| `kubernetes.context` | string | | The kubectl context. Default: in the cluster when Polo runs in a pod, the current context otherwise. |
| `kubernetes.kubeconfig` | path | | The kubeconfig file. |
| `kubernetes.namespace` | string | `polo-{{dns_name}}` | The namespace of a session. Accepts placeholders; made a DNS label. |
| `kubernetes.labels` | map | | Labels added to the namespace, next to Polo's own. Values accept placeholders. |
| `kubernetes.helm.chart` | string | required | A folder of the checkout (`./deploy/chart`) or a chart reference (`oci://…`, `repo/chart`). |
| `kubernetes.helm.version` | string | | The chart version (`--version`). |
| `kubernetes.helm.release` | string | the id of the application | The release name. Accepts placeholders. |
| `kubernetes.helm.values` | list of paths | | Value files of the checkout (`--values`). |
| `kubernetes.helm.values_inline` | string | | A values document with placeholders (`{{port2}}` allocates a port, as in commands), passed after the value files. Lists go here: `--set list[0].key` replaces the whole list of the chart. |
| `kubernetes.helm.set` | map | | `--set key=value`; values accept placeholders. |
| `kubernetes.ready.deployments` | list | every deployment of the namespace | The deployments that must be available. |
| `kubernetes.expose.service` | string | required | The service Polo proxies to. |
| `kubernetes.expose.port` | int | required | Its port. |
| `kubernetes.expose.mode` | string | `cluster` in a pod, `port-forward` otherwise | `cluster`: Polo reaches the service by its cluster DNS name (the default target is `http://<service>.{{kubernetes_namespace}}.svc.cluster.local:<port>`). `port-forward`: `kubectl port-forward` brings it to `{{port}}`. |

```yaml
runtime: kubernetes
kubernetes:
  helm:
    chart: ./deploy/chart
    set:
      image.tag: "{{commit}}"
      host: "{{dns_name}}.preview.example.com"
  expose:
    service: web
    port: 80
```

## Sub-applications

An application with `sub_applications` is a **template**: Polo never serves it, and makes an
application of each folder of its repository that `sub_applications.pattern` matches. Each
sub-application is the template's options, with the pattern's groups written where the template
says `${…}`, the folder as its [`paths`](#the-repository) (unless the template sets them), and the
folder's own options over them. A monorepo of guides, each on its own host:

```yaml
- name: reverse - viz                     # the template: listed by the manager, never served
  remote: https://git.example.com/ue
  credentials:
    password: ${GIT_KEY}
  default_hosts:
    - ${guide}.viz.example.com
  commands: …                             # or each folder's polo.yaml
  branches:
    - test: ^main$
      main: true
      watch: true
  roles:
    anonymous: [use, watch, helper]       # what every sub-application gives visitors…
  sub_applications:
    pattern: ^Docs/(?P<guide>[^/]+)$
    exclude:
      - ^Docs/tools$
    name: reverse - viz - ${guide}
    applications:
      Docs/reversenet:                    # …but this one
        roles:
          anonymous: []
```

| Option | Type | Default | What it does |
|---|---|---|---|
| `sub_applications.pattern` | regex | required | Matched against the path of every folder of the branch, from the root (`Docs/reversenet`). Its groups are `${1}`, `${2}`… and `${name}` for `(?P<name>…)`; `${folder}` is the whole folder (no group may be named `folder`). |
| `sub_applications.exclude` | list of regexes | | Folders left out, though the pattern matches them (Go's regexes have no lookahead). |
| `sub_applications.branch` | string | the main rule's branch, else the remote's HEAD | Where Polo looks for the folders. |
| `sub_applications.name` | string | required | The name of each sub-application: write a placeholder in it, names must differ. |
| `sub_applications.applications` | mapping | | By folder (`Docs/reversenet`), its own options over the template's: mappings key by key (`roles` role by role), anything else replaced. The Access page writes a sub-application's roles here. |

- **Placeholders** are written in every value of the template (not in the keys): `${guide}`,
  `${1}`, `${folder}`. Any other `${…}` stays as it is (`${GIT_KEY}` is still read from Polo's
  environment), and `$${…}` too. The `remote` cannot hold them: Polo lists the folders there.
- Polo lists the folders when it starts, then every `fetch.interval` of the template (and keeps the
  last listing in `<sessions_folder>/.inspect/templates`, so that a restart loads the
  sub-applications, and resumes their sessions, before the remote answers). A folder that appears
  makes its application within that interval; **a folder gone takes its application away**: its
  sessions stop, its review notes stay (they come back with the folder). A listing that fails
  changes nothing.
- A sub-application is an application of its own for the rest: its clone, its branches, its
  sessions, its roles, its review notes, under its name.
- **A name already taken** (an application of the files, another folder) leaves the sub-application
  out, with an error in Polo's log and on the manager's Applications page; nothing is renamed. An
  application the files write with the name of a running sub-application takes it over, sessions and
  all.
- A folder's own `name` (in `sub_applications.applications`) replaces the template's: a sub-application
  that takes the place of an application keeps its name, and so its review notes.
- `is_default` is left out of the sub-applications (only one application is the default).
- An edit that makes a template invalid leaves its sub-applications as they were (the error is
  logged); a template removed from its file takes its sub-applications away.

## Branches

`branches:` is a list of rules. A rule applies to the checkouts (branches, tags, commits) whose name its
`test` matches; the **first** matching rule wins, for its overrides as for `main` and `watch`.

| Option | Type | Default | What it does |
|---|---|---|---|
| `test` | regex | matches everything | A Go regular expression, not anchored: `main` also matches `domain-fix`, so write `^main$`. An invalid one leaves the application out. |
| `main` | bool | `false` | The main branch: the requests no session claims go to its session. Polo starts no session for it by itself unless it is also `watch`ed. |
| `watch` | bool | `false` | Polo starts a session for the branch by itself and builds it again at each new commit (with `paths`, only for commits that change them; with `watch_ignore`, not for commits that change only the files it lists), replacing the old one as `recycle.replace` says. Its sessions never expire. |

A rule may also set the shared options; each one it sets replaces the application's for the checkouts it
matches:

| Overridden | How |
|---|---|
| `host`, `remote`, `target`, `preserve_host`, `disable_terminal_prompt`, `recurse_submodules`, `repository_configuration` | when set |
| `roles` | role by role |
| `helper.position`, `helper.activity`, `helper.injection.only` | when set |
| `helper.injection.always` | only when `true` (a branch cannot turn it off) |
| `forwards` | the whole list, when not empty (an invalid forward of a branch is skipped with a warning) |
| `headers.add`, `.set`, `.replace`, `.del` | each list, when not empty |
| `healthcheck` | field by field |
| `startup.timeout`, `startup.retries` | each, when not zero |
| `recycle.inactivity_timeout`, `recycle.replace` | each, when set |
| `commands.start`, `commands.stop` | each list, when not empty |
| `port.except` | when not empty |

An empty value (`''`, `[]`, `0`) keeps the application's. A branch cannot override `warmup` or
`commands.clean` (accepted, not applied), nor the application-only options: `name`, `is_default`,
`default_hosts`, `paths`, `watch_ignore`, `credentials`, `fetch`, `use_folder_copy`, `clean_on_exit`,
`max_concurrent_sessions`, `runtime`, `kubernetes`.

A branch's `remote` is the remote its sessions are cloned from; the branches and commits Polo knows still
come from the application's `remote`.

```yaml
branches:
  - test: ^main$
    main: true
    watch: true
  - test: ^feature/
    roles:
      anonymous: []
    recycle:
      inactivity_timeout: 1200
```

## Variables and secrets

### Placeholders

`{{name}}` in a command is replaced by the value of the session's variable `name`. A placeholder with
no value is left as it is.

| Placeholder | Value |
|---|---|
| `{{port}}` | A free port picked for the session (never one of `port.except`). |
| `{{port2}}`, `{{port3}}`… | More free ports, picked when a command (or `values_inline`) first uses them. |
| `{{uuid}}` | The UUID of the session. |
| `{{name}}` | The alias of the session (`brave_turing`). |
| `{{commit}}` | The commit the session runs. |
| `{{last_output}}` | The last line the last command printed. |
| `{{dns_name}}` | `runtime: kubernetes`: the alias as a DNS label (`brave-turing`). |
| `{{kubernetes_namespace}}`, `{{kubernetes_release}}` | `runtime: kubernetes`: the namespace and the release of the session. |
| `{{<output variable>}}` | What a command declared (below). |

Placeholders work in `command`, the values of `environment`, `target`, the `to` of the HTTP forwards,
the hosts and ports of the TCP/UDP forwards, `warmup.urls[].url`, and the `kubernetes` options marked
above. They do not work in `host`, `working_dir` or `healthcheck.url` (which is joined to the target,
placeholders resolved).

### Output variables

A command declares variables for the commands after it, and for the options above:

- with `output_variable: container_id`, the last line it prints becomes `{{container_id}}`;
- any line it prints holding `polo[KEY=value]` sets `{{KEY}}` (colours removed first).

```yaml
commands:
  start:
    - command: docker run -d -p {{port}}:80 acme/web:{{commit}}
      output_variable: container_id                         # docker run -d prints the container id
    - command: 'echo "polo[db_url=postgres://127.0.0.1:{{port2}}/app]"'
    - command: docker run -d -p {{port2}}:5432 postgres:16 | xargs -I % echo "polo[db_id=%]"
  stop:
    - command: docker rm -f {{container_id}} {{db_id}}
      continue_on_error: true
```

The variables are the session's: they are reset when a failed session is started again.

### Secrets

`${ENV_VAR}` reads a value from Polo's environment. It works only where the configuration takes a
secret, written as the whole value:

- `global.auth.tokens[].token`, `global.auth.users[].password_hash`, `global.auth.cookie_secret`, `global.auth.oidc.client_secret`;
- `global.webhooks.github.secret`, `global.webhooks.gitlab.secret`;
- `applications[].credentials.password`.

The commands of the sessions run with Polo's environment **without** the variables those secrets name,
the ones of every application: a build runs code nobody reads (the install scripts of its
dependencies), and a token or the key of a remote would let it act as a builder or on the repository.

A command that does need one names it in its own `environment`: there `${VAR}` reads Polo's whole
environment, anywhere in the value (`URL=https://ci:${POLO_CI_TOKEN}@…`), and that command alone gets
it. A variable that is not set reads empty; `$VAR`, without braces, stays as it is. `${VAR}` is read
before the placeholders are replaced, so the value of an output variable (what a build printed) never
names a secret.

```yaml
commands:
  start:
    - command: ./deploy-preview.sh
      environment:
        - GIT_PASSWORD=${GIT_PASSWORD}   # the password of credentials, for this command only
```

Anywhere else, `${VAR}` is plain text; in a `command` the shell expands it from the command's
environment, which has those variables only when its `environment` names them.

## Changes from v1

A v1 configuration works in v2 as it is. These answers differ, on purpose:

| What | v1 | v2 | What to do |
|---|---|---|---|
| Sign-in | None: Polo is open to everybody | Polo prints a setup code in its log, and stays open until it is used: once the [first admin](#sign-in-auth) exists, it asks for a sign-in | Nothing, to stay open as before. To protect Polo, create the admin with the code. |
| `polo help`, `polo users …`, `polo hash-password` | Started the server (arguments were ignored) | Commands that manage the users | Nothing: any other arguments still start the server. |
| A relative `sessions_folder` | In the working directory (`/` under launchd) | In the executable's folder | Nothing: a folder v1 left in the working directory stays in use, with a warning, until it is moved to the executable's folder (or `sessions_folder` names it with an absolute path). |
| `${VAR}` in a command's [`environment`](#commands) | Passed as written | Polo's variable (empty when unset) | Write `$${VAR}` to pass the text `${VAR}` as before. |
| A request that is not a browser's (no `text/html` in `Accept`) to a session still starting, through its cookie or the main branch | `307` to the build page | `503` with `Retry-After` | Try again after `Retry-After`, or ask with `Accept: text/html` for the build page. Smart URLs, permalinks, forward links and subdomains still redirect. |
| A page that gets the helper | The application's `ETag`, `Last-Modified` and `Cache-Control` | Polo's `ETag` (the application's validator with the helper's version) and `Cache-Control: no-cache` (`private, no-cache` when its [roles](#who-may-do-what-roles) keep it from visitors) | Nothing: the application still answers `304` while the browser's copy carries the helper of now. Pages without the helper keep the application's headers. |
| Output variables (`polo[KEY=value]`, `output_variable`, `{{last_output}}`) | With the colour codes of the line | Without them | Nothing. |
| A fetch of the remote that fails | Reported at once | Reported after three more tries (2, 5 and 15 seconds later) | Nothing. |
| `.yaml` files | Not read | Read, when they have `global:` or `applications:` | Rename a `.yaml` file that must not load. |
| An application added to a configuration file while Polo runs | Loaded at the next restart | Loaded within 2 seconds ([Reloading](#reloading)) | Nothing. |
| A password in a remote's URL | Shown (API, manager, logs) | Masked | Move it to [`credentials`](#the-repository). |
| A `polo.yaml` (or `polo.yml`) in the application's folder of the repository | A file of the repository | Taken by the sessions over the application's options ([Repository manifest](#repository-manifest-poloyaml)), unless it is a configuration of Polo itself (`global:`, `applications:`) | Nothing, or `repository_configuration: false` to leave it out. |
| `global.max_concurrent_sessions` changed while Polo runs | Taken at the next start | Taken at once | Nothing. |

## A complete example

A shop open to everybody on its own host, with sign-in for the rest of Polo, and a private monorepo
application with previews of its feature branches.

```yaml
global:
  host: 0.0.0.0
  port: 8888                       # HTTPS is done by a proxy in front (Caddy, a load balancer)
  sessions_folder: /var/lib/polo/sessions
  max_concurrent_sessions: 12
  force_colors: true
  trusted_proxies:
    - private_ranges               # the proxy runs on this machine or in the same network
  subdomains:
    domain: preview.example.com    # feature-login.preview.example.com (wildcard DNS and certificate)
  auth:
    cookie_secret: ${POLO_COOKIE_SECRET}
    cookie_domain: example.com     # one sign-in for polo.example.com and the preview subdomains
    session_ttl: 24
    roles:
      anonymous: []                # signed in by default; the shop opens itself below
    tokens:
      - name: ci
        token: ${POLO_CI_TOKEN}
      - name: claude
        token: ${POLO_AGENT_TOKEN}
        role: builder
    oidc:
      issuer: https://accounts.google.com
      client_id: polo
      client_secret: ${POLO_OIDC_SECRET}
      redirect_url: https://polo.example.com/_polo_/auth/callback
      provider_name: Google
      allowed: ["@example.com"]
      builders: [lead@example.com, dev@example.com]
  webhooks:
    github:
      secret: ${POLO_GITHUB_WEBHOOK_SECRET}
  mcp:
    enabled: true

applications:
  # A public application on its own host
  - name: shop
    remote: https://github.com/acme/shop
    is_default: true
    default_hosts:
      - shop.example.com
    roles:
      anonymous: [use, watch]
    preserve_host: true            # the shop builds its links from the Host it gets
    headers:
      set:
        - X-Robots-Tag=noindex
    healthcheck:
      url: /healthz
      retry_interval: 2
      max_retries: 30
    startup:
      retries: 2
    recycle:
      replace: confirm             # a builder switches to the new commit when it suits them
    commands:
      start:
        - command: docker build -t acme/shop:{{commit}} .
        - command: docker run -d -p {{port}}:3000 acme/shop:{{commit}}
          output_variable: container_id
          start_healthchecking: true
      stop:
        - command: docker rm -f {{container_id}}
          continue_on_error: true
      clean:
        - command: docker image rm acme/shop:{{commit}}
          continue_on_error: true
    branches:
      - test: ^main$
        main: true
        watch: true

  # A private application of a monorepo
  - name: dashboard
    remote: https://git.example.com/acme/monorepo
    credentials:
      password: ${GIT_PASSWORD}    # only Polo's git commands get it, never the build
    paths:
      - apps/dashboard
      - packages/ui
    watch_ignore:                  # main is not built again for these alone
      - '*.md'
      - apps/dashboard/stories/
    roles:
      anonymous: []
    max_concurrent_sessions: 6
    fetch:
      interval: 120
    healthcheck:
      retry_interval: 2
    recycle:
      inactivity_timeout: 1800
    commands:
      start:
        - command: pnpm install --frozen-lockfile --ignore-scripts
          timeout: 600
        - command: pnpm --filter dashboard build
        - command: pnpm start
          working_dir: apps/dashboard
          environment:
            - NODE_ENV=production
            - PORT={{port}}
          fire_and_forget: true    # no stop command needed: Polo stops it with the session
    branches:
      - test: ^main$
        main: true
        watch: true
        recycle:
          replace: stop_first      # one database: never two sessions of main at once
      - test: ^feature/            # previews, built on demand: feature-login.preview.example.com
        recycle:
          inactivity_timeout: 900
        healthcheck:
          max_retries: 10          # the other fields stay the application's
```
