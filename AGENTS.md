# Pocket

Pocket is a native desktop client of a Pi Pocket server and its
pi-pocket-team modules, in Go on NSGo and frostui's workspaceui kit, for an owner
who runs a team of agents and wants one window for what waits on them and
what is in motion. Start at [docs/design/pocket.md](docs/design/pocket.md),
then [docs/README.md](docs/README.md).

This file (`AGENTS.md`) is the CANONICAL agent instructions — `CLAUDE.md`,
`GEMINI.md`, `.cursorrules`, and `.github/copilot-instructions.md` are symlinks
to it, and `.claude/skills` symlinks to `.agents/skills/`
([ADR-0002](docs/adr/0002-agent-portable-instruction-surface.md)). Edit only
the canonical paths; keep content tool-agnostic.

## Build, test, run

- `mise install` — installs Go from go.mod's `go` line (the only Go pin),
  and golangci-lint and Node from `mise.toml`'s pins. `mise.lock` records the
  resolved versions and checksums of all three.
- `make test` — every test, headless (`env -u DISPLAY -u WAYLAND_DISPLAY`,
  `CGO_ENABLED=0`): the root module's, then the app's (`make nsgo-test`), which
  `nsgotest` drives with no display and no text libraries.
- `make verify` — the gate that leaves `git status` unchanged: `go mod tidy
  -diff` and `go vet` of both modules, the gofmt check, the pinned
  golangci-lint (as linux, darwin and windows, in both modules), the template
  gate (`scripts/check-template.mjs` and `test/*.test.mjs`), then `make test`.
- `make check` — `make fmt`, then `make verify`. `make ci` — what CI runs:
  `make verify`, the corrections check against `BASE`
  (`make ci BASE=origin/main`), `make race` and `make cross`.
- `make run` starts the app with NSGo's dev tool (`go tool nsgo dev` in
  `cmd/pocket-nsgo`); `make build` builds its executable into `build/pocket`;
  `make app` packages it with its installers (`go tool nsgo build`, into
  `build/nsgo`).
- `make install` (Linux only) packages the app for this machine, then installs
  it for the user: the app (the executable `Pocket` with the terminal's
  `libghostty-vt.so`) in `$(PREFIX)/lib/pocket` (`PREFIX` defaults to
  `~/.local`), a link to it in `$(PREFIX)/bin`, and in `$XDG_DATA_HOME` the
  hicolor icon and the desktop entry, each named after `nsgo.yaml`'s `id`,
  which is the window's app ID (`StartupWMClass`). `make uninstall` removes
  those files.
- `make snapshot` (`make nsgo-pictures`) takes the window's pictures again in a
  real Linux window under Xvfb, into `cmd/pocket-nsgo/comparison/linux`;
  `make live` runs the live tests against real servers there (README).

## Skills (follow these for common tasks)

Step-by-step procedures live in [.agents/skills/](.agents/skills/); follow
them rather than improvising, whichever agent you are. Start a new one from
`.agents/skills/TEMPLATE/SKILL.md`.

- *(none yet — add the first one when a procedure repeats)*

## Code conventions (live — the code exists)

