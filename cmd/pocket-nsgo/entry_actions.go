package main

import (
	"bytes"
	"context"
	"fmt"
	"image"
	_ "image/gif"  // the transcript's GIF images
	_ "image/jpeg" // and JPEG
	_ "image/png"  // and PNG
	"strings"
	"time"

	"github.com/frostyard/frostui/workspaceui"
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	_ "golang.org/x/image/bmp"  // and BMP
	_ "golang.org/x/image/webp" // and WebP, as Pi Pocket serves them

	"github.com/frostyard/pocket/internal/pocket"
)

// What can be done with a transcript's entries, over Pi Pocket's routes
// (web/sheets/message.js and web/transcript.js): send a message again in a
// new session, edited or on another model; fork from one of Pi's finished
// replies; read an entry the view sent shortened in full; see the images a
// message carried; and make a run that waits for its provider's limit try
// now.

// entryActs is what the entry actions hold for one visit of a session: the
// transcript drops it when another session opens.
type entryActs struct {
	// branching is set while a fork or a send again is on its way: a
	// second press waits for it.
	branching bool
	// resend is the open "Edit and send again" dialog, nil with none.
	resend *resendDraft
	// full holds the entries read in full, by id.
	full map[int]*fullRead
	// pictures holds the images of messages, read and decoded.
	pictures map[pictureKey]*entryPicture
	// viewing is the image shown larger, nil with none.
	viewing *pictureKey
	// retrying is set while Try now is on its way.
	retrying bool
}

// acts is the visit's entry actions, made the first time they are needed.
func (a *App) acts() *entryActs {
	if a.tr.acts == nil {
		a.tr.acts = &entryActs{full: map[int]*fullRead{}, pictures: map[pictureKey]*entryPicture{}}
	}
	return a.tr.acts
}

// mayBranch reports whether the person may make a new session from this
// one: who may steer, in a session (not a subagent's conversation or
// PiP's), as the server's requireForkable has it.
func (a *App) mayBranch() bool {
	if a.view == nil {
		return false
	}
	k := a.view.Conversation.Kind
	return a.canSteer() && (k == "" || k == "session")
}

// branching reports whether a fork or a send again is on its way.
func (a *App) branching() bool { return a.tr.acts != nil && a.tr.acts.branching }

// branch makes a new session from this one with run, and opens it. A
// second press while one is on its way does nothing. failed, when set,
// takes the error; otherwise it shows as a toast.
func (a *App) branch(what string, run func(ctx context.Context, cl *pocket.Client) (int, error), failed func(error)) {
	acts := a.acts()
	if acts.branching {
		return
	}
	acts.branching = true
	id, view := a.current, a.view
	var made int
	a.requestWithin(2*time.Minute, what, func(ctx context.Context, cl *pocket.Client) error {
		var err error
		made, err = run(ctx, cl)
		return err
	}, func(err error) {
		acts.branching = false
		if err != nil {
			if failed != nil && a.tr.acts == acts {
				failed(err)
			} else {
				a.toast(what + ": " + err.Error())
			}
			return
		}
		if made <= 0 {
			return
		}
		if a.current == id && a.view == view {
			a.open(made)
			a.toast("Opened the new session. The original is unchanged.")
			return
		}
		a.toast(fmt.Sprintf("Session %d is ready. The original is unchanged.", made))
	})
}

// forkFrom forks the session from entry, one of Pi's finished replies.
func (a *App) forkFrom(entry int) {
	id := a.current
	a.console.Add(levelCommand, "send", fmt.Sprintf("Fork from entry %d", entry))
	a.branch("Forking from the reply", func(ctx context.Context, cl *pocket.Client) (int, error) {
		return cl.ForkFrom(ctx, id, entry, false)
	}, nil)
}

// sendAgain sends entry, one of the messages to Pi, again as it is, in a
// new session that forks just before it.
func (a *App) sendAgain(entry int) {
	id := a.current
	a.console.Add(levelCommand, "send", fmt.Sprintf("Send entry %d again", entry))
	a.branch("Sending again", func(ctx context.Context, cl *pocket.Client) (int, error) {
		return cl.Resend(ctx, id, entry, nil, nil)
	}, nil)
}

