package main

import (
	"fmt"
	"math"
	"runtime"
	"strings"
	"time"

	"github.com/frostyard/frostui/workspaceui"
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"

	"github.com/frostyard/pocket/internal/config"
)

// prefs is the Settings dialog's state: the category it shows and the
// text of its time fields, which keep their focus while the person types.
type prefs struct {
	page      *core.Signal[string]
	quietFrom *core.Signal[string]
	quietTo   *core.Signal[string]
	// query is the Settings search, kept across a rebuild of the dialog.
	query *core.Signal[string]
	// server are the server's settings being changed; spend is Settings >
	// Spend (spend.go).
	server serverEdits
	spend  spending
}

var finishedChoices = []struct{ value, label string }{
	{config.FinishedMine, "Mine and pinned"},
	{config.FinishedAll, "Every session"},
	{config.FinishedNone, "None"},
}

// settingsWidth and settingsHeight are the most the Settings dialog takes,
// settingsNarrow the width under which it stacks its rows; timeField is
// the width of a time of day's field.
const (
	settingsWidth  core.Points = 800
	settingsHeight core.Points = 720
	settingsNarrow core.Points = 680
	timeField      core.Points = 96
)

// openSettings opens the Settings dialog at page (empty for the first).
func (a *App) openSettings(page string) {
	a.ui.settingsPage = page
	a.syncPrefs()
	// Each opening starts without a search, as when the dialog owned its query.
	a.prefs.query.Set("")
	// Spend is read again each time Settings opens.
	a.prefs.spend.stale = true
	a.ui.settingsOpen.Set(true)
}

// syncPrefs puts the dialog's category and time fields on the settings of
// now: a change of account brings its own.
func (a *App) syncPrefs() {
	ns := a.settings.Notes()
	if a.prefs.query == nil {
		a.prefs.query = core.NewSignal(a.ui.cx, "")
	}
	if a.prefs.page == nil {
		a.prefs.page = core.NewSignal(a.ui.cx, a.ui.settingsPage)
		a.prefs.quietFrom = core.NewSignal(a.ui.cx, ns.QuietFrom)
		a.prefs.quietTo = core.NewSignal(a.ui.cx, ns.QuietTo)
		return
	}
	a.prefs.page.Set(a.ui.settingsPage)
	a.prefs.quietFrom.Set(ns.QuietFrom)
	a.prefs.quietTo.Set(ns.QuietTo)
}

// closeSettings closes the Settings dialog.
func (a *App) closeSettings() { a.ui.settingsOpen.Set(false) }

// serverShape decides which rows and owner controls Settings > Server shows,
// not the values they show.
type serverShape struct{ Hello, Owner bool }

// serverShape is the shape of Settings > Server now.
func (a *App) serverShape() serverShape {
	return serverShape{Hello: a.hello != nil, Owner: a.serverOwner()}
}

// settingsDialog draws the Settings dialog while it is open: NSGo's
// settings view, its categories, rows and search, on the kit's panel.
func (a *App) settingsDialog(cx *core.Scope) core.Node {
	if a.prefs.page == nil {
		a.syncPrefs()
	}
	// Esc closes it: the newest binding of the key wins over the window's.
	cx.OnKey("escape", a.closeSettings)
	env := cx.Env()
	width := func() core.Points { return min(settingsWidth, env.Window().Width*.88) }
	return ui.Dialog{TestID: "settings", Label: "Settings", Bare: true, Open: func() bool { return true }, StyleFunc: workspaceui.DialogPanel(cx),
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				a.closeSettings()
			}
		},
		Children: []core.Node{core.View{StyleFunc: func() core.Style {
			return core.Style{Width: core.Pt(width()), Height: core.Pt(min(settingsHeight, env.Window().Height*.85)), MinHeight: core.Pt(0), FlexShrink: 1}
		}, Children: []core.Node{derive(a, cx, a.serverShape, func(cx *core.Scope, _ serverShape) core.Node {
			return ui.Settings{TestID: "pocket-settings", Title: "Settings", Category: a.prefs.page, Query: a.prefs.query,
				SearchLabel: "Search settings", SearchPlaceholder: "Search", ResultsTitle: "Results", EmptyText: "No setting matches.",
				OnClose: a.closeSettings, CloseLabel: "Close settings",
				Narrow: func() bool { return width() < settingsNarrow },
				Categories: []ui.SettingsCategory{
					a.notificationSettings(cx),
					a.appearanceSettings(),
					a.serverSettings(cx),
					a.spendSettings(cx),
					a.githubSettingsPage(),
					a.aboutSettings(),
				}}
		})}}}}
}

