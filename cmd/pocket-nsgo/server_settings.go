package main

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/frostyard/frostui/workspaceui"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"

	"github.com/frostyard/pocket/internal/pocket"
)

// The server's own settings in Settings > Server (POST /api/settings): the
// approval rule, the default model, the wait for a provider's limit, PiP's
// compaction and the subagents' models. The owner changes them one at a
// time; a control shows the server's value, which the server's next hello
// changes; everyone else reads them.

// serverEdits are the server's settings whose change is on its way, and
// the last failure of each, for the sign-in that made them.
type serverEdits struct {
	client *pocket.Client
	busy   map[string]bool
	errs   map[string]string
}

// limitWaitChoices are the hours a run may wait for a provider's limit
// (LIMIT_WAIT_CHOICES); pipCompactChoices the tokens of context above
// which PiP compacts itself once idle (PIP_COMPACT_CHOICES).
var (
	limitWaitChoices = []ui.Option[float64]{
		{Value: 0, Label: "Off"}, {Value: 1, Label: "1 hour"}, {Value: 6, Label: "6 hours"},
		{Value: 12, Label: "12 hours"}, {Value: 24, Label: "24 hours"},
	}
	pipCompactChoices = []ui.Option[float64]{
		{Value: 0, Label: "As sessions do"}, {Value: 40000, Label: "Above 40k tokens"},
		{Value: 60000, Label: "Above 60k tokens"}, {Value: 100000, Label: "Above 100k tokens"},
	}
)

// serverOwner reports whether the person signed in owns the server.
func (a *App) serverOwner() bool { return a.hello != nil && a.hello.User.Role == "owner" }

// serverEdit says whether setting name's change is on its way, and its
// last failure, for the sign-in of now.
func (a *App) serverEdit(name string) (busy bool, err string) {
	e := &a.prefs.server
	if e.client == nil || e.client != a.link.client {
		return false, ""
	}
	return e.busy[name], e.errs[name]
}

// setServerSetting changes one of the server's settings (the owner's).
// The window shows the change when the server's next hello says it; a
// failure stays under the setting until it is changed again.
func (a *App) setServerSetting(name string, value any, what string) {
	client := a.link.client
	e := &a.prefs.server
	if e.client != client || e.busy == nil {
		*e = serverEdits{client: client, busy: map[string]bool{}, errs: map[string]string{}}
	}
	if client == nil || e.busy[name] {
		return
	}
	e.busy[name] = true
	delete(e.errs, name)
	a.console.Add(levelCommand, "settings", what)
	a.request(what, func(ctx context.Context, c *pocket.Client) error {
		return c.SetServerSetting(ctx, name, value)
	}, func(err error) {
		if e.client != client {
			return
		}
		delete(e.busy, name)
		if err != nil {
			e.errs[name] = err.Error()
		}
	})
}

