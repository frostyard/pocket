# Plan: The NSGo client

**Status (2026-11-28):** Phases 1, 2 and 5 are done, Phase 3's first group
and the browser's driving are built, and Phase 4 holds the owner's day of
use ([ADR-0013](../adr/0013-make-the-nsgo-client-the-only-client.md)).

This plan takes Pocket's window from MyGo and frostui to NSGo on frostui's
`workspaceui` kit ([ADR-0012](../adr/0012-port-the-window-to-nsgo-on-the-shared-kit.md)),
as frostyard/frostmail moved its client, then adds what Pi Pocket v0.30 and
pi-pocket-team offer that Pocket does not yet do, and ends with one client. It
follows the [roadmap](roadmap.md)'s Phase 5. The design it builds is
[design/pocket.md](../design/pocket.md).

## Phase 1 — The foundation (done)

- `cmd/pocket-nsgo`, a module of its own on NSGo v0.4.0 and `workspaceui`
  v0.5.1; `internal/app`'s state logic copied in with its views removed.
- The window: the kit's `Shell` with the places, the team and the sessions in
  the navigation (state marks, counts, nesting, context menus, rename), the
  connection at its foot, the toolbar and the command palette with every
  command and key of the MyGo client (Arrakis's left out), Activity, the
  confirmations, toasts, the sign-in screen, the zoom; the settings file and the
  keyring service shared with the MyGo client.
- `make verify`, `make cross` and `make race` cover the module;
  `make nsgo-test`, `make nsgo-build`, `make nsgo-run`, `make nsgo-app`,
  `make nsgo-live` and `make nsgo-pictures` exist.
- **Done when:** the window starts headless on `nsgotest` with the made-up team
  and draws the navigation (`cmd/pocket-nsgo/shell_test.go`). Done 2026-11-28.

## Phase 2 — Parity: every view of the MyGo client on NSGo (done)

Done 2026-11-28: no view of `cmd/pocket-nsgo` is a stub, the MyGo client's
tests have their NSGo counterparts, `golangci-lint` finds nothing, `make
verify`, `make cross` and the pictures (`make nsgo-pictures`) pass. Two bugs
of the MyGo client are fixed on the way: an extension's command (`/team-shift`)
went to Pi as a message, and the composer's `/` completion matched nothing
after the first letters. What the NSGo client does differently, as NSGo has it:

- The terminal: Ctrl or ⌘ with the wheel scrolls (NSGo's terminal takes the
  wheel), and after an input method composes, the font keys rest until the
  terminal takes the focus again. Its OSC sequences that reach the desktop
  (a directory, the clipboard, notifications) are dropped, so a printed path
  never opens as a file.
- The artifact web view: a person's click on a link to another site opens in
  the browser through an injected script and a token; a form a person submits
  to another site opens nothing; on Linux, frames from other sites are refused.
  On macOS and Windows the token's bridge is not checked against a hostile page.
- Avatars are round (NSGo's `ui.Avatar`).
- The transcript keeps the rows it shows in place as rows come above them,
  in place of MyGo's held reading place.
- A press on the chosen file of Changes and files does not preview it again.
- Opening a thread from Numbers does not open a closed right panel: the kit's
  shell takes the panel's state only as it is built.


Each area's views are drawn again in its file, with the MyGo client's tests
ported (logic tests as they are, view tests on `nsgotest`).

- **Inbox:** the cards (calls to allow, questions, Desk decisions by thread,
  PRs to merge, a full desk, failed runs, found work, quiet threads, due
  watches, lessons and Pi Pocket memory), J/K and 1–6, the right panel's
  context, Desk ids and artifact and Desk file links, the Desk file dialog.
- **A session:** the transcript (folded calls, thoughts, diffs, streaming
  Markdown, turn notes, earlier messages), the find bar, the session menu
  (fork, export, new context, compact, plan mode), New Session, the composer
  (keys, completion, `@agent` tasks, drafts), attachments (picker, drop,
  paste), the approvals and queue docks, the subagents bar and the way back to
  the parent, the background pill and task reader.
- **The session's right panel and agent pages:** model and thinking, identity,
  shift goal, running, schedules, browser watch, Changes and files with diffs,
  previews, downloads and revert; agent pages and task cards.
- **In motion, Shift board, Numbers:** groups and peeks, Running now, folds,
  thread actions and watches, board rows and their forms, the dashboard with
  its filters, chart, records, Subscriptions and Cost by agent.
- **Plans:** the plan page with its marks, forms and scope changes; New plan.
- **Team, Wiki, Artifacts:** lessons to review and the roster, avatars with
  their hover cards, the wiki with anchors, artifacts with versions, SVG drawn
  natively, and the web view signed in to `/a/` pages alone.
- **Terminal:** tabs of up to 4 shells, history rendered before attaching
  ([ADR-0007](../adr/0007-render-terminal-history-before-attaching.md)), the
  shells' Ctrl keys, no clipboard for a shell, links that open.
- **Approve + merge and Settings:** the merge cards, dialog, results and
  receipts, GitHub's sign-in, preflight and journal; Settings (notifications,
  do not disturb, appearance, zoom, the server's facts, GitHub).
- **Done when:** no view of `cmd/pocket-nsgo` says it is not ported, every test
  of `internal/app` but Arrakis's has its NSGo counterpart, `golangci-lint`
  finds nothing unused, and `make verify` passes. Done.

## Phase 3 — What Pi Pocket and pi-pocket-team offer that Pocket does not (L)

From a read of Pi Pocket v0.30.1 (`src/server/http/`, the web app) and
pi-pocket-team at `d608a21`, on 2026-11-28. Each item is checked against the
server's source again when it is built. The owner's word decides which of the
second and third groups are built.

**For the owner, first:**

- Extension commands run as the server runs them, by their id
  (`POST /api/c/:id/extension-commands`): the MyGo client completes
  `/team-shift` and the rest in the composer but sends them to Pi as a
  message. The client's route exists (`internal/pocket/owner.go`).
- Project trust (`GET`/`POST /api/c/:id/trust`): Pi's own skills wait on it.
- A session's instructions for Pi (`POST /api/c/:id/instructions`) and its goal
  (`POST /api/c/:id/goal`).
- Edit a message and send it again in a fork (`POST /api/c/:id/resend`), fork
  from a chosen entry (`fork` with `entryId`), a partial entry in full
  (`GET entry/:id`), the transcript's images (`GET image/:entry/:i`), Try now on
  a provider limit (`POST limit/retry`), dismiss a failed subagent
  (`POST dismiss`).
- Spend and budgets (`GET`/`POST /api/spend`); the server's defaults
  (`POST /api/settings`: approval rule, default model, PiP compaction, subagent
  models, limit wait).
- The Desk: `POST /api/x/desk/resolve/:conversation` for seeded and found
  threads with no session, and the fields Pocket drops — a plan's changes since
  approval, verification rounds and budget, revising, approval, an ask's
  history, task attempts; a thread's queued wake-ups, issues and `github`;
  GitHub's read health; ignored and incomplete issues; a board row's `held`,
  attempts and times; the dashboard's coverage sources, progress and
  populations; a supervisor's `archived`; the shift goal's fields; `expected`
  on lesson edits; the `team_memory` call's label.

**Then:**

- PiP, the owner's assistant (`POST /api/pip`, the `pipview` event).
- Extensions' own UI (the hello's `ui`: rail, pages, sheets, panels, status
  items, composer buttons) and `extension-settings` (the model router's mode,
  github-hooks' peers).
- The folder picker with favourites and the worktree choice for New Session
  (`/api/fs`, `/api/folder-favorites`); a session's branch and worktree
  (`branches`, `branch`, `worktree`); watch a PR from a session (`watch`).
- `!command` from the composer (`shell`) and moving a queued message (`move`).
- Model providers and their sign-in, custom providers, Refresh models; the
  extensions list and gallery; webhooks and repository watches; continue a
  terminal `pi` session (`pi-sessions`); Sign in another device
  (`sign-in-link`); Restart the server; the subagents board; a session's
  lessons (`memory` add, edit, remove); delete and share an artifact.

`POST /api/logout` is not among them: it clears the web app's cookie and
revokes no bearer token, and Pocket deletes the artifact view's cookie itself.

The first group is built (2026-11-28): its routes in `internal/pocket`
(`owner.go`, `browser.go`) with protocol tests, and its views in
`cmd/pocket-nsgo` (`session_owner.go`, `entry_actions.go`,
`extension_commands.go`, `server_settings.go`, `spend.go`, the Desk's views,
`browser_drive.go`). Not built: changing a project's trust once decided (no
place for it yet), the worktree option of fork and resend, and a module's
clipped presentations.

**Dropped (the owner, 2026-11-28):** the collaboration of several people
(chat, reactions, pins, shared notes, turns, typing, presence) and people and
invites.

**Nice to have (the owner, 2026-11-28):** driving Pi's browser from the
browser watch, where it is not a long stretch: clicks and keys on the frame
(`POST /api/c/:id/browser/input`), navigate, back, forward, reload, the
viewport, open and stop (`browser/navigate`, `back`, `forward`, `reload`,
`viewport`, `open`, `stop`), and the console and dev servers
(`GET browser/console`, `browser/servers`). Watching stays explicit, and
driving it asks the owner to take control first. Built 2026-11-28
(`browser_drive.go`); a press is a click (no drag), and the driven page sits
in the right panel's width.

- **Done when:** the first group is built and checked against a real server,
  and the owner has said which of the second group to build.

## Phase 4 — The NSGo client is the default (S)

- `make run`, `make app`, `make install` and the README build and start the
  NSGo client (done 2026-11-28; with no release, MyGo did not stay for one).
- Its pictures (`cmd/pocket-nsgo/comparison/linux`) are the README's (done).
- From the owner's first use (2026-11-28): a link in an artifact page opens
  in the browser again (NSGo held the link to the web view's Access), and In
  motion is one list in lanes with a filter and keys, in place of a card for
  each group ([design](../design/pocket.md#places)).
- From the owner's use on Linux and macOS (2026-11-28): an agent's sessions,
  and the sessions a session started, fold under an arrow in the navigation
  in place of a menu; a row's menu stays open while the server talks; and
  Running now is one card of each session's tasks
  ([design](../design/pocket.md#places)).
- From the owner's report of lag (2026-11-28): In motion keeps its rows
  across the stream's events and draws only the row an event changes, and
  agents' hover cards are built when they open
  ([design](../design/pocket.md#the-nsgo-client)).
- **Done when:** the owner uses the NSGo client for a full working day.

## Phase 5 — MyGo is removed (done)

- Once Phase 2 is done: a new ADR supersedes ADR-0004's choice of MyGo and
  frostui; `internal/app`, `cmd/pocket`, `mygo.json` and what names them go,
  with Arrakis, which the owner does not want (2026-11-28).
- **Done when:** the root `go.mod` names neither MyGo nor frostui's root
  module. Done 2026-11-28
  ([ADR-0013](../adr/0013-make-the-nsgo-client-the-only-client.md)).

## Open questions

- **Which of Phase 3's second group to build, and in what order:** the owner
  decides, by the end of Phase 2.
- **macOS:** the NSGo client builds for darwin with `CGO_ENABLED=0`; a Mac
  checks it runs before Phase 4.

## References

- Implements: [design/pocket.md](../design/pocket.md),
  [ADR-0012](../adr/0012-port-the-window-to-nsgo-on-the-shared-kit.md),
  [ADR-0013](../adr/0013-make-the-nsgo-client-the-only-client.md)
- frostmail: `docs/plans/0017-nsgo-as-the-only-client.md`