// noteSettings are the notification settings of now: the account's, which a
// change of account replaces.
func (a *App) noteSettings() *config.Notifications { return a.settings.Notes() }

// notificationSettings is Settings > Notifications: the kinds, the calm,
// and a test.
func (a *App) notificationSettings(cx *core.Scope) ui.SettingsCategory {
	save := func() { a.saveSettings(); a.changed() }
	off := follow(a, func() bool { return !a.noteSettings().Enabled })
	quietOff := follow(a, func() bool { return !a.noteSettings().Enabled || !a.noteSettings().Quiet })
	toggle := func(label string, field func(*config.Notifications) *bool, disabled func() bool) core.Node {
		return ui.Switch{Label: label, Disabled: disabled, Checked: follow(a, func() bool { return *field(a.noteSettings()) }),
			OnChange: func(on bool) { *field(a.noteSettings()) = on; save() }}
	}
	timeOf := func(label, placeholder string, sig *core.Signal[string], field func(*config.Notifications) *string) core.Node {
		return ui.Input{Label: label, Placeholder: placeholder, Value: sig.Get, Disabled: quietOff, Style: core.Style{Width: core.Pt(timeField)},
			OnChange: func(v string) {
				sig.Set(v)
				*field(a.noteSettings()) = v
				save()
			}}
	}
	var finished []ui.Option[string]
	for _, f := range finishedChoices {
		finished = append(finished, ui.Option[string]{Value: f.value, Label: f.label})
	}
	return ui.SettingsCategory{ID: "notifications", Title: "Notifications", Icon: lucide.Bell,
		Description: "What Pocket shows of the server's notifications and of the Desk. The server's own settings (Notifications in the web app's menu) decide what it sends at all, and also reach your phone.",
		Groups: []ui.SettingsGroup{
			{ID: "desktop", Items: []ui.SettingsItem{
				{ID: "enabled", Title: "Desktop notifications", Description: "Shown while Pocket's window is not in front", Keywords: []string{"alerts"},
					Control: toggle("Desktop notifications", func(n *config.Notifications) *bool { return &n.Enabled }, nil)},
			}},
			{ID: "kinds", Title: "Tell me about", Items: []ui.SettingsItem{
				{ID: "approvals", Title: "Calls to allow and questions", Description: "A run waits for you until you answer",
					Control: toggle("Calls to allow and questions", func(n *config.Notifications) *bool { return &n.Approvals }, off)},
				{ID: "decisions", Title: "Desk decisions", Description: "An agent or the supervisor asks you to decide", Keywords: []string{"asks"},
					Control: toggle("Desk decisions", func(n *config.Notifications) *bool { return &n.Decisions }, off)},
				{ID: "finished", Title: "Finished runs", Description: "Delegated runs finish all day: \"Mine and pinned\" leaves them out",
					Control: ui.Select[string]{Label: "Finished runs", Options: finished, Disabled: off,
						Value:    follow(a, func() string { return a.noteSettings().Finished }),
						OnChange: func(v string) { a.noteSettings().Finished = v; save() }}},
				{ID: "chat", Title: "Chat and mentions",
					Control: toggle("Chat and mentions", func(n *config.Notifications) *bool { return &n.Chat }, off)},
				{ID: "limits", Title: "Usage limits", Description: "A run waits for a provider's limit to clear",
					Control: toggle("Usage limits", func(n *config.Notifications) *bool { return &n.Limits }, off)},
				{ID: "watches", Title: "Watched pull requests", Keywords: []string{"pr"},
					Control: toggle("Watched pull requests", func(n *config.Notifications) *bool { return &n.Watches }, off)},
			}},
			{ID: "calm", Title: "Calm", Items: []ui.SettingsItem{
				{ID: "batch", Title: "Gather bursts", Description: "What comes within 10 seconds of a notification shows as one", Keywords: []string{"batch", "group"},
					Control: toggle("Gather bursts", func(n *config.Notifications) *bool { return &n.Batch }, off)},
				{ID: "dnd", Title: "Do not disturb", Description: "Hold notifications until you turn this off (" + keys("Cmd Shift D") + ")", Keywords: []string{"quiet", "dnd"},
					Control: ui.Switch{Label: "Do not disturb", Disabled: off, Checked: follow(a, func() bool { return a.noteSettings().DND }),
						OnChange: func(on bool) { a.setQuiet(on, 0); a.changed() }}},
				{ID: "snooze", Title: "Snooze", Description: "Hold notifications for an hour", Keywords: []string{"quiet", "dnd", "hour"},
					Control: derive(a, cx, func() string {
						if until := a.noteSettings().SnoozeUntil; until > a.opts.Now().UnixMilli() {
							_, at := a.quietNow()
							return firstNonEmpty(at, time.UnixMilli(until).Local().Format("15:04"))
						}
						return ""
					}, func(cx *core.Scope, until string) core.Node {
						if until != "" {
							return row(caption("Snoozed until "+until), ui.Button{Text: "End the snooze", Variant: ui.ButtonSecondary,
								Disabled: off, OnPress: a.on(func() { a.setQuiet(false, 0) })})
						}
						return ui.Button{Text: "Snooze for an hour", Variant: ui.ButtonSecondary, Disabled: off,
							OnPress: a.on(func() { a.setQuiet(true, time.Hour) })}
					})},
				{ID: "quiet", Title: "Quiet hours", Description: "Hold notifications every day between these times", Keywords: []string{"night"},
					Control: toggle("Quiet hours", func(n *config.Notifications) *bool { return &n.Quiet }, off)},
				{ID: "from", Title: "From", Keywords: []string{"quiet", "night"},
					Control: timeOf("From", "22:00", a.prefs.quietFrom, func(n *config.Notifications) *string { return &n.QuietFrom })},
				{ID: "to", Title: "To", Keywords: []string{"quiet", "night"},
					Control: timeOf("To", "07:00", a.prefs.quietTo, func(n *config.Notifications) *string { return &n.QuietTo })},
				{ID: "urgent", Title: "Let calls to allow through", Description: "A run that waits for approval still notifies while it is quiet", Keywords: []string{"urgent"},
					Control: toggle("Let calls to allow through", func(n *config.Notifications) *bool { return &n.Urgent }, off)},
			}},
			{ID: "try", Title: "Try it", Items: []ui.SettingsItem{
				{ID: "test", Title: "Send a test notification", Description: "Arrives at once, whatever the settings above say",
					Control: ui.Button{Text: "Send", Label: "Send a test notification", Variant: ui.ButtonSecondary, OnPress: func() {
						if a.opts.Notify != nil {
							a.opts.Notify.Notify("Pocket", "Notifications work. This is what they look like.", nil)
						}
					}}},
			}},
		}}
}