// serverDefaults are the rows of the server's settings: the owner's
// controls, which show the server's values, or those values read-only.
func (a *App) serverDefaults(cx *core.Scope) []ui.SettingsItem {
	if a.hello == nil {
		return nil
	}
	wait := func(s pocket.ServerInfo) float64 { return s.LimitWaitHours }
	compact := func(s pocket.ServerInfo) float64 { return s.PipCompactAt }
	items := []ui.SettingsItem{
		{ID: "approval-rule", Title: "Approvals need someone else", Description: "A guest cannot allow a call that their own message led to. The owner always can.",
			Keywords: []string{"approval", "rule", "guest", "allow", "risky", "call"},
			Control: a.serverControl(cx, pocket.SettingApprovalRule, func() string {
				if a.hello != nil && a.hello.Server.ApprovalRule == "others" {
					return "On"
				}
				return "Off"
			}, a.approvalRuleControl)},
		{ID: "default-model", Title: "Default model", Description: "New sessions start with it. With none: a trusted project's default, then the last model picked, then Pi's global default. Sessions that exist keep theirs.",
			Keywords: []string{"model", "thinking", "new", "session", "owner"}, Stacked: a.serverOwner(),
			Control: a.serverControl(cx, pocket.SettingDefaultModel, a.defaultModelLabel, a.defaultModelControl)},
		{ID: "limit-wait", Title: "Wait for a limit", Description: "When a provider's limit stops a run, it waits for the limit to clear, up to this long, and goes on by itself. A limit that clears later makes it fail with the time.",
			Keywords: []string{"limit", "provider", "rate", "wait", "hours"},
			Control: a.serverControl(cx, pocket.SettingLimitWaitHours, func() string {
				return choiceLabel(limitWaitChoices, a.serverValue(wait), hoursLabel)
			}, func(*core.Scope) core.Node {
				return a.serverChoice(pocket.SettingLimitWaitHours, "Wait for a limit", limitWaitChoices, hoursLabel, wait)
			})},
		{ID: "pip-compact", Title: "Compact PiP's context", Description: "When PiP's older messages become a short summary: as a session's do, or sooner, once PiP is idle above a limit, which keeps each reply cheaper.",
			Keywords: []string{"pip", "compaction", "compact", "tokens", "context"},
			Control: a.serverControl(cx, pocket.SettingPipCompactAt, func() string {
				return choiceLabel(pipCompactChoices, a.serverValue(compact), tokensLabel)
			}, func(*core.Scope) core.Node {
				return a.serverChoice(pocket.SettingPipCompactAt, "Compact PiP's context", pipCompactChoices, tokensLabel, compact)
			})},
	}
	// The server tells the owner alone which models subagents may run on.
	if a.serverOwner() {
		items = append(items, ui.SettingsItem{ID: "subagent-models", Title: "Subagent models",
			Description: "The models Pi may start subagents on. With none, subagents run on their session's model and Pi is offered no model to pick.",
			Keywords:    []string{"subagent", "subagents", "models", "allowed"}, Stacked: true,
			Control: a.serverControl(cx, pocket.SettingSubagentModels, nil, a.subagentModelsControl)})
	}
	return items
}

// serverControl is a server setting's row control: for the owner, edit,
// which shows the server's value, with the last failure under it; for
// anyone else, value, read-only.
func (a *App) serverControl(cx *core.Scope, name string, value func() string, edit func(cx *core.Scope) core.Node) core.Node {
	if !a.serverOwner() {
		if value == nil {
			return nil
		}
		return core.Text{ContentFunc: a.textOf(value), Style: ui.TypeBody, Selectable: core.SelectableOn, TestID: "server-" + name + "-value"}
	}
	return core.View{Style: core.Style{Gap: workspaceui.SpaceXS, MinWidth: core.Pt(0)}, Children: []core.Node{
		edit(cx),
		core.Show{When: follow(a, func() bool { _, err := a.serverEdit(name); return err != "" }), Then: func(cx *core.Scope) core.Node {
			return core.Text{ContentFunc: a.textOf(func() string { _, err := a.serverEdit(name); return err }), Style: ui.TypeCaption,
				StyleFunc: ui.Colored(ui.ColorsOf(cx).Danger), TestID: "server-" + name + "-error"}
		}},
	}}
}

// serverValue is a number of the server's settings, 0 before a hello.
func (a *App) serverValue(of func(pocket.ServerInfo) float64) float64 {
	if a.hello == nil {
		return 0
	}
	return of(a.hello.Server)
}

// serverBusy says whether setting name's change is on its way.
func (a *App) serverBusy(name string) func() bool {
	return follow(a, func() bool { busy, _ := a.serverEdit(name); return busy })
}

// approvalRuleControl is the approval rule's switch: on, a guest's call
// needs someone else to allow it.
func (a *App) approvalRuleControl(*core.Scope) core.Node {
	name := pocket.SettingApprovalRule
	return ui.Switch{Label: "Approvals need someone else", TestID: "approval-rule", Disabled: a.serverBusy(name),
		Checked: follow(a, func() bool { return a.hello != nil && a.hello.Server.ApprovalRule == "others" }),
		OnChange: func(on bool) {
			rule, what := "anyone", "Letting anyone who can steer allow risky calls"
			if on {
				rule, what = "others", "Making approvals need someone other than who asked"
			}
			a.setServerSetting(name, rule, what)
			a.changed()
		}}
}

// serverChoice is a choice of a number of the server's settings, which
// shows the server's value: a value the choices lack is offered as well.
func (a *App) serverChoice(name, label string, choices []ui.Option[float64], other func(float64) string, of func(pocket.ServerInfo) float64) core.Node {
	value := follow(a, func() float64 { return a.serverValue(of) })
	return ui.Select[float64]{Label: label, TestID: name, Disabled: a.serverBusy(name), Value: value,
		OptionsFunc: func() []ui.Option[float64] { return withChoice(choices, value(), other) },
		OnChange: func(v float64) {
			if v == value() {
				return
			}
			a.setServerSetting(name, v, label+": "+choiceLabel(choices, v, other))
			a.changed()
		}}
}