// resendDraft is the "Edit and send again" dialog's state.
type resendDraft struct {
	session, entry int
	// text is the message as the field shows it.
	text *core.Signal[string]
	// model is the model chosen; nil keeps the session's.
	model *pocket.ModelRef
	err   string
}

// startResend opens "Edit and send again" on entry, with its words.
func (a *App) startResend(entry int, words string) {
	if !a.mayBranch() {
		return
	}
	a.acts().resend = &resendDraft{session: a.current, entry: entry, text: core.NewSignal(a.ui.cx, words)}
}

// sendResend sends the dialog's message in a new session; a failure stays
// in the dialog.
func (a *App) sendResend(d *resendDraft) {
	text := d.text.GetUntracked()
	if strings.TrimSpace(text) == "" || a.branching() {
		return
	}
	d.err = ""
	model := d.model
	a.console.Add(levelCommand, "send", fmt.Sprintf("Send entry %d again, edited", d.entry))
	a.branch("Sending again", func(ctx context.Context, cl *pocket.Client) (int, error) {
		return cl.Resend(ctx, d.session, d.entry, &text, model)
	}, func(err error) { d.err = err.Error() })
}

// sessionModel names the session's model.
func (a *App) sessionModel() string {
	return firstNonEmpty(a.view.Agent.ModelName, modelID(a.view.Agent))
}

// resendModels is what the dialog's model choice shows: the model chosen,
// and the hello's models by provider, as the model chip lists them.
type resendModels struct {
	Label, Cur string
	Providers  []string
	Models     [][]resendModel
}

// resendModel is one model of the choice.
type resendModel struct{ Provider, ID, Name string }

// resendDialog is "Edit and send again": the message, editable, and the
// model to send it on.
func (a *App) resendDialog(cx *core.Scope) core.Node {
	return core.Show{When: follow(a, func() bool { return a.tr.acts != nil && a.tr.acts.resend != nil }), Then: func(cx *core.Scope) core.Node {
		d := a.tr.acts.resend
		closed := func(open bool, _ base.Reason) {
			if !open && a.tr.acts != nil && a.tr.acts.resend == d {
				a.tr.acts.resend = nil
				a.changed()
			}
		}
		empty := func() bool { return strings.TrimSpace(d.text.Get()) == "" }
		return ui.Dialog{Title: "Edit and send again", TestID: "resend-dialog", StyleFunc: workspaceui.DialogPanel(cx), Open: func() bool { return true },
			OnOpenChange: closed, Style: core.Style{Width: core.Pt(resendDialogWidth)},
			Description: "Pi gets the edited message in a new session that forks just before the original. The original stays as it is.",
			Children: []core.Node{
				ui.Input{Label: "Message", TestID: "resend-text", Multiline: true, AutoFocus: true, Value: d.text.Get, OnChange: d.text.Set,
					Disabled: follow(a, a.branching)},
				a.resendModelChoice(cx, d),
				derive(a, cx, func() string { return d.err }, func(cx *core.Scope, err string) core.Node {
					if err == "" {
						return nil
					}
					return workspaceui.Banner{Tone: workspaceui.Danger, Icon: lucide.CircleAlert, Text: "Could not send it again: " + err}
				}),
			},
			Footer: []core.Node{
				ui.Button{Text: "Cancel", Variant: ui.ButtonSecondary, OnPress: func() { closed(false, 0) }},
				ui.Button{Text: "Send in a new session", Variant: ui.ButtonPrimary, TestID: "resend-send", Disabled: empty,
					Busy: follow(a, a.branching), BusyLabel: "Sending…", OnPress: a.on(func() { a.sendResend(d) })},
			}}
	}}
}