// appearanceSettings is Settings > Appearance: the theme and the zoom.
func (a *App) appearanceSettings() ui.SettingsCategory {
	var zooms []ui.Option[float32]
	for _, z := range zoomLevels {
		zooms = append(zooms, ui.Option[float32]{Value: z, Label: zoomLabel(z)})
	}
	return ui.SettingsCategory{ID: "appearance", Title: "Appearance", Icon: lucide.Sparkles,
		Groups: []ui.SettingsGroup{{ID: "look", Items: []ui.SettingsItem{
			{ID: "theme", Title: "Appearance", Description: "Light, dark, or as the system. This device only.", Keywords: []string{"dark", "light", "theme"},
				Control: workspaceui.AppearanceChoice{Value: follow(a, a.appearance), OnChange: func(chosen core.Appearance) {
					switch chosen {
					case core.AppearanceLight:
						a.settings.Theme = "light"
					case core.AppearanceDark:
						a.settings.Theme = "dark"
					default:
						a.settings.Theme = ""
					}
					a.saveSettings()
					a.applyTheme()
					a.changed()
				}}},
			{ID: "zoom", Title: "Zoom", Description: "Text, icons and spacing together (" + keys("Cmd") + " +, " + keys("Cmd") + " -, " + keys("Cmd") + " 0)",
				Keywords: []string{"scale", "font", "text", "size", "bigger", "smaller"},
				Control: ui.Select[float32]{Label: "Zoom", Options: zooms, Value: follow(a, a.zoom), OnChange: func(z float32) {
					a.setZoom(z)
					a.changed()
				}}},
		}}}}
}

