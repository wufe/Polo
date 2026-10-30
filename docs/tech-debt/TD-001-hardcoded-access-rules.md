# TD-001 — What visitors and signed-in users may do is hardcoded: no capabilities

| | |
|---|---|
| **Type** | debt |
| **Severity** | med |
| **Status** | `partly fixed` 2026-10-30 — roles and per-application capabilities (`pkg/auth/capabilities.go`, `roles` in the configuration); left: the manager per application, the session JSON |
| **Verified** | ✅ written with the code, 2026-10-21 |
| **Decided** | 2026-10-21 (Simone): hardcode the rules for now, capabilities later |
| **Affects** | `global.auth`, the build page, the helper |

---

**2026-10-30, later:** `public_sessions`, `public_helper` and `access` are gone (they came with the
sign-in on v2 and were never released; `roles.anonymous` says all of it). The setup's "Keep the
applications public" is now the default of `anonymous`, `use` and `watch`, until `roles` say otherwise.
The text below keeps their names as they were.

**2026-10-30:** the rules below are now the **defaults** of configurable roles: `roles` per application,
per branch rule and in `global.auth` give `anonymous`, `viewer` and `builder` capabilities (`use`, `watch`,
`helper`, `logs`, `build`, `read_notes`, `write_notes`, `reply_notes`, `resolve_notes`, `delete_notes`);
every check is `auth.Can`. Still hardcoded: the manager (status, events, graphs) is for every signed-in
role, whatever its capabilities per application (trade-off 2 below stands), and visitors cannot write
notes (they are signed).

## What we're doing

Polo knows three kinds of requester, and what each may do is written in the code, not configured:

| Who | How | May |
|---|---|---|
| **everybody** | no users, `global.auth` off | everything (a builder), as Polo always was |
| **admin** | a user (of `polo.db` or `global.auth.users`), a token with `role: admin` | what builders may, and manage the users (`/_polo_/admin`, `CanAdminister`) |
| **builder** / **viewer** | a user, a token (`role`), or OIDC (`builders` list) | builders create and delete sessions, viewers look; both open the manager and the API |
| **visitor** | did not sign in | use the public applications, and watch a session of those start (below) |

Which applications are public is configured (2026-10-28): an application's (or a branch's) `access`,
`signed_in` or `public`, else `auth.public_sessions`. The router decides once it knows the
application a request goes to (`pkg/http/routing/access.go`); the visitors' build pages and their API
ask the same of the session (`visitors.go`, the lookup of `pkg/app.go`). What a visitor may do with a
public application is still the hardcoded list below.

A visitor, of a public application:

- gets the applications, **without the helper** (`pkg/http/routing/routing-handler.go`, `buildSessionEnhancerProxy`),
  unless `public_helper: true`: then the helper too, and what it uses: the status of its session,
  `DELETE …/track` to leave it, and its "View logs" (the session and its build logs **while it runs**);
  the manager still needs a sign-in;
- may open the session pages (`/_polo_/session/...`: the page itself holds no data);
- may read, through the API, the session, its health check and its logs **while it is starting, degraded
  or failed to start**, and the failure (`/_polo_/api/failed/:uuid`, `/logs`) of a session that failed;
- reads **the build logs only**, never the application's: the lines of the commands left running it
  (`fire_and_forget`: their command line, whose arguments may be secrets, and their output) are left
  out (`Log.Application`, `models.WithoutApplicationLogs`); anybody signed in reads them all. Polo's own
  lines stay (the health check, "Running in the background (pid N)", "Session available"): the build
  page reads its phases from them;
- may track (`POST .../track`) a session that is alive: the same as visiting it;
- when nothing serves the request: is sent to the failure page when the last session of the main
  branch of the default application (the one whose `default_hosts` lists the host, when one does)
  failed to start, and otherwise gets a page that waits for the
  application (503, it reloads itself), never the manager (`serveNowhere` in the routing handler);
- gets the sign-in page for everything else: the manager, the status, the events, the graph, every action,
  and the review notes: with `public_helper` the helper shows them no Review (they go to a coding agent,
  so nobody anonymous may write one).

