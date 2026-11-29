package main

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/frostyard/frostui/workspaceui"
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"

	"github.com/frostyard/pocket/internal/pocket"
)

// A session's owner controls: whether Pi trusts its project, its
// instructions for Pi, the goal Pi keeps working toward, its budget, and
// dealing with a failed subagent (Pi Pocket v0.30's routes in
// internal/pocket/owner.go, as its web app offers them).

// The limits the server keeps (commands.ts, goals.ts and spend.ts).
const (
	maxInstructions = 8000
	maxGoalCommand  = 2000
	maxBudget       = 1_000_000
	goalsExtension  = "pocket-goals"
)

// sessionOwner is the state of the owner controls. Each form belongs to
// the visit it was opened in, so an answer after the person went
// elsewhere changes nothing they see.
type sessionOwner struct {
	trust trustState
	// later are the folders whose trust question the owner put off with
	// Not now, for as long as Pocket runs.
	later map[string]bool

	instr  *ownerForm
	goal   *ownerForm
	budget *ownerForm
	// goalClearing is the visit whose goal is being cleared.
	goalClearing ownerVisit

	// dismissing is the failure (its answeredAt) each subagent was asked
	// to be dismissed for, under dismissClient's sign-in.
	dismissing    map[int]pocket.Millis
	dismissClient *pocket.Client
}

// ownerVisit is one visit to a session: its view, which opening a
// session replaces, under one sign-in.
type ownerVisit struct {
	view   *pocket.View
	client *pocket.Client
}

func (a *App) ownerVisit() ownerVisit { return ownerVisit{a.view, a.link.client} }

// isOwner reports whether the person signed in is the server's owner.
func (a *App) isOwner() bool { return a.hello != nil && a.hello.User.Role == "owner" }

// trustKey is what project trust was read for: a visit, the hello it was
// read after (a reconnect reads it again), and the session's folder.
type trustKey struct {
	visit ownerVisit
	hello *pocket.Hello
	cwd   string
}

// trustState is what the server said about the open session's project.
type trustState struct {
	key  trustKey
	info *pocket.ProjectTrust
	busy bool
}

// followTrust reads project trust when a session opens, its folder
// changes or the link connects again; only the owner may read it.
func (a *App) followTrust() {
	if a.current == 0 || a.view == nil || !a.isOwner() || a.view.Agent.Cwd == "" {
		return
	}
	key := trustKey{a.ownerVisit(), a.hello, a.view.Agent.Cwd}
	t := &a.owner.trust
	if t.key == key {
		return
	}
	if t.key.visit != key.visit || t.key.cwd != key.cwd {
		// Another session's or folder's answer says nothing of this one.
		t.info, t.busy = nil, false
	}
	t.key = key
	id := a.current
	var info *pocket.ProjectTrust
	a.request("Reading project trust", func(ctx context.Context, c *pocket.Client) error {
		var err error
		info, err = c.ProjectTrust(ctx, id)
		return err
	}, func(err error) {
		if a.owner.trust.key != key || err != nil {
			return
		}
		a.owner.trust.info = info
	})
}

// trustShown is what the trust banner draws.
type trustShown struct {
	Show       bool
	Text       string
	Parent     string
	Folder     string
	Busy, Here bool
}

// trustNow is the open session's project trust, when it was read for its
// visit and folder.
func (a *App) trustNow() *pocket.ProjectTrust {
	t := &a.owner.trust
	if t.info == nil || t.key.visit != a.ownerVisit() || a.view == nil || t.key.cwd != a.view.Agent.Cwd {
		return nil
	}
	return t.info
}

// trustBannerShown derives the banner: it asks the owner while the
// project's skills or settings wait for a decision nobody made.
func (a *App) trustBannerShown() trustShown {
	info := a.trustNow()
	if info == nil || !a.isOwner() || !info.Ask || info.Trusted || info.Unreadable || a.owner.later[info.Folder] {
		return trustShown{}
	}
	return trustShown{Show: true, Text: trustQuestion(info), Parent: a.homePath(info.Parent), Folder: info.Folder, Busy: a.owner.trust.busy}
}