- **Layout.** `cmd/pocket-nsgo` is the app, a module of its own on NSGo and
  frostui's `workspaceui` kit, package `main`
  ([ADR-0012](docs/adr/0012-port-the-window-to-nsgo-on-the-shared-kit.md),
  [ADR-0013](docs/adr/0013-make-the-nsgo-client-the-only-client.md)):
  `main.go` (the platform: settings file, keyring, notifications, badge,
  file pickers), `github_auth.go` (the GitHub App's sign-in over the keyring),
  `webview_nsgo.go` (the artifact web view: `core.WebView`, its cookie and its
  link rules), `react.go` (how state reaches views), `root.go` (the window,
  toasts, confirmations), `shell.go` (the kit's shell: navigation, header,
  content), `window.go` (commands, keys, palette, dialogs, the right panel,
  Activity), `look.go` (the parts every place draws with), `activity.go`
  (Activity's log); `app.go` (state, events), `derived.go` (cached Inbox,
  session states and thread matches), `conn.go` (the link), `sidebar.go`,
  `inbox.go`, `core_memory.go` (Pi Pocket lessons), `motion_page.go` (In
  motion), `motion.go` (Shift board, Numbers), `board_actions.go`, `meter.go`, `agent_cost.go`,
  `numbers.go`, `merge.go` and `merge_journal.go` (Approve + merge and
  Settings > GitHub), `desk.go`, `desk_actions.go`, `desk_extras.go`,
  `desk_refs.go`, `desk_files.go`, `plans.go`, `new_plan.go`,
  `transcript.go`, `entry_actions.go` (resend, fork from a reply, entries in
  full, images, Try now), `session_tools.go`, `session_files.go`,
  `session_owner.go` (trust, instructions, goal, budget, dismissing a failed
  subagent), `new_session.go`, `composer.go`, `extension_commands.go`,
  `subagents_pin.go`, `attachments.go`, `upload_file_*.go`, `pages.go` (the
  right panel and agent pages), `session_details.go`, `running.go`,
  `background.go`, `schedules.go`, `browser_watch.go` and `browser_drive.go`
  (watching and driving Pi's browser), `notify.go`, `settings.go`,
  `server_settings.go`, `spend.go`, `terminals.go`, `terminal_replay.go`,
  `artifacts.go`, `webnav.go`, `webpane.go`, `wiki.go`, `teampage.go`,
  `signin.go`, `refs.go`, `timezone.go`. `internal/pocket` is the server's
  client and holds no UI: `client.go`, `api.go`, `desk.go`, `extras.go`,
  `shift.go`, `memory.go`, `owner.go` (a session's and the server's owner
  routes), `browser.go`, `running.go`, `attachments.go`, `files.go`,
  `plans.go`, `types.go`, `terminal.go`, `stream.go` and `sse.go` (the event
  stream), `view.go` (`View.Apply`, the port of the web app's `mergeView`).
  `internal/config` holds settings and credentials (`github.go`: the owner's
  GitHub App sign-in, 1 keyring entry and no file; `signin_lock*.go`: the
  operating-system lock that keeps 1 Pocket on that sign-in);
  `internal/github` is the GitHub client that approves and merges a PR as the
  owner (ADR-0008, ADR-0010): its reads, gates, intent check and `Act`, the
  App's device-flow sign-in (`app.go`) and the leases and refresh of its token
  (`tokensource.go`), with no UI.
- **State and views** (`cmd/pocket-nsgo/react.go`). `App` is plain state on
  NSGo's engine goroutine. A change calls `a.changed()`; a press handler is
  `a.on(fn)`; a goroutine hands back with `a.post` (or `a.request`). A region
  that follows the state is `derive(a, cx, fn, draw)` over a plain value (no
  pointers into `App`, no funcs), so it builds again only when that value
  changes; a single text or flag is `a.textOf` / `follow`. A text field never
  sits in a region that builds again on unrelated changes: its text is a
  `*core.Signal[string]` the state keeps. A list derives its shape alone
  (which rows, in which order) and each row derives its own value, so an
  event about one row draws that row and keeps the others, and what is open
  in them (menus, hover cards); a page computes its data once for a change
  in a memo its regions share (`drawn`), and builds a popup's content when
  it opens. The navigation (`cmd/pocket-nsgo/shell.go`) and In motion
  (`cmd/pocket-nsgo/motion_page.go`) are the pattern.
- **The look.** No color, text size, corner or padding number in a view: the
  kit's parts and tokens, NSGo's `ui` controls by the kit's control map
  (frostui's `docs/specs/workspaceui.md`), and `look.go`'s parts. A fill takes
  a ground color (`Inset`, `Surface`), never a text color such as `Code`.
- **GitHub token leases.** A GitHub job takes 1 lease of the App token at
  its start (`a.gh.api(ctx, owner)`) and calls its release with `defer`;
  it never takes a second one. A refresh waits until every lease ends, so
  a job that holds 2 leases, or never releases 1, stops every refresh.
- **UI thread.** `App` and everything in it belong to the UI thread. Work
  that waits on the network runs on a goroutine and hands its result back
  with `a.request(what, fn, done)` (or `a.requestWithin` for a slow route),
  which posts `done` to the UI thread and logs failures to Activity. It drops
  answers from a previous sign-in and signs out on a route 401, without
  calling the old completion. Stream retries keep the authenticated client.
  Work that waits on the person (a file picker, a save dialog) runs through
  `a.choose`, never inside a request: it has no deadline, a sign-out cancels
  it, and the network work around it keeps its own deadline. Never
  touch `App` from a goroutine. A callback that fires while a view is built
  (a Markdown `OnLink`, a key handler) and navigates (`goPlace`, `open`) runs
  through `a.post`, after the frame: navigating mid-build clears state the
  build still reads (`linkClicked`).
- **Derived data.** Server events and request completions invalidate the Inbox,
  state and thread-match caches. A new direct mutation of their sources must
  call `invalidateDerived`; `setSessions` and `markSeen` already do. A local
  change to one session goes through `updateSession` (a new copy of the list),
  never a write into the server's snapshot, and a failed write puts it back. Cache
  pointers belong to the current source snapshots, never to a previous sign-in.
  The transcript's rows are built again only when the view's `Rev`, its entries
  or its order change: a live-only update refreshes each folded call's slot and
  approval and the live row in place, and keeps the search cache over the rows
  (`cmd/pocket-nsgo/transcript.go`).
- **Protocol.** Speak the web app's protocol: a bearer token (never a cookie
  too), `X-Pocket: 1` on every request, `p=5` on the stream
  ([ADR-0004](docs/adr/0004-build-a-native-client-of-pi-pockets-own-api.md)).
  Check a route or field against the server's source (Pi Pocket's
  `src/server/http/`, `projection.ts`, `room.ts`; pi-pocket-team's `team.ts`,
  `desk.ts`) before relying on it. `pocket.Decode` and `Client.Drift` keep the
  rest of an answer when one field has an unexpected shape: never make such a
  field fatal.
- **Sign-in.** Mask the link field. Require confirmation before sending a
  credential over public HTTP; only localhost and literal loopback/private
  addresses bypass that warning. Never resolve DNS to waive it.
- **Desk asks.** Keep a thread's asks in server filing order. Drafts and
  notification identity use `askKey` (id and generation), so reopening a
  plan ask never reuses an earlier answer draft.
- **Notifications** go through `deliver` in `cmd/pocket-nsgo/notify.go`, never
  straight to `Options.Notify`
  ([ADR-0006](docs/adr/0006-filter-notifications-in-the-client.md)).
- **Keys a terminal needs.** A command whose Ctrl key a shell uses (history,
  clear, cursor movement, tmux's prefix, readline's Alt keys) goes in `shellKeys`
  (`cmd/pocket-nsgo/window.go`), which stands it aside while a terminal has
  the focus, except on macOS, where it is a ⌘ key. What a shell prints never
  reaches the desktop: the terminal drops the OSC sequences of a directory,
  the clipboard and notifications, and opens only web and mail links.
- **Terminal replay.** Set `TermConn.Replay` before giving a connection to
  the emulator. Render history through the isolated reply sink; never forward
  raw history or use a timing flag to suppress asynchronously queued replies
  ([ADR-0007](docs/adr/0007-render-terminal-history-before-attaching.md)).
- **Dependencies across repositories.** Merge the dependency PR first, then pin a
  release or commit reachable from its default branch before merging this app.
  An open dependency PR may be used for testing, never as the final merge pin.
- **Every platform.** The app builds with `CGO_ENABLED=0` for darwin, linux
  and windows (`make cross`). Write keys for people with `keys()` and
  `keyName()` (⌘ and ⌥ on macOS); bind them as NSGo's `mod+` keys, which are
  ⌘ there and Ctrl elsewhere, as commands of `window.go` (the shell's in the
  shell, the zoom's and Quit's at the window's root).
- **Look at views.** Tests start the window headless on `nsgotest` with
  `harness_test.go` (`startWindow`, `startTeam`, a desktop idiom); name a test
  helper with its area's prefix, and let a fake server answer the reads it
  does not test (404). `make snapshot` takes the window's pictures in a real
  Linux window: look at them after a change of a view, and keep them changed
  in the same change. The live tests skip unless their servers are set.
- Run `make verify` before you call any change done. CI job `verify` runs
  `make ci`, which also checks the corrections records against the PR base: no
  record removed or renamed, only an empty `promoted_to` filled, and the old
  corrections file does not come back. Run `make ci BASE=origin/main` for the
  same check locally.
- go.mod, `mise.toml` and `mise.lock` pin every tool the gate runs (ADR-0043
  in core); run `mise install` to get those versions. Change a pin only with `mise lock`,
  in a commit of its own.

**Test reliability.** No sleeps for timing (wait on a condition or inject a
clock). No network and no wall clock in unit tests (inject them: `Options.Now`,
`Options.After`). A flaky test gets an issue, then a fix or a quarantine (skip
with the issue link) in the same PR. Never retry a job or a test until it is
green.

**Blocker to guard.** When a review (agent cross-review, owner review, or a
human) finds a blocking point, the PR that fixes it also adds a guard: a
targeted test that fails without the fix (preferred), or an `AGENTS.md` rule
when no test can catch it. The same PR adds 1 record file under
`.memory/corrections/` (name `<date>-pr-<N>-<words>.json`; `evidence`: the PR
and the review; `promoted_to`: the test or the rule). See `.memory/README.md`.

**Risk paths.** `.github/risk-paths.json` is a level list (schema version 2):
every glob carries a level, and a PR that touches one gets that level label from
`.github/workflows/risk-paths.yml` (`level:L1` read every line, `level:L2` read
the diff, `level:L3` skim, `level:L4` title and CI), plus `risk:high` at L1 and
L2, which declares tier 3. Core computes the level from the matched globs, the
`default_level` and the org floors, and it never lowers a level label that the
PR already has. The same caller removes `ready-for-human` when the head moves
after the label. Add a path when you add a file of that kind (signing, auth,
publish, secrets, destructive operations, CI), with a `why` that names its
category. Here the token's storage and use (`internal/config/secret.go`,
`internal/pocket/client.go`, `cmd/pocket-nsgo/main.go`), the artifact web
view's cookie (`cmd/pocket-nsgo/webview_nsgo.go`), both modules' go.mod and
go.sum, and `.golangci.yml` are L2, and `cmd/pocket-nsgo/nsgo.yaml` and the
tool pins are L1. The gate requires schema version 2.

**Vendored files.** `scripts/lib/risk-paths.mjs` and
`scripts/check-corrections.mjs` are copies from frostyard/core; never edit them
by hand (`make verify` checks their hashes).

## Repository boundary

- **No secrets.** No token, sign-in link, server address of the owner's or
  personal data in code, tests, fixtures, docs or snapshots. The live tests
  read their servers and tokens from the environment; the demo server makes
  its own. Examples use `example.org` and `192.0.2.0/24`.
- **No server changes here.** A feature that needs Pi Pocket or a team module
  to change is a change to that repository first.
- **Releases.** None yet. The maintainer (Brian) cuts them; agents never
  create or push a tag. The first release adds `.svu.yml` and `make bump`
  ([roadmap](docs/plans/roadmap.md)).
- **License.** MIT. The app's icons are Lucide's, from NSGo
  (`icons/lucide`); NSGo's notices ship in the package's
  `THIRD_PARTY_NOTICES.txt`.

## Documentation rules (enforced)

Docs live in `docs/` in four categories. **Every new doc starts from its
category's `TEMPLATE.md`** and follows its structure:

- `docs/adr/` — why we decided. Immutable once Accepted; reversals are new
  ADRs that mark the old one Superseded. This includes ADRs 0001 to 0003 that
  came with the template. A new org-wide rule goes in a core ADR listed in
  `docs/org-adrs.md`; a new project rule goes in a new ADR.
- `docs/design/` — how it fits together. Living; updated in place to match
  reality. `docs/design/pocket.md` is the entry point.
- `docs/specs/` — exact contracts. Change only alongside implementing code.
- `docs/plans/` — order of work. Phases with "Done when" outcomes.

After a change to the app, update `docs/design/pocket.md`, `README.md` and
this file where they describe it; check a current-state claim against the
source, never against an old document.

### Cross-linking is mandatory

A doc without its required links is incomplete — do not finish a docs change
until they exist, in both directions:

- **ADR** → links every design doc/spec it shapes, and prior ADRs it builds on.
- **Design doc** → links the ADR(s) providing its rationale, the spec(s)
  pinning its contracts, and the roadmap phase that builds it.
- **Spec** → links its motivating ADR(s) and the design doc showing where it
  fits.
- **Plan** → every phase links the design docs/specs it implements; resolved
  open questions become ADRs.

When you touch a doc, verify its links still hold (targets exist, section
anchors valid) and add the back-links on the targets. Use relative paths.

### Housekeeping

- New doc ⇒ add a line to the index in [docs/README.md](docs/README.md).
- New significant decision ⇒ new ADR *first*, then update the affected design
  docs/specs in the same change.
- Convert relative dates ("next weekend") to absolute dates in all docs.
