# Tech Debt Register

Known compromises, gaps and things that need reworking. One row per item; items needing real explanation get their own `TD-NNN-*.md` file.

**This is not a bug tracker.** It records things that *work* but are wrong, incomplete, or deliberately deferred, with the reasoning, so nobody re-derives it later or "fixes" something that was a conscious trade-off.

---

## How to use this register

### Adding an item

1. Take the next free `TD-NNN` number.
2. Add a row to the [register](#register) below.
3. If the item needs more than one line (a trade-off to explain, a migration path, a decision to revisit), create `docs/tech-debt/TD-NNN-<slug>.md` using [TD-001](TD-001-hardcoded-access-rules.md) as the template, and link it from the row.
4. Point to it from the code that carries the compromise (`see TD-NNN`), so whoever changes that code finds it.

### Fields

| Field | Values |
|---|---|
| **Type** | `debt` (works, built wrong) · `gap` (documented but not implemented) · `security` · `dead` (unused code) · `docs` |
| **Severity** | `high` (correctness, security, or blocks work) · `med` (real cost, deferrable) · `low` (tidiness) |
| **Status** | `open` · `planned` (has an owning task) · `accepted` (deliberate, won't fix) · `fixed` (keep the row, strike the title) |
| **Verified** | `✅` = confirmed against source by a human or agent reading the code · `📋` = reported but not independently checked: **verify before acting** |

### Closing an item

Set status to `fixed`, strike the title, add the fixing commit. **Do not delete rows**: the history of what was wrong is the point.

---

## Register

### Access and authentication

| ID | Title | Type | Sev | Status | Ver |
|---|---|---|---|---|:--:|
| [TD-001](TD-001-hardcoded-access-rules.md) | What visitors and signed-in users may do is hardcoded: no capabilities | debt | med | partly fixed (roles, 2026-10-30) | ✅ |
| TD-002 | The sign-in cookie (`Secure` flag) and the sign-in redirect read `X-Forwarded-Proto` from any client, ignoring `global.trusted_proxies` (`pkg/auth/authenticator.go`, `secure` and `requestURL`); the proxied sessions do honour it | security | low | open | ✅ |

### Applications and git

| ID | Title | Type | Sev | Status | Ver |
|---|---|---|---|---|:--:|
| TD-003 | Changing an application's `remote` in the configuration does not reach its existing clone (`<sessions>/<app>/_base` keeps fetching the old origin) until the clone is deleted or its origin set by hand (`git remote set-url origin …`) | gap | med | open | ✅ |
| TD-006 | A password left in an application's `remote` URL is still written by git into `.git/config` of `_base` and of every session folder, where the build can read it: Polo masks it everywhere it shows the remote and warns at load, pointing to `credentials` (`models/application-paths.go`, `secretInRemote`). The user's call (2026-10-27): keys go in `credentials`, whose key git never writes; Polo does not take them out of URLs by itself (it could: hand git the URL without its user info and pass that through the credential helper) | security | low | accepted | ✅ |
| TD-010 | An application removed from its configuration file, or renamed, keeps running until Polo restarts (`pkg/startup-service.go`, `reloadConfiguration` logs it once; the configuration API lists it as `removed`): nothing stops its sessions and forgets it while Polo runs. A configuration file added next to Polo is read at the next start only. Applications added to a file are loaded at once since phase 4 of the administration (2026-10-30) | gap | low | open | ✅ |
| TD-011 | An application's configuration is built twice at start, and when the watcher adds one (`ReadConfiguration` builds it, then `ApplicationBuilder.Build` again, `NewApplicationConfiguration` on the same struct): `warmup.retry_interval: -1` (none) becomes `0`, then the default `5`. The watcher's first reading (at start) sets the configuration built once, which is right. Fix: build once (`Build` taking a built configuration) | debt | low | open | ✅ |
| TD-007 | The application's own git commands in a session of an application with `paths` (`git show`/`git log -p` of a file outside them) fetch the missing contents from the remote without `credentials`, which only Polo's git commands get: with a remote that asks for a password they fail. The user's call (2026-10-27): builds do not get the key, which any script of a build (a dependency's install script) could otherwise read | gap | low | accepted | ✅ |
| TD-008 | ~~Polo's environment reaches every session command, including the variables the secrets of its configuration read~~ (`${…}` of `global.auth` tokens and cookie secret, OIDC and webhook secrets, every application's `credentials.password`): they are left out of the commands of the sessions since c08949c (2026-10-27; `session-command-execution.go`, `environment`; `GlobalConfiguration.SecretVariables`, `ApplicationConfiguration.SecretVariables`) | security | low | fixed | ✅ |
| TD-009 | ~~Removing `paths` from an application leaves `_base` and the session folders partial clones~~, whose missing contents would be fetched only when a checkout needs them (the remote must then be reachable): since c08949c (2026-10-27) `Sparse` downloads them again, whole, once (`git fetch --refetch`, git 2.36 or later; older git keeps the old behaviour) before checking every file out, and tries again at the next fetch when that fails. The clone stays a promisor of origin for the commits no ref reaches | debt | low | fixed | ✅ |
| TD-012 | A sub-application taken away (its folder gone from the branch, its template changed or removed) leaves its clone in the sessions folder (`<sessions>/<sanitized name>/_base`), and the clones Detect and the templates read (`<sessions>/.inspect/<hash of the remote>`) are never pruned: a remote no template or Detect reads any more keeps its bare clone (commits and trees). Fix: delete the application's folder once its sessions stopped (`Startup.removeApplication`), and the inspector's clones unused for a while | debt | low | open | ✅ |
| TD-013 | Sub-applications are loaded at start from the last listing of their template (`<sessions>/.inspect/templates`), so that their sessions resume before the remote answers. Without it (the file deleted, or a template whose remote changed while Polo was stopped) their alive sessions are dropped at start like those of any unknown application (`LoadSessions`), and their processes keep running unseen. Fix: keep the sessions of unknown applications aside until the templates have listed their folders once | debt | low | open | ✅ |