The review notes (`pkg/http/rest/notes.go`, and the MCP server `pkg/mcp`): viewers read them, builders
write, answer, resolve and delete them (any note, not only their own).

A session waiting for a confirmation (`recycle.replace: confirm`): only builders switch to it; visitors
never learn of it (the status of their session hides `pendingReplacement`), and the helper of viewers
does not show it.

The server side decides in `pkg/auth`, the handlers ask it:

- `visitors.go`: which requests visitors may send at all (the middleware), with the session lookup
  from `pkg/app.go`;
- `permissions.go`: what the sender of a request may do once let through: `CanBuild` (the actions,
  the notes, and starting sessions by URL or subdomain), `CanReadApplicationLogs` (the two log endpoints of
  `pkg/http/rest/rest-handler.go`, `readableLogs`);
- still decided in place, by `auth.FromRequest(r) == nil` ("a visitor"): the helper injection and the
  waiting page (`pkg/http/routing/routing-handler.go`, `buildSessionEnhancerProxy`, `serveNowhere`),
  the `pendingReplacement` hidden from visitors (`getSessionStatus`), and who signs the notes and the
  MCP tools (`pkg/http/rest/notes.go`, `pkg/mcp/server.go`). They move to `permissions.go` with the
  capabilities.

The client mirrors it: `client/common/state/me.ts` (`useVisitor`: `/_polo_/auth/me` answers 401),
`client/common/api/common.ts` (no sign-in redirect on the session pages), and the build page
(`client/manager/src/components/build/build-page.tsx`: no actions, no branch history, no acknowledgement,
logs until the session started, and the application once the API says no).

## Why it is debt

- **Nothing is configurable.** Another use (a team where viewers may build previews, a public demo
  that shows its runtime logs, a client who may see one application only) means changing the code.
- **The rules are in two places.** The client guesses "visitor" from a 401 and hides what the server
  would refuse; nothing keeps the two in step.
- **Known trade-offs of the current rules**:
  1. ~~While a session is *degraded* (it ran, then stopped answering) visitors read its whole log, its
     runtime output included (up to 10,000 lines), not only its start.~~ Fixed 2026-10-22: visitors
     read the build logs only, degraded, failed or (`public_helper`) running. What a build command
     prints is still theirs to read: a build that echoes a secret shows it to them.
  2. The session JSON that visitors read includes its variables, its folder and the commit author's
     e-mail. Signed-in users get the same JSON in the helper.
  3. A visitor may follow the start of any session whose UUID they know, of any application and branch,
     not only of the main branch of the default application.
  4. ~~Before the first session exists (Polo just started, first fetch not done), visitors land on the
     sign-in page instead of a "starting" page.~~ Fixed 2026-10-21: they get the waiting page, and
     watched branches start as soon as their application is ready (no longer one `fetch.interval` later).
  5. The event stream is closed to visitors: their build page polls (logs every second, the session
     every two).
  6. Any builder may delete or resolve any review note, and an agent resolves them as the builder whose
     token it uses.

## What capabilities should look like

- **Subjects**: anonymous visitors, the users (of `polo.db`, 2026-10-30: the admin page manages them, so
  their capabilities can be set there too), tokens, OIDC users and groups.
- **Resources**: Polo itself (manager, status, events), applications, branch patterns, sessions.
- **Actions**, finer than builder/viewer: use a session, watch a start (build page, start logs, health
  check), read runtime logs, see the manager and the status, create or delete sessions, fetch,
  acknowledge failures, see the configuration.
- **Configured in YAML** under `global.auth`, with today's behaviour as the defaults (so configurations
  keep working), for example:

  ```yaml
  auth:
    public_sessions: true          # becomes: anonymous gets [use_sessions, watch_starts]
    capabilities:
      anonymous: [use_sessions, watch_starts]
      viewer:    [use_sessions, watch_starts, read_logs, see_manager]
      builder:   [all]
  ```
- **One place decides** (a policy in `pkg/auth` that the middleware, the routing handler and the REST
  handlers ask), and `GET /_polo_/auth/me` returns the capabilities, so the client shows what the server
  allows instead of guessing.

## When to revisit

Before `v2.0.0-beta.1`, or the first time someone needs a different set of permissions than the ones above.