// skillNames names a few skills: "deploy, review, and 3 more".
func skillNames(skills []pocket.TrustSkill, most int) string {
	names := make([]string, 0, len(skills))
	for _, s := range skills {
		names = append(names, s.Name)
	}
	if len(names) <= most {
		return strings.Join(names, ", ")
	}
	return fmt.Sprintf("%s, and %d more", strings.Join(names[:most], ", "), len(names)-most)
}

// trustQuestion is the banner's sentence, as the web app's trust bar says
// it.
func trustQuestion(info *pocket.ProjectTrust) string {
	if info.Settings {
		text := "Trust this project? Its .pi/settings.json can set the model and thinking level of later new sessions. This session will not change."
		if len(info.Skills) > 0 {
			text += " Its skills in .agents/skills (" + skillNames(info.Skills, 3) + ") also need trust."
		}
		return text
	}
	return "Trust this project? Its skills in .agents/skills (" + skillNames(info.Skills, 3) + ") wait: they load only in a project Pi trusts."
}

// trustCaution is what trusting means for Pi's CLI, which goes by the same
// decision.
const trustCaution = "Pi's CLI goes by the same decision, saved in ~/.pi/agent/trust.json; there, trusting a project also loads its .pi settings, extensions and packages, which run code on the server. Trust only folders whose contents you trust."

// askTrust answers project trust with choice: Don't trust at once, and the
// answers that widen trust after a confirmation.
func (a *App) askTrust(choice string) {
	info := a.trustNow()
	if info == nil || !a.isOwner() || a.owner.trust.busy {
		return
	}
	visit := a.ownerVisit()
	decide := func() {
		if a.ownerVisit() == visit {
			a.decideTrust(choice)
		}
	}
	switch choice {
	case pocket.TrustProject:
		a.ask(&question{title: "Trust this project?", variant: ui.ButtonPrimary, action: "Trust", fn: decide,
			body: "Pi loads the skills in " + a.homePath(info.Folder) + "'s .agents/skills from now on. " + trustCaution})
	case pocket.TrustParent:
		a.ask(&question{title: "Trust the parent folder?", variant: ui.ButtonPrimary, action: "Trust the parent folder", fn: decide,
			body: "Pi trusts " + a.homePath(info.Parent) + " and every folder in it, this project among them. " + trustCaution})
	default:
		decide()
	}
}

// decideTrust saves the owner's answer and says what it did.
func (a *App) decideTrust(choice string) {
	t := &a.owner.trust
	if t.busy {
		return
	}
	key, id := t.key, a.current
	t.busy = true
	var info *pocket.ProjectTrust
	a.request("Answering project trust", func(ctx context.Context, c *pocket.Client) error {
		var err error
		info, err = c.SetProjectTrust(ctx, id, choice)
		return err
	}, func(err error) {
		t := &a.owner.trust
		if t.key.visit == key.visit {
			t.busy = false
		}
		if err != nil {
			a.toast("Project trust unchanged: " + err.Error())
			return
		}
		if t.key.visit == key.visit && t.key.cwd == key.cwd {
			t.info = info
		}
		a.toast(a.trustToast(choice, info))
	})
}

// trustToast says what an answer did, as the web app's notice does.
func (a *App) trustToast(choice string, info *pocket.ProjectTrust) string {
	if info == nil || !info.Trusted {
		return "Not trusted: the project's model defaults and its own skills stay off."
	}
	where := "this project"
	if choice == pocket.TrustParent {
		where = a.homePath(info.Parent) + " and the folders in it"
	}
	text := "Trusted " + where + "."
	if len(info.Skills) > 0 {
		text += " Pi has its skills from now on: " + skillNames(info.Skills, 3) + "."
	}
	if info.Settings {
		text += " Project model defaults apply only to later new sessions; this session will not change."
	}
	return text
}

// putOffTrust hides the question for folder until Pocket starts again.
func (a *App) putOffTrust(folder string) {
	if a.owner.later == nil {
		a.owner.later = map[string]bool{}
	}
	a.owner.later[folder] = true
}