// withChoice is choices with v among them.
func withChoice(choices []ui.Option[float64], v float64, label func(float64) string) []ui.Option[float64] {
	for _, c := range choices {
		if c.Value == v {
			return choices
		}
	}
	return append(slices.Clone(choices), ui.Option[float64]{Value: v, Label: label(v)})
}

// choiceLabel names v: its choice's label, or label's words.
func choiceLabel(choices []ui.Option[float64], v float64, label func(float64) string) string {
	for _, c := range choices {
		if c.Value == v {
			return c.Label
		}
	}
	return label(v)
}

// hoursLabel names a wait in hours.
func hoursLabel(h float64) string {
	if h == 1 {
		return "1 hour"
	}
	return strconv.FormatFloat(h, 'f', -1, 64) + " hours"
}

// tokensLabel names a compaction point in tokens.
func tokensLabel(t float64) string {
	if t <= 0 {
		return "As sessions do"
	}
	return "Above " + strconv.FormatFloat(t/1000, 'f', -1, 64) + "k tokens"
}

// modelSpec names a model as the server's lists do: provider/modelId.
func modelSpec(provider, id string) string { return provider + "/" + id }

// splitSpec is a model's provider and id: a provider has no slash, an id
// may.
func splitSpec(spec string) (provider, id string) {
	provider, id, _ = strings.Cut(spec, "/")
	return provider, id
}

// serverModel is the signed-in model spec names, nil for none.
func (a *App) serverModel(spec string) *pocket.Model {
	if a.hello == nil {
		return nil
	}
	for i := range a.hello.Models {
		if m := &a.hello.Models[i]; modelSpec(m.Provider, m.ID) == spec {
			return m
		}
	}
	return nil
}

// defaultModelLabel is the default model and its thinking level in a few
// words ("Opus 5.5 · high"), as the web app says it.
func (a *App) defaultModelLabel() string {
	if a.hello == nil || a.hello.Server.DefaultModel == nil {
		return "None: a trusted project's default, then the last model picked"
	}
	d := a.hello.Server.DefaultModel
	m := a.serverModel(modelSpec(d.Provider, d.ModelID))
	if m == nil {
		return d.ModelID + " (not signed in)"
	}
	label := firstNonEmpty(m.Name, m.ID)
	if d.ThinkingLevel != "" && (m.Reasoning || d.ThinkingLevel != "off") {
		label += " · " + d.ThinkingLevel
	}
	return label
}

// modelChoice is a model offered as a choice: its spec, name and
// provider.
type modelChoice struct{ Value, Label, Group string }

// modelChoices are the signed-in models, and those of want that are not
// among them (no longer signed in).
func (a *App) modelChoices(want ...string) []modelChoice {
	if a.hello == nil {
		return nil
	}
	var out []modelChoice
	for _, m := range a.hello.Models {
		out = append(out, modelChoice{Value: modelSpec(m.Provider, m.ID), Label: firstNonEmpty(m.Name, m.ID), Group: m.Provider})
	}
	for _, w := range want {
		if w != "" && !slices.ContainsFunc(out, func(c modelChoice) bool { return c.Value == w }) {
			provider, id := splitSpec(w)
			out = append(out, modelChoice{Value: w, Label: id + " (not signed in)", Group: provider})
		}
	}
	return out
}

// modelOptions are choices as a control's options, grouped by provider.
func modelOptions(choices []modelChoice) []ui.Option[string] {
	var out []ui.Option[string]
	for _, c := range choices {
		out = append(out, ui.Option[string]{Value: c.Value, Label: c.Label, Group: c.Group})
	}
	return out
}

// defaultModelLook is what the default model's controls show.
type defaultModelLook struct {
	Model, Level string
	Levels       []string
	Choices      []modelChoice
	Busy         bool
}

