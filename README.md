<!-- readme-kind: app -->
<img src="resources/icon.png" alt="Pocket icon" width="112" align="right">

# Pocket

**A desktop home for your Pi Pocket agents.**

Pocket is a desktop app for people who run a team of agents on a [Pi Pocket](https://github.com/TannerMidd/pi-pocket) server, that puts everything waiting on you, and everything in motion, in one window. Where Pi Pocket's web app shows one session at a time, Pocket is organized around your attention, with [pi-pocket-team](https://github.com/bketelsen/pi-pocket-team)'s Desk built in.

**Status:** pre-release. It signs in to a server, streams sessions, and runs the Inbox, In motion, the team, the wiki, artifacts and terminals, in a native window drawn with [NSGo](https://github.com/nsgo-dev/nsgo) on frostui's workspaceui kit.

![The Inbox](cmd/pocket-nsgo/comparison/linux/inbox.png)

**Documentation:** [docs/README.md](docs/README.md)

## What it does

- **Inbox.** Calls to allow, Pi's questions, the Desk's decisions and PRs ready to merge, in one queue, with decisions grouped by thread in filing order, each answered on its card, keyboard first. Derived queues and thread matches are reused between data changes. The Details pane keeps its heading below the window controls. Desk report links open in a native reader. Review pending lessons from both named agents and Pi Pocket memory. [Design](docs/design/pocket.md#places)
- **Approve + merge.** A ready PR on the Inbox approves and merges in 2 clicks, or up to 25 in a batch, as the owner `bketelsen` through the GitHub App "Pocket for bketelsen": Settings > GitHub > **Sign in with GitHub** shows a device code to enter at github.com/login/device, and the sign-in stays in the desktop keyring only (no client secret, no personal access token); `risk:high` PRs go 1 at a time, after the diff. On a base where the owner can bypass a ruleset, Pocket checks each of its rules itself and refuses a rule it does not model. [Design](docs/design/pocket.md#the-protocol), [ADR-0008](docs/adr/0008-approve-and-merge-as-the-owner-from-the-desktop.md), [ADR-0010](docs/adr/0010-act-as-the-owner-through-a-github-app-user-token.md), [ADR-0011](docs/adr/0011-act-where-the-owner-can-bypass-only-on-rules-pocket-proves.md)
- **In motion.** Every thread at work in one list, in lanes by who moves it next (what waits on you first), with what each agent does right now. Filter by words or by lane; J and K choose, Return opens. Park, wake, watch, attach or drop a thread in its detail pane; due checks wait in the Inbox. The pane shows review verdicts and machine watch assessments. Fresh activity, queued issues, other PRs and completed plans stay visible. Read plans natively, mark decision criteria, approve or request changes; comment, stop consults, revise scope or create a plan. Running now groups live tasks by session in one card, with Stop controls, then the scheduled messages. [Design](docs/design/pocket.md#places)
- **Sessions, native.** Choose the server working directory before creating a session. Review native diffs, browse files, save a copy or confirm a file revert. A pill by the composer counts the session's background commands and opens their output and Stop; create or cancel scheduled messages, and edit or pause them on supporting servers. Attach files by picker, drop or image/file paste, with cancellable uploads for slower links; queued messages show above the composer, where they can be edited or withdrawn, and held messages resumed. A session's subagents show in a bar above the composer, each 1 click from its own session, and a subagent's session has a way back to its parent. Replies stream in as Markdown, tool calls fold away, approvals dock above the composer, `@agent` starts a task, and the browser watch shows the agent's page, which you can take control of to click, type and navigate. Find searches loaded messages and folded tools; the session menu can fork, export Markdown or start a new context. The inspector chooses or clears the session's team identity and shows its shift goal and progress. Edit a message and send it again (on another model), fork from any finished reply, show a shortened entry in full, see the pictures a message carried, and press Try now on a usage limit. Set Pi's instructions and a goal it works toward, a budget, and answer project trust; extensions' commands such as `/team-shift` run as the server runs them. [Design](docs/design/pocket.md#a-session)
- **The team.** Lessons to approve, a page for each named agent, the shift board with supervisor choice, row details and controls, and the Desk's numbers with range and repository/owner filters and record drill-down. Daily closures show a count scale and each day's value on hover or keyboard focus. Plans show what changed since their approval and their verification; threads their queued wake-ups, issues and GitHub read health; the board its holds and start attempts; Numbers its coverage and definitions. [Design](docs/design/pocket.md#places)
- **Wiki and artifacts.** The homelab wiki and every session's pages, documents and pictures, read in the app. On systems without a web view, pages open in your browser using its own sign-in. Choose the latest or an older artifact version. The artifact list refreshes while open; reconnecting refreshes the team and its lessons. [Design](docs/design/pocket.md#places)
- **Terminal.** Server shells retain their screen on attachment without replaying historical query replies into the live shell, and what a shell prints never reaches your clipboard or files. [Design](docs/design/pocket.md#the-protocol)
- **The server.** The owner sets the server's approval rule, default model, limit wait, PiP compaction and subagent models, and sees what Pi spent by session and person, with budgets. [Design](docs/design/pocket.md#notifications-and-settings)
- **Calm notifications.** By kind, bursts gathered into one, do not disturb and quiet hours, without changing what your phone gets. [Design](docs/design/pocket.md#notifications-and-settings)
- **Zoom.** Everything in the window larger or smaller, 50% to 300%, from Settings or ⌘+, ⌘- and ⌘0 (Ctrl on Linux and Windows). [Design](docs/design/pocket.md#notifications-and-settings)

## Requirements

Go 1.27, and a Pi Pocket server you can reach, with its owner's sign-in link or an invite. On Linux, GTK 4; Pocket builds with no CGO, and the terminal's library comes with the app.

## Install

Pocket has no release yet: build it from source. `make app` packages it for this machine with its installers (a disk image on macOS, packages on Linux and Windows), in `build/nsgo`:

```sh
git clone https://github.com/frostyard/pocket.git
cd pocket
make app
```

On Linux, `make run` builds and starts it, and `make install` installs it for you alone, with a launcher and its icon in the applications menu:

```sh
make install     # the app in ~/.local/lib/pocket, the command ~/.local/bin/pocket
make uninstall   # removes what make install wrote
```

`PREFIX` (default `~/.local`) moves the app and its command; the desktop entry and the icon go in `$XDG_DATA_HOME` (default `~/.local/share`).

Paste the sign-in link your Pi Pocket launcher printed (`https://example.org/login?token=…`) or an invite link; Pocket masks the pasted link and keeps the token in the desktop's keyring. Public HTTP servers require confirmation because the token travels in clear text.

## Develop

```sh
mise install   # Go from go.mod, plus the pinned golangci-lint and Node
make ci        # what CI runs
make run       # build and start the app (NSGo's dev tool)
make snapshot  # the window's pictures, in a real Linux window under Xvfb
```

The live tests and the demo server are in [docs/design/pocket.md](docs/design/pocket.md#operational-notes).

## Where to go next

- [AGENTS.md](AGENTS.md): the rules for agents and contributors.
- [docs/README.md](docs/README.md): the decisions, designs, specs and plans.
- [SECURITY.md](SECURITY.md): report a vulnerability privately.
- [LICENSE](LICENSE): MIT.