// resendModelChoice picks the model the edited message goes to: the
// session's, or another of the hello's, under its provider.
func (a *App) resendModelChoice(cx *core.Scope, d *resendDraft) core.Node {
	return derive(a, cx, func() resendModels {
		m := resendModels{Label: "Model: this session's (" + a.sessionModel() + ")"}
		if d.model != nil {
			m.Cur = d.model.Provider + "/" + d.model.ModelID
			m.Label = "Model: " + d.model.ModelID
		}
		if a.hello == nil {
			return m
		}
		at := map[string]int{}
		for _, md := range a.hello.Models {
			i, ok := at[md.Provider]
			if !ok {
				i = len(m.Providers)
				at[md.Provider] = i
				m.Providers = append(m.Providers, md.Provider)
				m.Models = append(m.Models, nil)
			}
			name := firstNonEmpty(md.Name, md.ID)
			if m.Cur == md.Provider+"/"+md.ID {
				m.Label = "Model: " + name
			}
			m.Models[i] = append(m.Models[i], resendModel{Provider: md.Provider, ID: md.ID, Name: name})
		}
		return m
	}, func(cx *core.Scope, m resendModels) core.Node {
		same := m.Cur == ""
		items := []core.Node{ui.MenuItem{Text: "This session's model", Checked: func() bool { return same },
			OnSelect: a.on(func() { d.model = nil })}}
		if len(m.Providers) > 0 {
			items = append(items, ui.MenuSeparator{})
		}
		for i, prov := range m.Providers {
			var models []core.Node
			for _, md := range m.Models[i] {
				ref := pocket.ModelRef{Provider: md.Provider, ModelID: md.ID}
				checked := m.Cur == md.Provider+"/"+md.ID
				models = append(models, ui.MenuItem{Text: md.Name, Checked: func() bool { return checked },
					OnSelect: a.on(func() { d.model = &ref })})
			}
			items = append(items, ui.Submenu{Text: prov, Back: "Model", Children: models})
		}
		return row(ui.Menu{Label: "Model", TestID: "resend-model",
			Trigger: ui.Button{Text: m.Label, Icon: lucide.Brain, Variant: ui.ButtonSecondary, Size: ui.SizeSmall}, Children: items})
	})
}

// messageActions is the menu of a message to Pi: edit it and send it
// again, or send it again as it is, each in a new session.
func (a *App) messageActions(entry int, words string) core.Node {
	label := fmt.Sprintf("Message actions for entry %d", entry)
	return ui.Menu{Label: label, TestID: fmt.Sprintf("message-actions-%d", entry),
		Trigger: ui.Button{Icon: lucide.Ellipsis, Label: label, Variant: ui.ButtonGhost, Size: ui.SizeSmall},
		Children: []core.Node{
			ui.MenuItem{Text: "Edit and send again…", Icon: lucide.Pencil, Disabled: follow(a, a.branching),
				OnSelect: a.on(func() { a.startResend(entry, words) })},
			ui.MenuItem{Text: "Send again", Icon: lucide.Repeat, Disabled: follow(a, a.branching),
				OnSelect: a.on(func() { a.sendAgain(entry) })},
		}}
}

// forkButton forks the session from one of Pi's replies.
func (a *App) forkButton(entry int) core.Node {
	return core.View{Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd}, Children: []core.Node{
		ui.IconButton{Icon: lucide.GitFork, Label: "Fork from here", TestID: fmt.Sprintf("fork-%d", entry),
			Tooltip:  func() string { return "Fork from here: a new session with everything up to this reply" },
			Disabled: follow(a, a.branching), OnPress: a.on(func() { a.forkFrom(entry) })},
	}}
}

// forkable reports whether a text row of an assistant message is where
// "Fork from here" goes: the last words of one of Pi's finished replies
// (not one that stopped to call tools, which would leave the fork waiting
// for their results).
func forkable(it *item) bool {
	e := it.entry
	if it.kind != itemText || e == nil || e.Kind != "assistant" || e.StopReason == "toolUse" || e.Partial {
		return false
	}
	for _, b := range e.Blocks[it.block+1:] {
		if b.Type == "text" && strings.TrimSpace(b.Text) != "" {
			return false
		}
	}
	return true
}

// fullRead is an entry read in full: on its way, failed, or read.
type fullRead struct {
	busy  bool
	err   string
	entry *pocket.Entry
}