// trustBanner asks the owner, above the composer, whether Pi trusts the
// session's project, whose own skills wait for it.
func (a *App) trustBanner(cx *core.Scope) core.Node {
	cx.Effect(func() {
		a.revision()
		a.followTrust()
	})
	return derive(a, cx, a.trustBannerShown, func(cx *core.Scope, v trustShown) core.Node {
		if !v.Show {
			return nil
		}
		busy := func() bool { return v.Busy }
		actions := []core.Node{ui.Spacer{},
			ui.Button{Text: "Don't trust", Variant: ui.ButtonGhost, Size: ui.SizeSmall, Disabled: busy, OnPress: a.on(func() { a.askTrust(pocket.DistrustProject) })}}
		if v.Parent != "" {
			actions = append(actions, ui.Tooltip{Text: "Trust " + v.Parent + " and every folder in it", Trigger: ui.Button{Text: "Trust the parent folder",
				Variant: ui.ButtonSecondary, Size: ui.SizeSmall, Disabled: busy, OnPress: a.on(func() { a.askTrust(pocket.TrustParent) })}})
		}
		folder := v.Folder
		actions = append(actions,
			ui.Button{Text: "Trust", Variant: ui.ButtonPrimary, Size: ui.SizeSmall, Disabled: busy, OnPress: a.on(func() { a.askTrust(pocket.TrustProject) })},
			ui.IconButton{Icon: lucide.X, Label: "Not now: ask again when Pocket starts", OnPress: a.on(func() { a.putOffTrust(folder) })})
		return dock(workspaceui.SpaceS, 0, core.Style{FlexShrink: 0}, core.View{TestID: "trust-banner", Style: core.Style{Gap: workspaceui.SpaceXS}, Children: []core.Node{
			workspaceui.Banner{Tone: workspaceui.Warning, Icon: lucide.ShieldQuestionMark, Text: v.Text},
			wrapRow(actions...),
		}})
	})
}

// ownerForm is one of the owner's dialogs: its text, while the person
// types, and its request.
type ownerForm struct {
	visit ownerVisit
	text  *core.Signal[string]
	// had is the value the form opened on.
	had  string
	busy bool
	err  string
}

func (a *App) newOwnerForm(text string) *ownerForm {
	return &ownerForm{visit: a.ownerVisit(), text: core.NewSignal(a.ui.cx, text), had: text}
}

// ownerFormShown reports whether f is the visit's form, open.
func (a *App) ownerFormShown(f *ownerForm) bool { return f != nil && f.visit == a.ownerVisit() }

// utf16Len counts text as the server does: in UTF-16 units.
func utf16Len(text string) int { return len(utf16.Encode([]rune(text))) }

// openInstructions opens Instructions for Pi on the session's current
// ones.
func (a *App) openInstructions() {
	if a.current == 0 || !a.canSteer() {
		return
	}
	a.owner.instr = a.newOwnerForm(a.view.Agent.Instructions)
}

// saveInstructions sets the session's instructions for Pi to text; empty
// clears them. A failure keeps the dialog and its text.
func (a *App) saveInstructions(f *ownerForm, text string) {
	if f == nil || f.busy || !a.ownerFormShown(f) {
		return
	}
	text = strings.TrimSpace(text)
	if utf16Len(text) > maxInstructions {
		f.err = fmt.Sprintf("Instructions are limited to %d characters.", maxInstructions)
		return
	}
	f.busy, f.err = true, ""
	id := a.current
	a.request("Saving instructions for Pi", func(ctx context.Context, c *pocket.Client) error {
		return c.SetInstructions(ctx, id, text)
	}, func(err error) {
		f.busy = false
		if a.owner.instr != f {
			return
		}
		if err != nil {
			f.err = "Not saved: " + err.Error()
			return
		}
		a.owner.instr = nil
		if f.visit == a.ownerVisit() {
			a.view.Agent.Instructions = text
		}
		if text == "" {
			a.toast("Instructions for Pi cleared")
		} else {
			a.toast("Instructions for Pi saved: Pi gets them with every message here")
		}
	})
}

// goalsAvailable reports whether the server runs goals.
func (a *App) goalsAvailable() bool {
	return a.hello != nil && slices.Contains(a.hello.Server.Extensions, goalsExtension)
}

