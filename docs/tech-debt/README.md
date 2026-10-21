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
| [TD-001](TD-001-hardcoded-access-rules.md) | What visitors and signed-in users may do is hardcoded: no capabilities | debt | med | open | ✅ |
| TD-002 | The sign-in cookie (`Secure` flag) and the sign-in redirect read `X-Forwarded-Proto` from any client, ignoring `global.trusted_proxies` (`pkg/auth/authenticator.go`, `secure` and `requestURL`); the proxied sessions do honour it | security | low | open | ✅ |

### Applications and git

| ID | Title | Type | Sev | Status | Ver |
|---|---|---|---|---|:--:|
| TD-003 | Changing an application's `remote` in the configuration does not reach its existing clone (`<sessions>/<app>/_base` keeps fetching the old origin) until the clone is deleted or its origin set by hand (`git remote set-url origin …`) | gap | med | open | ✅ |

### Review notes and the MCP server

| ID | Title | Type | Sev | Status | Ver |
|---|---|---|---|---|:--:|
| TD-004 | What an agent writes through the MCP server (replies, resolutions) is signed with the name of the token it uses (`agentName`, `pkg/mcp/tools.go`): with a person's own builder token, as on the self-hosted instance (`simone`), the agent signs as that person and only the agent tag tells them apart. Fix: a builder token of its own for the agents (`name: claude` in `global.auth.tokens`, its secret in SelfHost's `polo/.env`, then `claude mcp add` with it); Polo could also sign with the client's name (`clientInfo` of `initialize`), which the stateless server does not keep | gap | low | open | ✅ |
| TD-005 | A session still building when Polo stops is loaded again as alive and health-checked like a running one: with a fixed target (ibis on 12300) the session it was replacing answers, so it passes as started although its build was killed, and it keeps both alive (what it replaces is not saved, only for held sessions). Seen on the self-hosted instance (2026-10-21, a restart during an ibis build). Fix: give up (or rebuild) the sessions that never reached their serving step, saving the replaced UUIDs for every replacement (`pkg/startup-service.go`, `startSessions`) | debt | med | open | ✅ |