// fullState says where reading an entry in full stands.
func (a *App) fullState(id int) (busy bool, err string, e *pocket.Entry) {
	if a.tr.acts == nil || id == 0 {
		return false, "", nil
	}
	if f := a.tr.acts.full[id]; f != nil {
		return f.busy, f.err, f.entry
	}
	return false, "", nil
}

// readFull reads entries the view sent shortened in full, for this visit.
func (a *App) readFull(ids ...int) {
	acts, id := a.acts(), a.current
	for _, entry := range ids {
		if entry == 0 {
			continue
		}
		if f := acts.full[entry]; f != nil && (f.busy || f.entry != nil) {
			continue
		}
		f := &fullRead{busy: true}
		acts.full[entry] = f
		var got *pocket.Entry
		a.request("Reading the entry in full", func(ctx context.Context, cl *pocket.Client) error {
			var err error
			got, err = cl.FullEntry(ctx, id, entry)
			return err
		}, func(err error) {
			f.busy = false
			if err != nil {
				f.err = err.Error()
				return
			}
			f.entry = got
		})
	}
}

// callInFull is a call and its result as the visit has them: whole once
// read in full. read lists the entries still to read (the message whose
// call's arguments, and the result whose text, the view sent shortened),
// busy says they are being read, and err what failed.
func (a *App) callInFull(cl call) (b pocket.Block, result *pocket.Entry, read []int, busy bool, err string) {
	b, result = cl.block, cl.result
	note := func(id int) {
		on, e, full := a.fullState(id)
		switch {
		case full != nil:
			return
		case on:
			busy = true
		case e != "":
			err = e
		}
		read = append(read, id)
	}
	if len(b.Clipped) > 0 && cl.entry != 0 {
		if _, _, full := a.fullState(cl.entry); full != nil {
			for _, fb := range full.Blocks {
				if fb.ID == b.ID {
					b = fb
				}
			}
		} else {
			note(cl.entry)
		}
	}
	if result != nil && result.Clipped > 0 {
		if _, _, full := a.fullState(result.ID); full != nil {
			result = full
		} else {
			note(result.ID)
		}
	}
	return b, result, read, busy, err
}

// showAll is the line under an entry the view sent shortened: Show all,
// reading it, or what failed with Try again.
func (a *App) showAll(cx *core.Scope, testID string, busy bool, err string, read func()) core.Node {
	switch {
	case busy:
		return row(ui.Spinner{Size: trMarkSize}, muted(cx, "Reading it in full…"))
	case err != "":
		return row(toned(cx, "Could not read it in full: "+err, workspaceui.Danger),
			ui.Button{Text: "Try again", Variant: ui.ButtonSecondary, Size: ui.SizeSmall, OnPress: a.on(read)})
	}
	return row(muted(cx, "Shortened."), ui.Button{Text: "Show all", TestID: testID, Variant: ui.ButtonSecondary, Size: ui.SizeSmall, OnPress: a.on(read)})
}

// pictureKey names one image of an entry.
type pictureKey struct{ entry, i int }

// entryPicture is an image of a message: on its way, failed, or decoded.
type entryPicture struct {
	busy bool
	err  string
	src  core.ImageSource
}

// The states of an image as a row shows it.
const (
	pictureMissing = iota
	pictureLoading
	pictureReady
	pictureFailed
)

// pictureValue is what a row shows of one image.
type pictureValue struct {
	I, State int
	Err      string
}

// picturesOf says where each image of entry stands.
func (a *App) picturesOf(entry, n int) []pictureValue {
	out := make([]pictureValue, n)
	for i := range out {
		out[i] = pictureValue{I: i}
		if a.tr.acts == nil {
			continue
		}
		switch p := a.tr.acts.pictures[pictureKey{entry, i}]; {
		case p == nil:
		case p.busy:
			out[i].State = pictureLoading
		case p.err != "":
			out[i].State, out[i].Err = pictureFailed, p.err
		default:
			out[i].State = pictureReady
		}
	}
	return out
}

// maxPicturePixels is the most pixels an image of the transcript decodes
// to.
const maxPicturePixels = 16_000_000