// openGoal opens Keep working until… on the current goal's command.
func (a *App) openGoal() {
	if a.current == 0 || !a.canSteer() || !a.goalsAvailable() {
		return
	}
	command := ""
	if g := a.view.Goal; g != nil && g.Status == "working" {
		command = g.Command
	}
	a.owner.goal = a.newOwnerForm(command)
}

// saveGoal makes Pi keep working until command passes. A failure keeps
// the dialog and its text.
func (a *App) saveGoal(f *ownerForm, command string) {
	if f == nil || f.busy || !a.ownerFormShown(f) {
		return
	}
	command = strings.TrimSpace(command)
	switch {
	case command == "":
		f.err = "Say which command has to pass, such as make test."
		return
	case utf16Len(command) > maxGoalCommand:
		f.err = fmt.Sprintf("Check commands are limited to %d characters.", maxGoalCommand)
		return
	}
	f.busy, f.err = true, ""
	id := a.current
	a.request("Setting the goal", func(ctx context.Context, c *pocket.Client) error {
		return c.SetGoal(ctx, id, command)
	}, func(err error) {
		f.busy = false
		if a.owner.goal != f {
			return
		}
		if err != nil {
			f.err = "Not set: " + err.Error()
			return
		}
		a.owner.goal = nil
		a.toast("Pi keeps working until " + command + " passes, checked after each answer.")
	})
}

// clearGoal drops the session's goal: Pi stops checking.
func (a *App) clearGoal() {
	visit := a.ownerVisit()
	if a.current == 0 || !a.canSteer() || a.owner.goalClearing == visit {
		return
	}
	a.owner.goalClearing = visit
	id := a.current
	a.request("Clearing the goal", func(ctx context.Context, c *pocket.Client) error {
		return c.ClearGoal(ctx, id)
	}, func(err error) {
		if a.owner.goalClearing == visit {
			a.owner.goalClearing = ownerVisit{}
		}
		if err != nil {
			a.toast("Goal kept: " + err.Error())
			return
		}
		if a.ownerVisit() == visit {
			a.view.Goal = nil
		}
		a.toast("Goal cleared: Pi no longer checks it")
	})
}

// goalShown is what the inspector's Goal group draws.
type goalShown struct {
	Show, Has, Steer, Available, Clearing bool
	Command, Status, Line, Tail           string
	Tone                                  workspaceui.Tone
}

// goalStatus says where a goal stands, as the web app's goal bar does.
func goalStatus(g pocket.Goal) (word, line string, tone workspaceui.Tone) {
	switch g.Status {
	case "met":
		return "met", fmt.Sprintf("Passes: check %d of %d.", g.Tries, g.Max), workspaceui.Success
	case "gave-up":
		return "stopped", fmt.Sprintf("Still fails after %d checks.", g.Max), workspaceui.Danger
	}
	line = "Pi keeps working until it passes, checked after each answer."
	if g.Tries > 0 {
		line = fmt.Sprintf("Check %d of %d failed; Pi keeps working.", g.Tries, g.Max)
	}
	return "working", line, workspaceui.Accent
}

// goalTailLines is how many lines of a failed check's output the
// inspector shows.
const goalTailLines = 4

