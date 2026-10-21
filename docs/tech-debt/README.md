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