// loadPicture reads and decodes an image of a message away from the UI
// thread, once for the visit.
func (a *App) loadPicture(k pictureKey) {
	acts, id := a.acts(), a.current
	if p := acts.pictures[k]; p != nil && (p.busy || p.err == "") {
		return
	}
	p := &entryPicture{busy: true}
	acts.pictures[k] = p
	var src core.ImageSource
	a.request(fmt.Sprintf("Loading image %d of entry %d", k.i+1, k.entry), func(ctx context.Context, cl *pocket.Client) error {
		data, err := cl.EntryImage(ctx, id, k.entry, k.i)
		if err != nil {
			return err
		}
		src, err = decodePicture(data)
		return err
	}, func(err error) {
		p.busy = false
		if err != nil {
			p.err = err.Error()
			return
		}
		p.src = src
	})
}

// decodePicture decodes an image's bytes to pixels, of at most
// maxPicturePixels.
func decodePicture(data []byte) (core.ImageSource, error) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return core.ImageSource{}, fmt.Errorf("this image's format cannot be shown here")
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > maxPicturePixels {
		return core.ImageSource{}, fmt.Errorf("the image is larger than 16 million pixels")
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return core.ImageSource{}, fmt.Errorf("the image could not be read: %v", err)
	}
	return core.ImageSource{Pixels: toRGBA(img)}, nil
}

// pictureSource is a decoded image's pixels.
func (a *App) pictureSource(k pictureKey) core.ImageSource {
	if a.tr.acts != nil {
		if p := a.tr.acts.pictures[k]; p != nil {
			return p.src
		}
	}
	return core.ImageSource{}
}

// The images' geometry: a thumbnail's side, and the most the larger view
// shows.
const (
	thumbSide         core.Points = 96
	pictureWide       core.Points = 960
	pictureTall       core.Points = 640
	resendDialogWidth core.Points = 560
)

// pictures are a message's images as thumbnails; one pressed shows larger.
// The images not read yet start loading after the frame.
func (a *App) pictures(cx *core.Scope, entry int, ps []pictureValue) core.Node {
	colors := ui.ColorsOf(cx)
	var thumbs []core.Node
	for _, p := range ps {
		k := pictureKey{entry, p.I}
		name := fmt.Sprintf("Image %d of %d", p.I+1, len(ps))
		box := core.Style{Width: core.Pt(thumbSide), Height: core.Pt(thumbSide), CornerRadius: ui.RadiusControl, Overflow: core.Hidden}
		testID := fmt.Sprintf("picture-%d-%d", entry, p.I)
		switch p.State {
		case pictureMissing:
			a.post(func() { a.loadPicture(k) })
			fallthrough
		case pictureLoading:
			thumbs = append(thumbs, ui.Skeleton{Lines: 1, Label: "Loading " + strings.ToLower(name[:1]) + name[1:], TestID: testID, Style: box})
		case pictureFailed:
			err := p.Err
			thumbs = append(thumbs, core.View{TestID: testID, Style: box.Merge(core.Style{BorderWidth: 1, Padding: core.All(workspaceui.SpaceXS), Gap: workspaceui.SpaceXS,
				AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}),
				StyleFunc: func() core.Style { return core.Style{BorderColor: colors.Border()} },
				Children: []core.Node{
					ui.Tooltip{Text: name + ": " + err, Trigger: row(ui.Icon(lucide.ImageOff, trMarkSize, colors.Danger), toned(cx, "Not loaded", workspaceui.Danger))},
					ui.Button{Text: "Try again", Label: "Try again: " + name, Variant: ui.ButtonSecondary, Size: ui.SizeSmall, OnPress: a.on(func() { a.loadPicture(k) })},
				}})
		default:
			thumbs = append(thumbs, base.Button{Label: name, TestID: testID, OnPress: func(core.PressEvent) { a.acts().viewing = &k; a.changed() },
				Style: box.Merge(core.Style{BorderWidth: 1, Cursor: core.CursorPointer}),
				StyleFunc: func() core.Style {
					return core.Style{BorderColor: colors.Border(), Hover: &core.Style{BorderColor: colors.Accent()}, FocusVisible: ui.FocusRing(cx, 2)}
				},
				Children: []core.Node{core.Image{Source: a.pictureSource(k), Label: name, ResizeMode: core.Cover, FadeDuration: time.Nanosecond,
					Style: core.Style{Width: core.Pct(100), Height: core.Pct(100)}}}})
		}
	}
	return core.View{TestID: fmt.Sprintf("pictures-%d", entry), Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: workspaceui.SpaceS}, Children: thumbs}
}