// appearance is the theme the settings choose.
func (a *App) appearance() core.Appearance {
	switch a.settings.Theme {
	case "light":
		return core.AppearanceLight
	case "dark":
		return core.AppearanceDark
	}
	return core.AppearanceSystem
}

// serverSettings is Settings > Server: what Pocket is connected to, Sign
// out, and the server's own settings, which the owner changes and others
// read (server_settings.go).
func (a *App) serverSettings(cx *core.Scope) ui.SettingsCategory {
	items := a.serverFactItems()
	items = append(items, ui.SettingsItem{ID: "sign-out", Title: "Sign out", Keywords: []string{"connection", "account"},
		Description: "Pocket forgets this device's sign-in; you need a sign-in link to come back",
		Control: ui.Button{Text: "Sign Out…", Variant: ui.ButtonSecondary, OnPress: func() {
			a.closeSettings()
			a.runCommand("sign-out")
		}}})
	groups := []ui.SettingsGroup{{ID: "server", Items: items}}
	if d := a.serverDefaults(cx); len(d) > 0 {
		groups = append(groups, ui.SettingsGroup{ID: "defaults", Title: "The server's settings", Items: d})
	}
	return ui.SettingsCategory{ID: "server", Title: "Server", Icon: lucide.Server, Groups: groups}
}

// aboutSettings is Settings > About.
func (a *App) aboutSettings() ui.SettingsCategory {
	var items []ui.SettingsItem
	for _, f := range []fact{
		{Key: "Pocket", Value: firstNonEmpty(a.opts.Version, "dev")},
		{Key: "Settings", Value: a.opts.Store.Dir(), Mono: true},
		{Key: "Platform", Value: runtime.GOOS + "/" + runtime.GOARCH},
	} {
		items = append(items, factItem(f))
	}
	return ui.SettingsCategory{ID: "about", Title: "About", Icon: lucide.Info, Groups: []ui.SettingsGroup{{ID: "about", Items: items}}}
}

// factItem is a fact as a row of Settings, its value selectable.
func factItem(f fact) ui.SettingsItem { return factItemWithValue(f, nil) }

// factItemWithValue can show a live value while the search keeps its keywords.
func factItemWithValue(f fact, read func() string) ui.SettingsItem {
	value := core.Text{Style: ui.TypeBody, Selectable: core.SelectableOn}
	if read == nil {
		value.Content = f.Value
	} else {
		value.ContentFunc = read
	}
	if f.Mono {
		value.Style = ui.TypeCode
	}
	return ui.SettingsItem{ID: strings.ToLower(strings.ReplaceAll(f.Key, " ", "-")), Title: f.Key, Keywords: []string{f.Value}, Control: value}
}

