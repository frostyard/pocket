# 0012 — Port the window to NSGo on the shared kit

- **Status:** Accepted (Brian, 2026-11-28)
- **Date:** 2026-11-28

## Context

Pocket's window is drawn with MyGo's native UI and frostui
([ADR-0004](0004-build-a-native-client-of-pi-pockets-own-api.md)), in
`internal/app`: its state logic and its views share each file, and `App` is
read and written by immediate-mode views every frame.

frostyard's other desktop apps moved to NSGo: FrostMail's NSGo client is its
only client (frostyard/frostmail's ADR-0061 to ADR-0063), on
`github.com/frostyard/frostui/workspaceui`, the kit that gives the NSGo apps
one look (frostui's `docs/specs/workspaceui.md`). FrostMail kept the NSGo client
in a module of its own (`cmd/frostmail-nsgo`), so that the root module requires
no NSGo and the NSGo module neither MyGo nor frostui's root module.

NSGo v0.4.0 has what Pocket's window uses: a terminal over libghostty-vt
(`base/terminal`), a web view with cookies (`core.WebView`,
`core/webcookie.go`), the platform's secure store (`core.Secrets`, keytar's
service and account as MyGo's), notifications and a badge, file pickers and
save dialogs, Markdown (`base/textview`), diffs (`ui/diff`) and a test driver
that runs headless (`nsgotest`). It builds for linux, windows and darwin with
`CGO_ENABLED=0`. It is a reactive engine: components run once and signals
update what reads them.

The owner asked for the port on 2026-11-28: on frostmail's pattern, without
Arrakis (`internal/app/arrakis*.go`), and with nothing else dropped without
the owner's word.

## Decision

1. **A module of its own.** The NSGo client is `cmd/pocket-nsgo`, package
   `main`, with its own `go.mod` (`replace github.com/frostyard/pocket => ../..`)
   on NSGo and `workspaceui`. It uses the root module's `internal/pocket`,
   `internal/config` and `internal/github` unchanged.
2. **The state logic carried over.** The state and logic of `internal/app` are
   copied into the NSGo module with its views removed, so a file there holds
   the logic of the file of the same name in `internal/app`; the views are
   drawn again on NSGo in the same file. `App` stays plain state on the UI
   thread. Each change bumps one revision signal; a view derives a plain value
   from the state and builds again only when that value changes, and a text
   field keeps its text in a signal the state holds (`cmd/pocket-nsgo/react.go`).
3. **The kit's look and standard.** The window is the kit's `Shell`, in the
   Frostyard themes, with no color, text size, corner or padding of its own
   (the kit's standard for an app).
4. **One sign-in for both clients.** The NSGo client reads the same settings
   file and keeps the token and the GitHub App's sign-in under the same keyring
   service (`config.AppID`), so the sign-in the MyGo client kept is its own.
5. **Arrakis is not ported.** Every other place, view and key comes over.
6. **MyGo stays until the NSGo client does all it does.** Removing MyGo and
   `internal/app` is a decision of its own, taken when the parity list of the
   [port plan](../plans/nsgo-port.md) is done, and recorded in a new ADR that
   supersedes ADR-0004's choice of MyGo and frostui.

## Consequences

- While both clients exist, the state logic is in 2 places: a fix of the logic
  lands in `internal/app` and in `cmd/pocket-nsgo`. The removal of MyGo ends it.
- `make verify`, `make cross` and `make race` cover both modules; the NSGo
  client's tests run headless in the gate (`make nsgo-test`).
- The repository requires NSGo, which frostyard does not own, and its terminal
  needs libghostty-vt beside the executable; `make nsgo-app` packages it.
- The window's look changes to the kit's: its corners, controls and panes are
  NSGo's. The MyGo client's pictures stop being the reference once the NSGo
  client is the default.
- Arrakis goes with MyGo.

## Alternatives considered

- **Port in place, in `internal/app`:** the root module would require both
  MyGo and NSGo, and the window would be half one and half the other until the
  last view moved.
- **Write the NSGo client from scratch:** the logic's guards (sign-in
  generations, drafts by ask and generation, leases of the GitHub token, replay
  keys) would be written again and could drift; copying keeps them and their
  tests.
- **Split the logic into a shared package first:** both clients would share it,
  but the logic reads its views' state in many places, and the split would
  change the MyGo client that is about to go.

## References

- Shapes: [design/pocket.md](../design/pocket.md), [plans/nsgo-port.md](../plans/nsgo-port.md)
- Builds on: [ADR-0004](0004-build-a-native-client-of-pi-pockets-own-api.md),
  [ADR-0007](0007-render-terminal-history-before-attaching.md)
- frostmail: ADR-0061, ADR-0062, ADR-0063; frostui: `docs/specs/workspaceui.md`