// lastLines is the end of text, n lines of it.
func lastLines(text string, n int) string {
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

func (a *App) goalNow() goalShown {
	if a.view == nil || a.current == 0 {
		return goalShown{}
	}
	v := goalShown{Steer: a.canSteer(), Available: a.goalsAvailable(), Clearing: a.owner.goalClearing == a.ownerVisit()}
	if g := a.view.Goal; g != nil {
		v.Show, v.Has, v.Command = true, true, g.Command
		v.Status, v.Line, v.Tone = goalStatus(*g)
		if l := g.Last; l != nil && !l.Passed && strings.TrimSpace(l.Tail) != "" {
			v.Tail = lastLines(l.Tail, goalTailLines)
		}
		return v
	}
	v.Show = v.Steer && v.Available
	return v
}

// goalSection is the goal Pi keeps working toward in the inspector: the
// command, where it stands, the last failed check's output, and the way
// to set or clear it.
func (a *App) goalSection(cx *core.Scope) core.Node {
	return derive(a, cx, a.goalNow, func(cx *core.Scope, v goalShown) core.Node {
		if !v.Show {
			return nil
		}
		if !v.Has {
			return workspaceui.InspectorGroup("Goal", muted(cx, "No goal. Pi can keep working until a check command passes."),
				row(ui.Button{Text: "Keep working until…", Icon: lucide.Goal, Variant: ui.ButtonSecondary, OnPress: a.on(a.openGoal)}))
		}
		children := []core.Node{
			row(core.View{Style: ui.FillRest, Children: []core.Node{
				core.Text{Content: v.Command, Selectable: core.SelectableOn, Style: ui.TypeCode.Merge(core.Style{FlexShrink: 1, MinWidth: core.Pt(0)})}}},
				pill(v.Status, v.Tone)),
			caption(v.Line),
		}
		if v.Tail != "" {
			children = append(children, core.View{Style: core.Style{Gap: workspaceui.SpaceXS}, Children: []core.Node{
				caption("Last check's output"), mono(v.Tail)}})
		}
		if v.Steer {
			buttons := []core.Node{ui.Button{Text: "Clear goal", Variant: ui.ButtonSecondary, Disabled: func() bool { return v.Clearing }, OnPress: a.on(a.clearGoal)}}
			if v.Available {
				buttons = append(buttons, ui.Button{Text: "Change…", Variant: ui.ButtonGhost, OnPress: a.on(a.openGoal)})
			}
			children = append(children, wrapRow(buttons...))
		}
		return core.View{TestID: "inspector-goal", Children: []core.Node{workspaceui.InspectorGroup("Goal", children...)}}
	})
}

// budgetText writes a budget in dollars.
func budgetText(b *float64) string {
	if b == nil || *b <= 0 {
		return "No limit"
	}
	return fmt.Sprintf("$%.2f", *b)
}

// parseBudget reads an amount in dollars the server takes ("5", "$12.50",
// "1,000"): more than 0, at most a million, in cents.
func parseBudget(text string) (float64, bool) {
	text = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(text), "$"))
	v, err := strconv.ParseFloat(strings.ReplaceAll(text, ",", ""), 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v <= 0 || v > maxBudget {
		return 0, false
	}
	return math.Round(v*100) / 100, true
}

// openBudget opens the session's budget on its current amount.
func (a *App) openBudget() {
	if a.current == 0 || !a.isOwner() {
		return
	}
	text := ""
	if b := a.view.Conversation.Spend.Budget; b != nil && *b > 0 {
		text = strconv.FormatFloat(*b, 'f', -1, 64)
	}
	a.owner.budget = a.newOwnerForm(text)
}

// saveBudget sets the session's budget; nil clears it. A failure keeps the
// dialog and its amount.
func (a *App) saveBudget(f *ownerForm, budget *float64) {
	if f == nil || f.busy || !a.ownerFormShown(f) || !a.isOwner() {
		return
	}
	f.busy, f.err = true, ""
	id := a.current
	a.request("Setting the session's budget", func(ctx context.Context, c *pocket.Client) error {
		return c.SetSessionBudget(ctx, id, budget)
	}, func(err error) {
		f.busy = false
		if a.owner.budget != f {
			return
		}
		if err != nil {
			f.err = "Not saved: " + err.Error()
			return
		}
		a.owner.budget = nil
		if f.visit == a.ownerVisit() {
			// The view says so too once the server sends it.
			a.view.Conversation.Spend.Budget = budget
		}
		if budget == nil {
			a.toast("Budget removed: this session has no limit")
		} else {
			a.toast("Budget set to " + budgetText(budget))
		}
	})
}

