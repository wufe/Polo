<p align="center">
    <img src="https://raw.githubusercontent.com/Wufe/Polo/main/.assets/logo.svg" width="50%" />
    <br />
    <br />
    <h1 align="center">Polo</h1>
    <p align="center">Serve your application development branches</p>
    <br />
</p>

<p align="center">
    <img src="https://raw.githubusercontent.com/Wufe/Polo/main/.assets/polo.jpg" />
    <br /><br />
</p>

[![CodeQL](https://github.com/Wufe/Polo/actions/workflows/codeql-analysis.yml/badge.svg)](https://github.com/Wufe/Polo/actions/workflows/codeql-analysis.yml)
[![Tests](https://github.com/Wufe/Polo/actions/workflows/go.yml/badge.svg)](https://github.com/Wufe/Polo/actions/workflows/go.yml)

## What is Polo  

Polo is a **git-based reverse proxy**.

Allows you to create a web server which provides the ability to serve your web application in a specific time/branch/tag in history, using git.  

You just need to specify the git commit or the branch. A new session will be created for you to navigate into.

Although it provides HTTPS support, it is not intended to be used in production.  

***

## Use cases

It can be used for serving your staging / QA environment.  

Instead of having one application on a single host, you can let the user select which git branch to serve.  

Polo will then start the application and provide a reverse proxy feature for navigation.

***

## Getting started

- Download Polo from the release page  

- Create one or more configuration files for your application and place them next to the application executable  
    There's a minimal example configuration file called [testserver.yml](./testserver.yml) which contains instructions to start a little demo project.

- Start Polo from command line

More info about the installation process and the configuration file in [the documentation](https://polo.bembi.dev).

***

## Configuration

You must provide at least one yaml configuration file describing your application remote and how to build and run it.  
The configuration file must be put next to the Polo executable file.  
You can find an example of a configuration file with all the options in the folder *examples*.  
Every option, with its type and default, is in [the configuration reference](docs/configuration.md).  

***

## Monorepos and private remotes

`paths` gives the sessions of an application only some folders of its repository (plus the files at
its root, which builds need): only their contents are downloaded, and a watched branch is rebuilt only
for the commits that change something there. `credentials` signs Polo's own git commands in to a
remote that asks for a password (an [ibis](https://ibis.bminds.io) git server takes an API key), so
that the remote's URL holds no secret:

```yaml
applications:
  - name: web
    remote: https://ibis.example.com/git/Projects/monorepo
    credentials:
      password: ${IBIS_GIT_KEY}   # from Polo's environment; never given to the build
    paths:
      - apps/web
      - packages/ui
```

***

## Signing in

Polo is open to everybody until it has an admin, as it always was. Meanwhile it prints a setup code in
its log when it starts (and writes it in the file `setup-code`, next to `polo.db`):

```
INFO  No admin yet: create one at http://127.0.0.1:8888/_polo_/auth/setup with the code 7KQ2-M9XD-4TPH
```

Whoever has the code creates the first admin there, with a name and a password. From then on Polo asks
for a sign-in: the users of Polo with their name and password, CI with tokens, people with an identity
provider (OIDC). Admins manage the applications, Polo's own options and the users at `/_polo_/admin`, and everybody changes their own password at
`/_polo_/account`. A lost password is reset on the machine Polo runs on: `polo users reset-password
<name>` (`polo users add <name> --role admin` adds an admin). See [Sign-in](docs/configuration.md#sign-in-auth).

***

## Who may do what

Once somebody signs in to Polo, each request has a role: `anonymous` (who did not sign in), `viewer`,
`builder` or `admin`. What a role may do is set per application (and per branch), as capabilities: `use`
its sessions, `watch` them start, get the `helper`, read its `logs`, `build` (start, stop, switch,
fetch), and read, write, answer, resolve or delete the review notes. Visitors may nothing unless a role
says so; admins may everything:

```yaml
global:
  auth:
    roles:
      anonymous: [use, watch]  # the applications are open to visitors...
applications:
  - name: docs
    roles:
      anonymous: []            # ...but this one
```

See [Who may do what](docs/configuration.md#who-may-do-what-roles).

***

## Review notes and coding agents

On the page of a session, the helper's **Review** (or Alt+Shift+R, ⌥⇧R on a Mac) lets builders click any element and leave a note on it.
A note keeps the element (a CSS selector, its DOM path, text and HTML, and the React, Vue or Svelte
components when the page exposes them), the page, and the application, branch and commit it was written on.
Paste images in a note or a reply (a screenshot, a mockup; six at most, the text is optional then): the helper
compresses them (WebP, 2560 pixels on the long side, about a megabyte), Polo keeps them with the note in
`polo.db` and shows them to whoever may read its notes (`GET /_polo_/api/notes/:id/images/:image`).

With `global.mcp.enabled: true`, Polo serves an MCP server at `/_polo_/mcp` for coding agents
(`list_notes`, `get_note`, `reply_to_note`, `resolve_note`; `get_note` hands over the images too). Make it an **API key** in your account page
(`/_polo_/account`): it acts as you, restricted to the capabilities you give it (`read_notes`,
`reply_notes`, `resolve_notes` for Claude Code). The page shows your keys again when you ask, what any MCP
client needs (endpoint, transport, header, tools), the JSON of `.mcp.json` and the command:

```sh
claude mcp add --transport http polo https://polo.example.com/_polo_/mcp --header "Authorization: Bearer polo_…"
```

Ask the agent to work on the notes: it commits the changes, Polo rebuilds the watched branch and
replaces its session, and the agent resolves the notes it addressed. Polo keeps an open note for a
year after its last change, a resolved one for 180 days.

***

## State diagram

This diagram represents the states walked since the request of a session to its destruction.

[![](https://mermaid.ink/svg/eyJjb2RlIjoic3RhdGVEaWFncmFtLXYyXG4gICAgcmV0cnk6IFJldHJ5IGxvZ2ljXG4gICAgbm90ZSByaWdodCBvZiByZXRyeVxuICAgICAgICBUaGVyZSdzIGFsd2F5cyBhIGxpbWl0XG4gICAgICAgIGZvciByZXRyaWVzIGNvdW50XG4gICAgZW5kIG5vdGVcblxuICAgIFsqXSAtLT4gYnVpbGQ6IFVzZXIgcmVxdWVzdGVkIGEgc2Vzc2lvblxuICAgIHN0YXRlIGJ1aWxkIHtcbiAgICAgICAgWypdIC0tPiB2YWxpZGF0ZV9yZXF1ZXN0XG4gICAgICAgIHZhbGlkYXRlX3JlcXVlc3QgLS0-IHByb3Zpc2lvbl9mb2xkZXJzXG4gICAgICAgIHByb3Zpc2lvbl9mb2xkZXJzIC0tPiBnaXRfY2hlY2tvdXRcbiAgICAgICAgZ2l0X2NoZWNrb3V0IC0tPiBleGVjdXRlX2NvbW1hbmRzXG4gICAgICAgIGV4ZWN1dGVfY29tbWFuZHMgLS0-IHdhcm11cFxuICAgICAgICB3YXJtdXAgLS0-IFsqXVxuICAgIH1cbiAgICBidWlsZCAtLT4gaGVhbHRoY2hlY2sgOiBzdWNjZWVkZWRcbiAgICBcbiAgICBmYWlsOiBGYWlsIHJlYXNvblxuICAgIG5vdGUgcmlnaHQgb2YgZmFpbFxuICAgICAgICBDb21tYW5kIGZhaWx1cmUgL1xuICAgICAgICB0aW1lb3V0IHJlYWNoZWRcbiAgICBlbmQgbm90ZVxuXG4gICAgaGVhbHRoY2hlY2sgLS0-IHN0YXJ0IDogc3VjY2VlZGVkXG4gICAgaGVhbHRoY2hlY2sgLS0-IGJ1aWxkIDogZmFpbGVkIChyZXRyeSlcbiAgICBoZWFsdGhjaGVjayAtLT4gZGVzdHJveSA6IGZhaWxlZFxuXG5cbiAgICBidWlsZCAtLT4gYnVpbGQgOiBmYWlsZWQgKHJldHJ5KVxuICAgIGJ1aWxkIC0tPiBjbGVhbiA6IGZhaWxlZFxuXG4gICAgc3RhcnQgLS0-IHJ1bm5pbmdcbiAgICBub3RlIGxlZnQgb2Ygc3RhcnRcbiAgICAgICAgSGVyZSB0aGUgc2Vzc2lvbiBtYXggYWdlXG4gICAgICAgIHN0YXJ0cyB0byBkZWNyZW1lbnRcbiAgICBlbmQgbm90ZVxuXG4gICAgcnVubmluZyAtLT4gZGVzdHJveSA6IHJlcXVlc3RlZCBraWxsXG5cbiAgICBkZXN0cm95IC0tPiBjbGVhbiA6IGZhaWxlZFxuICAgIGRlc3Ryb3kgLS0-IGNsZWFuIDogc3VjY2VlZGVkXG5cbiAgICBjbGVhbiAtLT4gYnVpbGQgOiBzdGFydHVwIHJldHJ5XG5cbiAgICBjbGVhbiAtLT4gWypdIiwibWVybWFpZCI6eyJ0aGVtZSI6ImJhc2UiLCJ0aGVtZVZhcmlhYmxlcyI6eyJiYWNrZ3JvdW5kIjoiI2Y5ZmFmYiIsInByaW1hcnlDb2xvciI6InRyYW5zcGFyZW50IiwicHJpbWFyeUJvcmRlckNvbG9yIjoiI0NDRCIsInNlY29uZGFyeUNvbG9yIjoiIzAwMCIsImxpbmVDb2xvciI6IiM0NjgyQjQiLCJtYWluQmtnIjoiI2Q4ZGVlOSIsInByaW1hcnlUZXh0Q29sb3IiOiIjMmUzNDQwIiwic2Vjb25kYXJ5VGV4dENvbG9yIjoiIzk5OSIsInRlcnRpYXJ5VGV4dENvbG9yIjoiIzQ3ODJiNCIsIm5vdGVCa2dDb2xvciI6IiM0NjgyQjQiLCJub3RlVGV4dENvbG9yIjoiI2VjZWZmNCIsImZvbnRTaXplIjoiMTRweCIsImZvbnRGYW1pbHkiOiJhcmlhbCJ9LCJ0aGVtZUNTUyI6InJlY3QuaW5uZXIge3k6IDQwO30gLmNsdXN0ZXItbGFiZWw-Zm9yZWlnbk9iamVjdCB7IGhlaWdodDogMzA7IH0gLmNsdXN0ZXItbGFiZWwgLm5vZGVMYWJlbCB7IGxpbmUtaGVpZ2h0OiAzMHB4OyB9IC5ub2RlLnN0YXRlZGlhZ3JhbS1ub3RlID4gcmVjdCB7IHJ4OiA1cHg7IHJ5OiA1cHg7IH0gLm5vZGUuc3RhdGVkaWFncmFtLW5vdGUgLm5vZGVMYWJlbCB7IGZvbnQtc2l6ZTogMTRweDt9In0sInVwZGF0ZUVkaXRvciI6ZmFsc2V9)](https://mermaid-js.github.io/mermaid-live-editor/#/edit/eyJjb2RlIjoic3RhdGVEaWFncmFtLXYyXG4gICAgcmV0cnk6IFJldHJ5IGxvZ2ljXG4gICAgbm90ZSByaWdodCBvZiByZXRyeVxuICAgICAgICBUaGVyZSdzIGFsd2F5cyBhIGxpbWl0XG4gICAgICAgIGZvciByZXRyaWVzIGNvdW50XG4gICAgZW5kIG5vdGVcblxuICAgIFsqXSAtLT4gYnVpbGQ6IFVzZXIgcmVxdWVzdGVkIGEgc2Vzc2lvblxuICAgIHN0YXRlIGJ1aWxkIHtcbiAgICAgICAgWypdIC0tPiB2YWxpZGF0ZV9yZXF1ZXN0XG4gICAgICAgIHZhbGlkYXRlX3JlcXVlc3QgLS0-IHByb3Zpc2lvbl9mb2xkZXJzXG4gICAgICAgIHByb3Zpc2lvbl9mb2xkZXJzIC0tPiBnaXRfY2hlY2tvdXRcbiAgICAgICAgZ2l0X2NoZWNrb3V0IC0tPiBleGVjdXRlX2NvbW1hbmRzXG4gICAgICAgIGV4ZWN1dGVfY29tbWFuZHMgLS0-IHdhcm11cFxuICAgICAgICB3YXJtdXAgLS0-IFsqXVxuICAgIH1cbiAgICBidWlsZCAtLT4gaGVhbHRoY2hlY2sgOiBzdWNjZWVkZWRcbiAgICBcbiAgICBmYWlsOiBGYWlsIHJlYXNvblxuICAgIG5vdGUgcmlnaHQgb2YgZmFpbFxuICAgICAgICBDb21tYW5kIGZhaWx1cmUgL1xuICAgICAgICB0aW1lb3V0IHJlYWNoZWRcbiAgICBlbmQgbm90ZVxuXG4gICAgaGVhbHRoY2hlY2sgLS0-IHN0YXJ0IDogc3VjY2VlZGVkXG4gICAgaGVhbHRoY2hlY2sgLS0-IGJ1aWxkIDogZmFpbGVkIChyZXRyeSlcbiAgICBoZWFsdGhjaGVjayAtLT4gZGVzdHJveSA6IGZhaWxlZFxuXG5cbiAgICBidWlsZCAtLT4gYnVpbGQgOiBmYWlsZWQgKHJldHJ5KVxuICAgIGJ1aWxkIC0tPiBjbGVhbiA6IGZhaWxlZFxuXG4gICAgc3RhcnQgLS0-IHJ1bm5pbmdcbiAgICBub3RlIGxlZnQgb2Ygc3RhcnRcbiAgICAgICAgSGVyZSB0aGUgc2Vzc2lvbiBtYXggYWdlXG4gICAgICAgIHN0YXJ0cyB0byBkZWNyZW1lbnRcbiAgICBlbmQgbm90ZVxuXG4gICAgcnVubmluZyAtLT4gZGVzdHJveSA6IHJlcXVlc3RlZCBraWxsXG5cbiAgICBkZXN0cm95IC0tPiBjbGVhbiA6IGZhaWxlZFxuICAgIGRlc3Ryb3kgLS0-IGNsZWFuIDogc3VjY2VlZGVkXG5cbiAgICBjbGVhbiAtLT4gYnVpbGQgOiBzdGFydHVwIHJldHJ5XG5cbiAgICBjbGVhbiAtLT4gWypdIiwibWVybWFpZCI6eyJ0aGVtZSI6ImJhc2UiLCJ0aGVtZVZhcmlhYmxlcyI6eyJiYWNrZ3JvdW5kIjoiI2Y5ZmFmYiIsInByaW1hcnlDb2xvciI6InRyYW5zcGFyZW50IiwicHJpbWFyeUJvcmRlckNvbG9yIjoiI0NDRCIsInNlY29uZGFyeUNvbG9yIjoiIzAwMCIsImxpbmVDb2xvciI6IiM0NjgyQjQiLCJtYWluQmtnIjoiI2Q4ZGVlOSIsInByaW1hcnlUZXh0Q29sb3IiOiIjMmUzNDQwIiwic2Vjb25kYXJ5VGV4dENvbG9yIjoiIzk5OSIsInRlcnRpYXJ5VGV4dENvbG9yIjoiIzQ3ODJiNCIsIm5vdGVCa2dDb2xvciI6IiM0NjgyQjQiLCJub3RlVGV4dENvbG9yIjoiI2VjZWZmNCIsImZvbnRTaXplIjoiMTRweCIsImZvbnRGYW1pbHkiOiJhcmlhbCJ9LCJ0aGVtZUNTUyI6InJlY3QuaW5uZXIge3k6IDQwO30gLmNsdXN0ZXItbGFiZWw-Zm9yZWlnbk9iamVjdCB7IGhlaWdodDogMzA7IH0gLmNsdXN0ZXItbGFiZWwgLm5vZGVMYWJlbCB7IGxpbmUtaGVpZ2h0OiAzMHB4OyB9IC5ub2RlLnN0YXRlZGlhZ3JhbS1ub3RlID4gcmVjdCB7IHJ4OiA1cHg7IHJ5OiA1cHg7IH0gLm5vZGUuc3RhdGVkaWFncmFtLW5vdGUgLm5vZGVMYWJlbCB7IGZvbnQtc2l6ZTogMTRweDt9In0sInVwZGF0ZUVkaXRvciI6ZmFsc2V9)

***

## Known issues / missing features
- Add support to command concatenations (; and &&)
- Admin interface with  
    - Control over manual trigger of fetch in a git application folder  
    - Application configuration CRUD UI