// pictureShown is the image the larger view shows, when On.
type pictureShown struct {
	On  bool
	Key pictureKey
}

// pictureDialog shows a message's image larger.
func (a *App) pictureDialog(cx *core.Scope) core.Node {
	return derive(a, cx, func() pictureShown {
		if a.tr.acts == nil || a.tr.acts.viewing == nil {
			return pictureShown{}
		}
		return pictureShown{On: true, Key: *a.tr.acts.viewing}
	}, func(cx *core.Scope, v pictureShown) core.Node {
		if !v.On {
			return nil
		}
		acts, k := a.tr.acts, v.Key
		closed := func(open bool, _ base.Reason) {
			if !open && a.tr.acts == acts {
				acts.viewing = nil
				a.changed()
			}
		}
		name := fmt.Sprintf("Image %d", k.i+1)
		return ui.Dialog{Title: name, TestID: "picture-dialog", StyleFunc: workspaceui.DialogPanel(cx), Open: func() bool { return true }, OnOpenChange: closed,
			Footer: []core.Node{ui.Button{Text: "Close", Variant: ui.ButtonSecondary, OnPress: func() { closed(false, 0) }}},
			Children: []core.Node{core.Image{TestID: "picture-large", Source: a.pictureSource(k), Label: name, ResizeMode: core.ScaleDown, FadeDuration: time.Nanosecond,
				Style: core.Style{Width: core.Pt(pictureWide), MaxWidth: core.Pct(100), Height: core.Pt(pictureTall)}}}}
	})
}

// tryLimitNow makes the run that waits for its provider's limit try now.
// The server takes one try each 30 seconds: a press it ignores says so.
func (a *App) tryLimitNow() {
	acts, id := a.acts(), a.current
	if acts.retrying || !a.canSteer() {
		return
	}
	acts.retrying = true
	var ok bool
	a.console.Add(levelCommand, "send", "Try now")
	a.request("Trying now", func(ctx context.Context, cl *pocket.Client) error {
		var err error
		ok, err = cl.RetryLimit(ctx, id)
		return err
	}, func(err error) {
		acts.retrying = false
		switch {
		case err != nil:
			a.toast("Try now: " + err.Error())
		case !ok:
			a.toast("Already trying: wait a moment.")
		}
	})
}

// The team_memory tool (pi-pocket-team's team-web names its calls by their
// action: "save agent lesson" and the rest).
var memoryLabels = map[string]string{
	"add":    "save agent lesson",
	"update": "change agent lesson",
	"remove": "forget agent lesson",
	"list":   "list agent lessons",
}

// callName is how a call is named: its tool's name, or what the module
// whose tool it is calls it.
func callName(b pocket.Block) string {
	if b.Name == "team_memory" {
		if l, ok := memoryLabels[stringArg(b, "action")]; ok {
			return l
		}
		return "agent lessons"
	}
	return b.Name
}

// callKind is what a call did, for a run's title: its tool's name, or what
// the module sums it up as.
func callKind(b pocket.Block) string {
	if b.Name == "team_memory" {
		if stringArg(b, "action") == "list" {
			return "checked agent lessons"
		}
		return "proposed agent lesson"
	}
	return b.Name
}

// memorySubject is what a team_memory call works on: the agent, the
// lesson's id and its text.
func memorySubject(b pocket.Block) string {
	var parts []string
	if s := stringArg(b, "agent"); s != "" {
		parts = append(parts, s)
	}
	if s := stringArg(b, "id"); s != "" {
		parts = append(parts, "["+s+"]")
	}
	if s := stringArg(b, "text"); s != "" {
		parts = append(parts, s)
	}
	return strings.Join(parts, " ")
}