// dismissSubagent deals with a failed subagent's failure, the one at at
// (its answeredAt): it stays failed, and no longer needs anyone. A newer
// failure is not dismissed.
func (a *App) dismissSubagent(id int, name string, at pocket.Millis) {
	if !a.canSteer() {
		return
	}
	o := &a.owner
	if o.dismissClient != a.link.client {
		o.dismissing, o.dismissClient = nil, a.link.client
	}
	if asked, ok := o.dismissing[id]; ok && asked == at {
		return
	}
	if o.dismissing == nil {
		o.dismissing = map[int]pocket.Millis{}
	}
	o.dismissing[id] = at
	var answer pocket.Dismissal
	a.request("Dismissing "+name, func(ctx context.Context, c *pocket.Client) error {
		var err error
		answer, err = c.DismissSubagent(ctx, id, at)
		return err
	}, func(err error) {
		forget := func() {
			if asked, ok := a.owner.dismissing[id]; ok && asked == at {
				delete(a.owner.dismissing, id)
			}
		}
		switch {
		case err != nil:
			forget()
			a.toast("Not dismissed: " + err.Error())
		case answer.Newer:
			forget()
			a.toast("Not dismissed: " + name + " failed again since.")
		case !answer.Dismissed:
			forget()
		}
	})
}

// dismissAsked reports whether a subagent's failure at at is being
// dismissed.
func (a *App) dismissAsked(id int, at pocket.Millis) bool {
	asked, ok := a.owner.dismissing[id]
	return ok && asked == at && a.owner.dismissClient == a.link.client
}

// sessionOwnerDialogs are the owner's dialogs: Instructions for Pi, Keep
// working until… and the session's budget.
func (a *App) sessionOwnerDialogs(cx *core.Scope) core.Node {
	return core.Group{a.instructionsDialog(cx), a.goalDialog(cx), a.budgetDialog(cx)}
}

// ownerDialogKey names the form a dialog shows, "" for none, so the
// dialog builds again only when another form opens.
func (a *App) ownerDialogKey(f **ownerForm) func() string {
	return func() string {
		if a.ownerFormShown(*f) {
			return fmt.Sprintf("%p", *f)
		}
		return ""
	}
}

// ownerError is a form's error as a banner, nil with none.
func (a *App) ownerError(cx *core.Scope, f *ownerForm) core.Node {
	return derive(a, cx, func() string { return f.err }, func(cx *core.Scope, err string) core.Node {
		if err == "" {
			return nil
		}
		return workspaceui.Banner{Tone: workspaceui.Danger, Icon: lucide.CircleAlert, Text: err}
	})
}

// ownerDialog is one of the owner's dialogs on the kit's panel.
func (a *App) ownerDialog(cx *core.Scope, title, id string, close func(), children, footer []core.Node) core.Node {
	return ui.Dialog{Title: title, TestID: id, StyleFunc: workspaceui.DialogPanel(cx), Style: core.Style{Width: core.Pt(ownerDialogWidth)},
		Open: func() bool { return true },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				close()
			}
		},
		Children: children, Footer: footer}
}

// ownerDialogWidth is the width of the owner's dialogs.
const ownerDialogWidth core.Points = 560

// instructionsDialog edits the session's instructions for Pi.
func (a *App) instructionsDialog(cx *core.Scope) core.Node {
	return derive(a, cx, a.ownerDialogKey(&a.owner.instr), func(cx *core.Scope, shown string) core.Node {
		f := a.owner.instr
		if shown == "" || f == nil {
			return nil
		}
		busy := follow(a, func() bool { return f.busy })
		closeForm := a.on(func() {
			if a.owner.instr == f {
				a.owner.instr = nil
			}
		})
		hint := "Pi gets these with every message in this session, after its own instructions. Everyone here can see them. Leave empty for none."
		if f.had == "" {
			hint = "This session has no instructions for Pi yet. " + hint
		}
		children := []core.Node{
			muted(cx, hint),
			ui.Input{Label: "Instructions", TestID: "instructions-text", Multiline: true, AutoFocus: true, MaxLength: maxInstructions,
				Placeholder: "e.g. Use pnpm, not npm. Ask before adding dependencies.",
				Value:       f.text.Get, OnChange: f.text.Set, Disabled: busy, Style: core.Style{MinHeight: core.Pt(instructionsHeight)}},
			mutedFunc(cx, func() string { return fmt.Sprintf("%d of %d characters", utf16Len(f.text.Get()), maxInstructions) }),
			a.ownerError(cx, f),
		}
		footer := []core.Node{
			ui.Button{Text: "Cancel", Variant: ui.ButtonSecondary, OnPress: closeForm},
			ui.Button{Text: "Clear", Variant: ui.ButtonSecondary, OnPress: a.on(func() { a.saveInstructions(f, "") }),
				Disabled: follow(a, func() bool { return f.busy || (f.had == "" && strings.TrimSpace(f.text.Get()) == "") })},
			ui.Button{Text: "Save", Variant: ui.ButtonPrimary, Disabled: busy, OnPress: a.on(func() { a.saveInstructions(f, f.text.GetUntracked()) })},
		}
		return a.ownerDialog(cx, "Instructions for Pi", "instructions-dialog", closeForm, children, footer)
	})
}