// defaultModelControl chooses the model new sessions start with, its
// thinking level when the server's default has one, or none.
func (a *App) defaultModelControl(cx *core.Scope) core.Node {
	name := pocket.SettingDefaultModel
	return derive(a, cx, func() defaultModelLook {
		var look defaultModelLook
		look.Busy, _ = a.serverEdit(name)
		if a.hello == nil {
			return look
		}
		if d := a.hello.Server.DefaultModel; d != nil {
			look.Model, look.Level = modelSpec(d.Provider, d.ModelID), d.ThinkingLevel
		}
		look.Choices = a.modelChoices(look.Model)
		if look.Level != "" {
			if m := a.serverModel(look.Model); m != nil {
				look.Levels = slices.Clone(m.Levels)
			}
			if !slices.Contains(look.Levels, look.Level) {
				look.Levels = append(look.Levels, look.Level)
			}
		}
		return look
	}, func(cx *core.Scope, look defaultModelLook) core.Node {
		busy := func() bool { return look.Busy }
		set := func(spec, level string) {
			provider, id := splitSpec(spec)
			choice := map[string]any{"provider": provider, "modelId": id}
			what := "Default model: " + id
			if level != "" {
				choice["thinkingLevel"] = level
				what += " · " + level
			}
			a.setServerSetting(name, choice, what)
			a.changed()
		}
		children := []core.Node{ui.Select[string]{Label: "Default model", TestID: "default-model", Options: modelOptions(look.Choices), Disabled: busy,
			Searchable: true, SearchPlaceholder: "Find a model", Empty: "No model matches.", Placeholder: "None",
			Value: func() string { return look.Model },
			OnChange: func(spec string) {
				if spec != look.Model {
					set(spec, look.Level)
				}
			}}}
		if look.Level != "" {
			var levels []ui.Option[string]
			for _, l := range look.Levels {
				levels = append(levels, ui.Option[string]{Value: l, Label: l})
			}
			children = append(children, ui.Select[string]{Label: "Default thinking", TestID: "default-thinking", Options: levels, Disabled: busy,
				Value: func() string { return look.Level },
				OnChange: func(level string) {
					if level != look.Level {
						set(look.Model, level)
					}
				}})
		}
		if look.Model != "" {
			children = append(children, ui.Button{Text: "Clear", Label: "Clear the default model", Variant: ui.ButtonSecondary, Disabled: busy,
				OnPress: func() {
					a.setServerSetting(name, nil, "Clearing the default model")
					a.changed()
				}})
		}
		return wrapRow(children...)
	})
}

// subagentModelsLook is what the subagent models' control shows.
type subagentModelsLook struct {
	Allowed []string
	Choices []modelChoice
	Busy    bool
}

// subagentModelsControl chooses the models Pi may start subagents on: a
// choice sends the whole list.
func (a *App) subagentModelsControl(cx *core.Scope) core.Node {
	name := pocket.SettingSubagentModels
	return derive(a, cx, func() subagentModelsLook {
		var look subagentModelsLook
		look.Busy, _ = a.serverEdit(name)
		if a.hello != nil {
			look.Allowed = slices.Clone(a.hello.Server.SubagentModels)
		}
		look.Choices = a.modelChoices(look.Allowed...)
		return look
	}, func(cx *core.Scope, look subagentModelsLook) core.Node {
		busy := func() bool { return look.Busy }
		set := func(list []string, what string) {
			// Never null: the server takes a list.
			a.setServerSetting(name, append([]string{}, list...), what)
			a.changed()
		}
		var names []string
		for _, spec := range look.Allowed {
			label := spec
			for _, c := range look.Choices {
				if c.Value == spec {
					label = c.Label
				}
			}
			names = append(names, label)
		}
		summary := "None allowed: Pi never picks a model."
		if len(names) > 0 {
			summary = fmt.Sprintf("%d allowed: %s", len(names), strings.Join(names, ", "))
		}
		picker := []core.Node{ui.Combobox[string]{Label: "Subagent models", TestID: "subagent-models", Options: modelOptions(look.Choices), Multiple: true,
			Disabled: busy, Placeholder: "Find a model to allow or stop", Empty: "No model matches.",
			Value:    func() []string { return look.Allowed },
			OnChange: func(list []string) { set(list, fmt.Sprintf("Subagent models: %d allowed", len(list))) }}}
		if len(look.Allowed) > 0 {
			picker = append(picker, ui.Button{Text: "Allow None", Variant: ui.ButtonSecondary, Disabled: busy,
				OnPress: func() { set(nil, "Subagent models: none allowed") }})
		}
		return column(core.Text{Content: summary, Style: ui.TypeBody, TestID: "subagent-models-summary"}, wrapRow(picker...))
	})
}
