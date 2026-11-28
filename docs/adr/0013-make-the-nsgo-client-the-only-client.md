# 0013 — Make the NSGo client the only client

- **Status:** Accepted (Brian, 2026-11-28)
- **Date:** 2026-11-28

## Context

[ADR-0012](0012-port-the-window-to-nsgo-on-the-shared-kit.md) built the NSGo
client in `cmd/pocket-nsgo` beside the MyGo client in `internal/app` and
`cmd/pocket`, and kept MyGo until the NSGo client did all it did. The NSGo
client now draws every place, view, dialog and key of the MyGo client but
Arrakis, with the MyGo client's tests ported, and passes `make verify`,
`make cross` and `make race` ([plan](../plans/nsgo-port.md), Phase 2). It also
draws what the MyGo client never did: what Pi Pocket v0.30 and pi-pocket-team
offer that Pocket lacked (Phase 3), and driving Pi's browser.

The owner does not want Arrakis, and dropped the collaboration of several
people (2026-11-28). With both clients, every change of the logic lands twice,
and the root module requires MyGo and frostui.

## Decision

1. The NSGo client is Pocket's only window. `internal/app`, `cmd/pocket`,
   `mygo.json` and `internal/icons` are removed, and Arrakis with them.
2. The app stays a module of its own, `cmd/pocket-nsgo`, as frostmail's NSGo
   client does; the root module holds the server's client, the settings and
   GitHub, and requires no UI.
3. `make build`, `make run`, `make app`, `make install`, `make snapshot` and
   `make live` build, start, package, install and picture the NSGo client.
   The settings file and the keyring service stay those the MyGo client used,
   so an owner's sign-in carries over.

This supersedes [ADR-0004](0004-build-a-native-client-of-pi-pockets-own-api.md)'s
choice of MyGo's native UI and frostui; the rest of ADR-0004 (a native client
of Pi Pocket's own API) stands.

## Consequences

- One client to change, test and look at: its pictures in
  `cmd/pocket-nsgo/comparison/linux` are the reference.
- The differences the NSGo client keeps from the MyGo client are those the
  plan lists in Phase 2 (the terminal's wheel, round avatars, the artifact web
  view's link handling, and the rest).
- The repository keeps a second module and requires NSGo, which frostyard does
  not own; a change of NSGo's API is a change of the app.
- CI installs no text libraries: `nsgotest` lays text out itself.
- The corrections records that name `internal/app` tests stay as they were
  written: the gate refuses to change them, and the NSGo client's tests carry
  their guards.

## Alternatives considered

- **Keep MyGo for one release:** frostmail kept it behind a switch for one
  release because its NSGo client lacked features; Pocket's lacks none the
  owner keeps, and Pocket has no release.
- **Fold the NSGo client into the root module:** the root module would require
  NSGo for packages that need no UI, and the layout would leave frostmail's.

## References

- Shapes: [design/pocket.md](../design/pocket.md), [plans/nsgo-port.md](../plans/nsgo-port.md)
- Builds on: [ADR-0012](0012-port-the-window-to-nsgo-on-the-shared-kit.md)
- Supersedes in part: [ADR-0004](0004-build-a-native-client-of-pi-pockets-own-api.md)
- frostmail: ADR-0063