// instructionsHeight is the least height of the instructions field.
const instructionsHeight core.Points = 120

// goalDialog sets the command Pi keeps working until it passes.
func (a *App) goalDialog(cx *core.Scope) core.Node {
	return derive(a, cx, a.ownerDialogKey(&a.owner.goal), func(cx *core.Scope, shown string) core.Node {
		f := a.owner.goal
		if shown == "" || f == nil {
			return nil
		}
		busy := follow(a, func() bool { return f.busy })
		closeForm := a.on(func() {
			if a.owner.goal == f {
				a.owner.goal = nil
			}
		})
		save := a.on(func() { a.saveGoal(f, f.text.GetUntracked()) })
		children := []core.Node{
			muted(cx, "Pi keeps working until this command passes in the session's folder, checked after each answer: 5 checks at most."),
			ui.Input{Label: "Command that has to pass", TestID: "goal-command", AutoFocus: true, MaxLength: maxGoalCommand, Placeholder: "make test",
				Value: f.text.Get, OnChange: f.text.Set, OnSubmit: func(string) { save() }, Disabled: busy},
			a.ownerError(cx, f),
		}
		footer := []core.Node{
			ui.Button{Text: "Cancel", Variant: ui.ButtonSecondary, OnPress: closeForm},
			ui.Button{Text: "Keep working", Variant: ui.ButtonPrimary, OnPress: save,
				Disabled: follow(a, func() bool { return f.busy || strings.TrimSpace(f.text.Get()) == "" })},
		}
		return a.ownerDialog(cx, "Keep working until…", "goal-dialog", closeForm, children, footer)
	})
}

// budgetDialog sets or clears the session's budget.
func (a *App) budgetDialog(cx *core.Scope) core.Node {
	return derive(a, cx, a.ownerDialogKey(&a.owner.budget), func(cx *core.Scope, shown string) core.Node {
		f := a.owner.budget
		if shown == "" || f == nil {
			return nil
		}
		busy := follow(a, func() bool { return f.busy })
		closeForm := a.on(func() {
			if a.owner.budget == f {
				a.owner.budget = nil
			}
		})
		set := a.on(func() {
			if v, ok := parseBudget(f.text.GetUntracked()); ok {
				a.saveBudget(f, &v)
			} else {
				f.err = "Say an amount in dollars, more than 0 and at most $1,000,000."
			}
		})
		children := []core.Node{
			muted(cx, "Spend counts this session's subagents with it. Past its budget, Pi takes no new messages here, a run that crosses it stops, and subagents' reports wait until it is raised."),
			ui.Input{Label: "Budget in dollars", TestID: "budget-amount", AutoFocus: true, KeyboardType: core.KeyboardDecimal, Placeholder: "5.00",
				Value: f.text.Get, OnChange: f.text.Set, OnSubmit: func(string) { set() }, Disabled: busy},
			a.ownerError(cx, f),
		}
		footer := []core.Node{ui.Button{Text: "Cancel", Variant: ui.ButtonSecondary, OnPress: closeForm}}
		if f.had != "" {
			footer = append(footer, ui.Button{Text: "No limit", Variant: ui.ButtonSecondary, Disabled: busy, OnPress: a.on(func() { a.saveBudget(f, nil) })})
		}
		footer = append(footer, ui.Button{Text: "Set budget", Variant: ui.ButtonPrimary, OnPress: set,
			Disabled: follow(a, func() bool { _, ok := parseBudget(f.text.Get()); return f.busy || !ok })})
		return a.ownerDialog(cx, "Session budget", "budget-dialog", closeForm, children, footer)
	})
}