// serverFactItems shows live values without rebuilding the Settings search.
func (a *App) serverFactItems() []ui.SettingsItem {
	item := func(key string, mono bool, read func() string) ui.SettingsItem {
		return factItemWithValue(fact{Key: key, Value: read(), Mono: mono}, a.textOf(read))
	}
	items := []ui.SettingsItem{item("Server", true, func() string { return a.settings.Server })}
	if a.hello == nil {
		return items
	}
	modules := item("Team modules", false, func() string {
		var on []string
		if a.team.on {
			on = append(on, "team")
		}
		if a.desk.on {
			on = append(on, "desk")
		}
		return firstNonEmpty(strings.Join(on, ", "), "None")
	})
	modules.Keywords = []string{"team", "desk", "modules"}
	return append(items,
		item("Signed in as", false, func() string {
			if a.hello == nil {
				return ""
			}
			return a.hello.User.Name + " (" + a.hello.User.Role + ")"
		}),
		item("Pi Pocket", false, func() string {
			if a.hello == nil {
				return ""
			}
			return a.hello.Server.PocketVersion
		}),
		modules)
}

// keyName writes a modifier as the platform names it: Cmd and Option on
// macOS, Ctrl and Alt elsewhere.
func keyName(mod string) string {
	mac := runtime.GOOS == "darwin"
	switch mod {
	case "Cmd", "Ctrl":
		if mac {
			return "⌘"
		}
		return "Ctrl"
	case "Alt":
		if mac {
			return "⌥"
		}
		return "Alt"
	case "Shift":
		if mac {
			return "⇧"
		}
	}
	return mod
}

// keys writes a chord ("Cmd Shift D") as the platform names it.
func keys(chord string) string {
	parts := strings.Fields(chord)
	for i, p := range parts {
		parts[i] = keyName(p)
	}
	return strings.Join(parts, " ")
}

// zoomLevels are the window's zooms, in the steps a browser takes.
var zoomLevels = []float32{0.5, 0.67, 0.75, 0.8, 0.9, 1, 1.1, 1.25, 1.5, 1.75, 2, 2.5, 3}

// zoomIndex is the level nearest to z.
func zoomIndex(z float32) int {
	best := 0
	for i, l := range zoomLevels {
		if math.Abs(float64(l-z)) < math.Abs(float64(zoomLevels[best]-z)) {
			best = i
		}
	}
	return best
}

// zoom is the window's zoom, the level nearest to the saved one; 1 when
// none is saved.
func (a *App) zoom() float32 {
	if a.settings.Zoom <= 0 {
		return 1
	}
	return zoomLevels[zoomIndex(a.settings.Zoom)]
}

// setZoom zooms the window to z and saves it; 1 saves none.
func (a *App) setZoom(z float32) {
	z = zoomLevels[zoomIndex(z)]
	if z == 1 {
		z = 0
	}
	if z == a.settings.Zoom {
		return
	}
	a.settings.Zoom = z
	a.saveSettings()
}

// zoomBy zooms steps levels in (out when negative), staying within the
// levels.
func (a *App) zoomBy(steps int) {
	i := min(max(zoomIndex(a.zoom())+steps, 0), len(zoomLevels)-1)
	a.setZoom(zoomLevels[i])
}

func zoomLabel(z float32) string { return fmt.Sprintf("%d%%", int(math.Round(float64(z)*100))) }

// applyTheme shows the theme the settings choose: the system's, light or
// dark (the kit's standard, rule 1).
func (a *App) applyTheme() {
	if a.ui.cx == nil {
		return
	}
	switch a.settings.Theme {
	case "light":
		a.ui.cx.SetAppearance(core.AppearanceLight)
	case "dark":
		a.ui.cx.SetAppearance(core.AppearanceDark)
	default:
		a.ui.cx.SetAppearance(core.AppearanceSystem)
	}
}