### Sessions and processes

| ID | Title | Type | Sev | Status | Ver |
|---|---|---|---|---|:--:|
| TD-014 | The output file of a `fire_and_forget` command is rotated by copy and truncate (`execution.FollowRotating`, `logs.rotate_size`): the process keeps its descriptor, so Polo copies what it read to `….log.1`, catches up a few times, then truncates. What the process writes between the last catch-up and the truncation (microseconds, at most one burst of a process writing all the time) is lost from the file and from the session logs. A process that reopens its stdout without `O_APPEND` keeps writing at its old offset after the truncation (a sparse file: holes of zeros). Fix: a pipe Polo reads and writes to files itself, with a helper process holding it across restarts of Polo | debt | low | accepted | ✅ |

### Review notes and the MCP server

| ID | Title | Type | Sev | Status | Ver |
|---|---|---|---|---|:--:|
| TD-004 | What an agent writes through the MCP server (replies, resolutions) is signed with the name of the token it uses (`agentName`, `pkg/mcp/tools.go`): with a person's own builder token, as on the self-hosted instance (`simone`), the agent signs as that person and only the agent tag tells them apart. Fix: a builder token of its own for the agents (`name: claude` in `global.auth.tokens`, its secret in SelfHost's `polo/.env`, then `claude mcp add` with it); Polo could also sign with the client's name (`clientInfo` of `initialize`), which the stateless server does not keep | gap | low | open | ✅ |
| TD-005 | A session still building when Polo stops is loaded again as alive and health-checked like a running one: with a fixed target (ibis on 12300) the session it was replacing answers, so it passes as started although its build was killed, and it keeps both alive (what it replaces is not saved, only for held sessions). Seen on the self-hosted instance (2026-10-21, a restart during an ibis build). Fix: give up (or rebuild) the sessions that never reached their serving step, saving the replaced UUIDs for every replacement (`pkg/startup-service.go`, `startSessions`) | debt | med | open | ✅ |

