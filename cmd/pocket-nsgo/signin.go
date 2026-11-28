package main

import (
	"context"
	"net/netip"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/frostyard/frostui/workspaceui"
	"github.com/frostyard/pocket/internal/pocket"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

// signIn is the first-run screen's state.
type signIn struct {
	link string
	busy bool
	err  string

	confirmLink string
}

// deviceName names this device to a server that redeems an invite.
func deviceName() string {
	if h, err := os.Hostname(); err == nil && h != "" {
		return "Pocket on " + h
	}
	return "Pocket"
}

// insecureSignIn asks before sending a credential over public HTTP. Literal
// loopback and private addresses, and localhost, are local development cases;
// hostnames are not resolved, so a DNS answer cannot silently waive the warning.
func insecureSignIn(link string) bool {
	u, err := url.Parse(strings.TrimSpace(link))
	if err != nil || u.Scheme != "http" || u.Host == "" {
		return false
	}
	host := u.Hostname()
	if strings.EqualFold(host, "localhost") {
		return false
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		ip = ip.Unmap()
		return !ip.IsLoopback() && !ip.IsPrivate()
	}
	return true
}

// startSignIn checks transport security before any request leaves the device.
func (a *App) startSignIn() {
	if a.signIn.busy {
		return
	}
	link := a.signIn.link
	if insecureSignIn(link) {
		a.signIn.confirmLink = link
		return
	}
	a.beginSignIn(link)
}

// beginSignIn uses the exact link the person confirmed.
func (a *App) beginSignIn(link string) {
	s := &a.signIn
	s.busy, s.err = true, ""
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		server, auth, err := pocket.SignIn(ctx, link, deviceName())
		a.post(func() {
			s.busy = false
			if err != nil {
				s.err = err.Error()
				return
			}
			if err := a.opts.Creds.SetToken(server, auth); err != nil {
				s.err = "Signed in, but the keyring would not keep it: " + err.Error()
				return
			}
			a.settings.Server = server
			a.saveSettings()
			s.link = ""
			a.connect(server, auth)
		})
	}()
}

// signInView is the first-run screen: paste the sign-in link the
// launcher printed, or an invite.
func (a *App) signInView(cx *core.Scope) core.Node {
	link := core.NewSignal(cx, a.signIn.link)
	s := &a.signIn
	colors := ui.ColorsOf(cx)
	return core.View{Style: core.Style{FlexGrow: 1, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Padding: core.All(workspaceui.SpaceL)}, Children: []core.Node{
		core.View{TestID: "sign-in", Style: core.Style{Width: core.Pct(100), MaxWidth: core.Pt(460)}, Children: []core.Node{workspaceui.Card{Children: []core.Node{
			core.View{Style: core.Style{Direction: core.Row, Gap: workspaceui.SpaceM, AlignItems: core.AlignCenter}, Children: []core.Node{
				core.Icon{SVG: lucide.Sparkles(), Style: core.Style{Width: core.Pt(32), Height: core.Pt(32)}, StyleFunc: func() core.Style { return core.Style{Color: colors.Accent()} }},
				core.View{Style: core.Style{Gap: 2}, Children: []core.Node{
					core.Text{Content: "Connect to Pi Pocket", Style: ui.TypeHeading, Role: core.RoleHeader},
					core.Text{Content: "Your agents, on your desktop.", Style: ui.TypeBody, StyleFunc: ui.Colored(colors.Muted)},
				}},
			}},
			core.Text{Content: "Paste the sign-in link your Pi Pocket launcher printed (/login?token=…), or an invite link someone sent you. Pocket keeps the sign-in in your desktop's keyring.", Style: ui.TypeBody},
			ui.Input{Label: "Sign-in link", Placeholder: "https://example.org/login?token=…", Masked: true, AutoFocus: true,
				Value: link.Get, OnChange: func(v string) { link.Set(v); s.link = v },
				Disabled: follow(a, func() bool { return s.busy || s.confirmLink != "" }),
				OnSubmit: func(string) {
					if strings.TrimSpace(s.link) != "" && !s.busy {
						a.startSignIn()
						a.changed()
					}
				}},
			derive(a, cx, func() [3]string {
				busy := ""
				if s.busy {
					busy = "1"
				}
				return [3]string{s.err, s.confirmLink, busy}
			}, func(cx *core.Scope, v [3]string) core.Node {
				var out []core.Node
				if v[0] != "" {
					out = append(out, workspaceui.Banner{Tone: workspaceui.Danger, Text: v[0]})
				}
				if v[1] != "" {
					out = append(out, workspaceui.Banner{Tone: workspaceui.Warning, Text: "This server does not use HTTPS: the sign-in token travels in clear text."},
						core.View{Style: core.Style{Direction: core.Row, Gap: workspaceui.SpaceS, JustifyContent: core.JustifyEnd}, Children: []core.Node{
							ui.Button{Text: "Cancel", Variant: ui.ButtonSecondary, OnPress: a.on(func() { s.confirmLink = "" })},
							ui.Button{Text: "Connect anyway", Variant: ui.ButtonDanger, OnPress: a.on(func() {
								l := s.confirmLink
								s.confirmLink = ""
								a.beginSignIn(l)
							})},
						}})
					return core.View{Style: core.Style{Gap: workspaceui.SpaceS}, Children: out}
				}
				row := []core.Node{}
				if v[2] != "" {
					row = append(row, ui.Spinner{Size: 16}, core.Text{Content: "Signing in…", Style: ui.TypeBody, StyleFunc: ui.Colored(ui.ColorsOf(cx).Muted)})
				}
				row = append(row, ui.Spacer{}, ui.Button{Text: "Connect", Variant: ui.ButtonPrimary,
					Disabled: func() bool { return strings.TrimSpace(link.Get()) == "" || v[2] != "" },
					OnPress:  a.on(a.startSignIn)})
				out = append(out, core.View{Style: core.Style{Direction: core.Row, Gap: workspaceui.SpaceS, AlignItems: core.AlignCenter}, Children: row})
				return core.View{Style: core.Style{Gap: workspaceui.SpaceS}, Children: out}
			}),
		}}}},
	}}
}
