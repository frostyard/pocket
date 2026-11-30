// Command pocket-nsgo is Pocket's window on NSGo and frostui's
// workspaceui kit: its state, which belongs to NSGo's engine goroutine
// (the UI thread), and the views that draw it.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"

	"github.com/frostyard/pocket/internal/config"
	"github.com/frostyard/pocket/internal/github"
	"github.com/frostyard/pocket/internal/pocket"
)

// Notifier shows desktop notifications.
type Notifier interface {
	Notify(title, body string, onClick func())
}

// SaveFileOptions describes the destination dialog without native UI dependencies.
type SaveFileOptions struct {
	Name, Title, Filter string
	Extensions          []string
}

// Options are what the program gives the app.
type Options struct {
	PickFiles func(context.Context) ([]string, error)
	// SaveFile runs on a worker; it presents a save dialog and writes only the chosen path.
	SaveFile func(context.Context, SaveFileOptions, []byte) (bool, error)
	Version  string
	// Post runs a function on the UI thread; safe from any goroutine.
	Post   func(func())
	Store  *config.Store
	Creds  config.Credentials
	Notify Notifier
	Quit   func()
	Raise  func()
	Badge  func(int)
	// OpenURL opens a web address; nil opens it with the desktop's handler.
	OpenURL func(string) error
	// Web shows artifacts' pages inside the window; nil opens them in the
	// browser.
	Web WebPane
	// After runs a function on the UI thread after a while; nil uses
	// time.AfterFunc and Post. Tests give a clock of their own.
	After func(time.Duration, func())
	// Now is the clock; nil is time.Now.
	Now func() time.Time
	// TimeZone gives the device's IANA zone, or empty when it is unknown.
	TimeZone func() string
	// GitHub gives a client on a token leased for a resource owner, the
	// token's generation and the release the job calls with defer;
	// GitHubAuth is the Pocket App's sign-in (ADR-0010). Both nil turn
	// Approve + merge off.
	GitHub     func(ctx context.Context, owner string) (*github.Client, int, func(), error)
	GitHubAuth GitHubAuth

	// ready, when set, is given the App before the window first draws
	// (the tests' fixtures).
	ready func(*App)
}

// App is the window's state.
type App struct {
	plan         *planPage
	newPlan      *newPlanDraft
	files        *sessionFiles
	running      *runningState
	background   *backgroundState
	scheduleForm *scheduleForm
	scheduleBusy bool
	browser      *browserWatch
	opts         Options
	post         func(func())
	settings     config.Settings
	derived      *derived

	// browserAgreed holds the sessions, under a sign-in, whose browser the
	// owner agreed to drive (takeBrowserControl).
	browserAgreed map[browserVisit]bool

	console *console
	conn    connection

	signIn signIn
	link   link

	// accountLife ends when the account resets: it cancels what waits on the
	// person rather than the network (a file picker, a save dialog), which
	// has no deadline of its own (#148).
	accountLife accountLife

	focused bool
	started bool

	// What the server said.
	hello              *pocket.Hello
	sessions           []pocket.Session
	sessionListVersion uint64
	sessionEdits       map[sessionEditKey]bool
	byID               map[int]*pocket.Session
	// skew is the server's clock minus ours.
	skew time.Duration

	// The session shown (0 for none) and its view.
	current int
	view    *pocket.View
	// loading is the session asked for whose view has not come yet.
	loading int

	details *sessionDetails
	// owner is a session's owner controls (session_owner.go).
	owner   sessionOwner
	team    team
	desk    desk
	core    *coreMemory
	lessons lessons
	wiki    wiki
	arts    artifacts
	terms   terms
	// gh is Approve + merge (merge.go); a sign-out keeps it.
	gh ghState
	// peeks are live summaries of the sessions that wait or work.
	peeks   map[int]*pocket.Peek
	peekIDs []int
	peekSeq int
	// asksSeen are the Desk asks already known, so only new ones notify.
	asksSeen map[string]bool

	inboxSel   string
	deskFile   *deskFile
	threadSel  string
	closedOpen bool
	// motionLane is the lane In motion's filter keeps, "" for all, and
	// motionFilter the words it filters by, which motionFilterText, the
	// field's text, mirrors; motionFilterRef is the field.
	motionLane       string
	motionFilter     string
	motionFilterText *core.Signal[string]
	motionFilterRef  *core.Ref
	boardDoneOpen    bool

	// selected is what the sidebar shows chosen: "s:<id>", "a:<agent>",
	// or "" for the overview.
	selected string

	filter string

	sessionOp       *sessionOperation
	newSessionDraft *newSessionDraft
	tr              transcript
	composer        composer
	// account is the server and user the window shows; pins, seen marks,
	// the last session and the composer's drafts belong to it. Empty when
	// nobody is signed in, or before the server says who it is.
	account accountKey

	notified      map[string]time.Time
	notifiedTimer bool
	notes         notes
	prefs         prefs
	badge         int

	pendingToasts []string
	agentDraft    agentTask
	lastOpen      int
	focusComposer bool

	// ui is what the NSGo views keep: the scope, the revision every
	// change bumps, and the window's dialogs (root.go).
	ui uiState
}

// Start connects with the kept sign-in, or shows the sign-in screen.
func (a *App) Start() {
	a.post(func() {
		a.started = true
		a.startGitHub()
		server := a.settings.Server
		if server == "" {
			return
		}
		token, err := a.opts.Creds.Token(server)
		if err != nil {
			a.signIn.err = "Reading the keyring: " + err.Error()
			return
		}
		if token == "" {
			return
		}
		a.connect(server, token)
	})
}

// Close stops the link and keeps the layout.
func (a *App) Close() {
	a.stopBrowserWatch()
	a.closeTerminals()
	a.disconnect()
	a.link.client = nil
	a.closeGitHub()
	if p := a.accountPrefs(); p != nil {
		p.LastSession = ""
		if a.current != 0 {
			p.LastSession = fmt.Sprint(a.current)
		}
	}
	a.saveSettings()
}

// SetFocused tells the app whether its window has the focus: the server
// then lets notifications through for the session it shows.
func (a *App) SetFocused(focused bool) {
	if a.focused == focused {
		return
	}
	a.focused = focused
	if focused && a.current != 0 {
		a.markSeen(a.current)
	}
	if a.link.client == nil {
		return
	}
	tab := a.link.tab
	a.request("Telling the server the window "+map[bool]string{true: "shows", false: "is hidden"}[focused],
		func(ctx context.Context, c *pocket.Client) error { return c.Visibility(ctx, tab, focused) }, func(error) {})
}

func (a *App) saveSettings() {
	if err := a.opts.Store.Save(a.settings); err != nil {
		a.console.Add(levelWarn, "app", "Saving settings: "+err.Error())
	}
}

// accountKey names the account the window shows: a server's base URL and
// the user signed in to it. A conversation ID is that server's, so pins,
// seen marks, the last session and the composer's drafts belong to the key.
type accountKey struct {
	server, user string
}

// set reports whether the key names an account: without one, nobody is
// signed in, or the server has not said who it is yet.
func (k accountKey) set() bool { return k.server != "" && k.user != "" }

// accountPrefs is what the settings keep for the account shown, or nil
// when there is none. A write through it does nothing without an account.
// Find the entry again on each use: adding an account may move the slice.
func (a *App) accountPrefs() *config.AccountPrefs {
	if !a.account.set() {
		return nil
	}
	return a.settings.Account(a.account.server, a.account.user)
}

// adoptAccount makes the account the stream's hello names the one the
// window shows, and takes back what belongs to it: its pins, seen marks and
// last session, and its drafts. The first hello of an account also moves
// the pins, seen marks and last session that older Pockets kept for the
// whole file, when they are this server's.
func (a *App) adoptAccount(user string) {
	key := a.account
	if a.link.client != nil {
		key = accountKey{server: a.link.client.Base.String(), user: user}
	}
	if key == a.account {
		return
	}
	a.account = key
	a.invalidateDerived()
	if !key.set() {
		return
	}
	p, made := a.settings.EnsureAccount(key.server, key.user)
	if made {
		a.migrateLegacyPrefs(p)
		a.saveSettings()
	}
	a.composer.adopt(key)
}

// leaveOtherAccount ends the account the window shows when a hello on the
// same sign-in names another user, as a sign-out would: the drafts, an
// unacknowledged send among them, go aside for the account they belong to,
// the session shown and everything else the server said are forgotten, and
// a copy of the client replaces it, so that no answer to a request of the
// account left reaches the new one (requestWithin compares the client). It
// reports whether it ended one.
func (a *App) leaveOtherAccount(user string) bool {
	if !a.account.set() || a.link.client == nil {
		return false
	}
	if (accountKey{server: a.link.client.Base.String(), user: user}) == a.account {
		return false
	}
	a.console.Add(levelWarn, "link", "This sign-in now names another user; showing that user's sessions from the start")
	client := *a.link.client
	// The artifact page and its sign-in cookie are the old user's.
	a.signOutWeb()
	a.reset()
	a.link.client = &client
	return true
}

// migrateLegacyPrefs moves the pins, seen marks and last session that Pocket
// kept before settings belonged to accounts into p, when they are p's
// server's. Another server never sees them.
func (a *App) migrateLegacyPrefs(p *config.AccountPrefs) {
	if !a.settings.ClaimLegacy() {
		return
	}
	base, err := pocket.ParseServer(a.settings.LegacyServer)
	if err != nil || base.String() != p.Server {
		return
	}
	p.Pinned, p.Seen, p.LastSession = a.settings.Pinned, a.settings.Seen, a.settings.LastSession
	a.settings.Pinned, a.settings.Seen, a.settings.LastSession = nil, nil, ""
	a.settings.LegacyServer = ""
}

// reset forgets what the server said, as after signing out.
func (a *App) reset() {
	a.running, a.background, a.scheduleForm = nil, nil, nil
	a.files = nil
	a.scheduleBusy = false
	a.invalidateDerived()
	a.stopBrowserWatch()
	// An unacknowledged send becomes a draft of its session, and the drafts
	// and history stay with the account they belong to until it signs in
	// again.
	a.composer.resetRequests()
	a.composer.stash()
	a.account = accountKey{}
	a.tr = transcript{}
	a.sessionOp = nil
	a.newSessionDraft = nil
	a.plan, a.newPlan = nil, nil
	a.hello = nil
	a.notified = map[string]time.Time{}
	a.notes.reset()
	a.sessionEdits = nil
	a.sessions = nil
	a.byID = map[int]*pocket.Session{}
	a.view = pocket.NewView()
	a.current, a.loading = 0, 0
	a.team = team{}
	a.details = nil
	a.desk = desk{}
	a.deskFile = nil
	a.closeTerminals()
	a.core = nil
	a.lessons, a.wiki, a.arts, a.terms = lessons{}, wiki{}, artifacts{}, terms{}
	a.peeks, a.peekIDs, a.asksSeen = map[int]*pocket.Peek{}, nil, nil
	a.selected = ""
	a.accountLife.end()
	// The rename dialog names a session of this account: the next one's
	// session of the same ID is another conversation (#146).
	a.ui.renaming = nil
	a.setBadge(0)
}

// signedIn reports whether the app has a server to show.
func (a *App) signedIn() bool { return a.link.client != nil }

// serverNow is the server's clock.
func (a *App) serverNow() time.Time { return a.opts.Now().Add(a.skew) }

// handle applies one event of the stream.
func (a *App) handle(ev pocket.Event) {
	a.invalidateDerived()
	defer a.invalidateDerived()
	if a.link.switching != 0 {
		switch ev.Name {
		case "view", "chat", "notes", "presence", "browser", "missing":
			return // about the session left
		}
	}
	switch ev.Name {
	case "hello":
		var h pocket.Hello
		if !a.decode(ev, &h) {
			return
		}
		// Before anything of the new hello is kept: a hello that names
		// another user ends the account the window showed.
		changed := a.leaveOtherAccount(h.User.ID)
		a.hello = &h
		a.link.streamID = h.Connection
		a.link.failures = 0
		// Before the last session is restored: the account decides which
		// pins, seen marks and drafts the window shows.
		a.adoptAccount(h.User.ID)
		if h.Server.Now != 0 {
			a.skew = time.UnixMilli(int64(h.Server.Now)).Sub(a.opts.Now())
		}
		first := a.conn.State == connConnecting
		a.conn.State, a.conn.Reason = connConnected, ""
		a.console.Addf(levelInfo, "link", "Connected as %s to Pi Pocket %s", h.User.Name, h.Server.PocketVersion)
		if !a.focused {
			tab := a.link.tab
			a.request("Telling the server the window is hidden",
				func(ctx context.Context, c *pocket.Client) error { return c.Visibility(ctx, tab, false) }, func(error) {})
		}
		a.peekIDs = nil // a new connection watches nothing yet
		a.loadDesk()
		a.loadCoreMemory()
		a.loadWiki()
		a.loadTerminals()
		a.loadSessionIdentity()
		a.loadShiftGoal()
		a.loadRunning()
		a.loadTeam()
		if a.arts.loaded || a.arts.loading {
			a.loadArtifacts()
		}
		if first || changed {
			last := ""
			if p := a.accountPrefs(); p != nil {
				last = p.LastSession
			}
			if a.current == 0 && last != "" {
				var id int
				if _, err := fmt.Sscan(last, &id); err == nil && id != 0 {
					a.loading = id
				}
			}
		}
		// A session chosen before hello can differ from the one the stream
		// URL named. Switch the open connection to the chosen session.
		if a.current != a.link.named {
			a.switchTo(a.current)
		}
	case "pip":
		var pip *struct {
			ID int `json:"id"`
		}
		if a.decode(ev, &pip) {
			if pip == nil {
				a.core = nil
			} else if a.core == nil || a.core.pip != pip.ID {
				a.core = &coreMemory{pip: pip.ID}
				a.loadCoreMemory()
			}
		}
	case "memory":
		a.loadCoreMemory()
	case "sessions":
		var list []pocket.Session
		if !a.decode(ev, &list) {
			return
		}
		a.setSessions(list)
	case "switched":
		var s struct {
			Seq int `json:"seq"`
		}
		if a.decode(ev, &s) && s.Seq == a.link.switchSeq {
			a.link.switching = 0
		}
	case "view":
		var u pocket.ViewUpdate
		if !a.decode(ev, &u) {
			return
		}
		if u.Conversation.ID != a.current {
			return
		}
		if err := a.view.Apply(&u); err != nil {
			a.console.Add(levelWarn, "link", "The session's view fell out of step; opening it again")
			a.reconnectNow()
			return
		}
		if a.loading == a.current {
			a.loading = 0
		}
		a.tr.viewChanged(a)
	case "peek":
		var p pocket.Peek
		if a.decode(ev, &p) && p.ConversationID != 0 {
			a.peeks[p.ConversationID] = &p
		}
	case "missing":
		var m struct {
			ConversationID int    `json:"conversationId"`
			Message        string `json:"message"`
		}
		if a.decode(ev, &m) && m.ConversationID == a.current {
			a.console.Add(levelWarn, "link", "Session gone: "+m.Message)
			a.open(0)
		}
	case "embedder-notify", "desktop-notify":
		var n pocket.Notification
		if a.decode(ev, &n) {
			a.notify(n)
		}
	case "notice":
		var n struct {
			Level   string `json:"level"`
			Message string `json:"message"`
		}
		if a.decode(ev, &n) {
			level := levelInfo
			switch n.Level {
			case "warning":
				level = levelWarn
			case "error":
				level = levelError
			}
			a.console.Add(level, "server", n.Message)
			a.toast(n.Message)
		}
	case "models":
		var models []pocket.Model
		if a.decode(ev, &models) && a.hello != nil {
			a.hello.Models = models
		}
	case "users":
		var users []pocket.User
		if a.decode(ev, &users) && a.hello != nil {
			a.hello.Users = users
		}
	case "ext":
		var x struct {
			Module string          `json:"module"`
			Event  string          `json:"event"`
			Data   json.RawMessage `json:"data"`
		}
		if !a.decode(ev, &x) {
			return
		}
		switch x.Module {
		case "team":
			switch x.Event {
			case "identity":
				var changed struct {
					ConversationID int `json:"conversationId"`
				}
				if json.Unmarshal(x.Data, &changed) == nil && changed.ConversationID == a.current {
					a.loadSessionIdentity()
				}
			case "memory":
				a.loadMemory()
			default:
				a.loadTeam()
			}
		case "homewiki":
			a.loadWiki()
		case "terminal":
			if x.Event == "terminals" {
				a.terminalsChanged(x.Data)
			}
		case "desk":
			a.deskChanged()
		case "night-shift":
			var changed struct {
				Conversation int `json:"conversation"`
			}
			if x.Event == "changed" && json.Unmarshal(x.Data, &changed) == nil && changed.Conversation == a.current {
				a.loadShiftGoal()
			}
			if a.desk.board != nil {
				a.loadBoard()
			}
		}
	case "closing":
		a.console.Add(levelWarn, "link", "The server is stopping")
	}
}

func (a *App) decode(ev pocket.Event, v any) bool {
	if err := pocket.Decode(ev.Data, v); err != nil {
		var drift *json.UnmarshalTypeError
		if errors.As(err, &drift) {
			// One field in an unexpected shape: use the rest.
			a.console.Addf(levelWarn, "link", "The server's %s event has a field Pocket does not read: %v", ev.Name, err)
			return true
		}
		a.console.Addf(levelDebug, "link", "Reading %s: %v", ev.Name, err)
		return false
	}
	return true
}

// setSessions takes a new session list.
func (a *App) setSessions(list []pocket.Session) {
	a.sessionListVersion++
	a.invalidateDerived()
	a.sessions = list
	a.byID = make(map[int]*pocket.Session, len(list))
	for i := range list {
		a.byID[list[i].ID] = &a.sessions[i]
	}
	if a.loading != 0 && a.current == 0 {
		if _, ok := a.byID[a.loading]; ok {
			a.open(a.loading)
		} else {
			a.loading = 0
		}
	}
	if a.current != 0 && a.focused {
		a.markSeen(a.current)
	}
	a.watchPeeks()
}

func (a *App) setBadge(n int) {
	if n == a.badge {
		return
	}
	a.badge = n
	if a.opts.Badge != nil {
		a.opts.Badge(n)
	}
}

// open shows session id (0 for the overview).
func (a *App) open(id int) {
	if id == a.current && id != 0 {
		a.selected = sessionKey(id)
		return
	}
	a.stopBrowserWatch()
	a.current = id
	a.background, a.scheduleForm = nil, nil
	a.files = nil
	a.details = nil
	a.view = pocket.NewView()
	a.tr = transcript{}
	a.composer.reset(id)
	if id == 0 {
		a.selected = ""
		a.loading = 0
	} else {
		a.selected = sessionKey(id)
		a.loading = id
		a.markSeen(id)
	}
	a.switchTo(id)
	a.loadSessionIdentity()
	a.loadShiftGoal()
	if p := a.accountPrefs(); p != nil {
		p.LastSession = ""
		if id != 0 {
			p.LastSession = fmt.Sprint(id)
		}
	}
}

// goPlace shows one of the window's places: x:inbox, x:motion, x:board,
// x:numbers and the rest (places, in sidebar.go).
func (a *App) goPlace(key string) {
	if a.current != 0 {
		a.open(0)
	}
	a.selected = key
	switch key {
	case "x:inbox":
		a.ghPreviewReady()
	case "x:motion":
		a.loadRunning()
		a.desk.seenPending, a.desk.seenReady = true, false
		if a.desk.on {
			a.loadDesk()
		}
	case "x:board":
		if a.desk.on {
			a.loadBoard()
		}
	case "x:team":
		a.loadMemory()
	case "x:wiki":
		a.loadWiki()
	case "x:artifacts":
		a.loadArtifacts()
	case "x:terminal":
		a.loadTerminals()
	}
}

// openAgent shows an agent's page.
func (a *App) openAgent(id string) {
	a.open(0)
	a.selected = agentKey(id)
}

// markSeen notes that the person saw session id as it is now.
func (a *App) markSeen(id int) {
	a.invalidateDerived()
	p := a.accountPrefs()
	if p == nil {
		return
	}
	if p.Seen == nil {
		p.Seen = map[string]int64{}
	}
	p.Seen[fmt.Sprint(id)] = a.serverNow().UnixMilli()
}

// state is what a session's row says, as the web app's stateMark.
type state int

const (
	stateSeen state = iota
	stateFresh
	stateFailed
	stateWorking
	stateLimited
	stateWaiting
)

func (a *App) computeState(s *pocket.Session) state {
	// The open session's view comes before the list (which the server
	// sends at most every 400 ms): trust it for that one.
	if s.ID == a.current && a.view.Conversation.ID == s.ID && a.loading != s.ID {
		live := *s
		live.Busy = a.view.Live.Busy
		live.Waiting = len(a.view.Approvals) > 0 || (s.Approval != nil && s.Approval.ConversationID != s.ID)
		s = &live
	}
	switch {
	case s.Waiting:
		return stateWaiting
	case s.Limited != 0:
		return stateLimited
	case s.Working():
		return stateWorking
	}
	var seen pocket.Millis
	if p := a.accountPrefs(); p != nil {
		seen = pocket.Millis(p.Seen[fmt.Sprint(s.ID)])
	}
	unseen := s.EndedAt != 0 && s.EndedAt > seen && a.serverNow().Sub(s.EndedAt.Time()) < 30*24*time.Hour
	if s.Failed && (unseen || seen == 0) {
		return stateFailed
	}
	if unseen && s.ID != a.current {
		return stateFresh
	}
	return stateSeen
}

// sessionFromURL reads the session of a notification's address (/s/12).
func sessionFromURL(u string) int {
	rest, ok := strings.CutPrefix(u, "/s/")
	if !ok {
		return 0
	}
	var id int
	if _, err := fmt.Sscan(rest, &id); err != nil {
		return 0
	}
	return id
}

// request runs fn against the server on a goroutine and hands its error
// to done on the UI thread (done may be nil). A failure is logged to the
// console under what, and shown as a toast when done is nil.
func (a *App) request(what string, fn func(ctx context.Context, c *pocket.Client) error, done func(error)) {
	a.requestWithin(30*time.Second, what, fn, done)
}

// accountLife is a context that lasts as long as the account the window
// shows.
type accountLife struct {
	ctx    context.Context
	cancel context.CancelFunc
}

// context is the account's context, made when first asked for.
func (l *accountLife) context() context.Context {
	if l.ctx == nil {
		l.ctx, l.cancel = context.WithCancel(context.Background())
	}
	return l.ctx
}

// end cancels the account's context; the next account gets a new one.
func (l *accountLife) end() {
	if l.cancel != nil {
		l.cancel()
	}
	l.ctx, l.cancel = nil, nil
}

// choose runs fn, which waits on the person (a file picker, a save
// dialog), on a goroutine with no deadline: the person takes as long as
// they need. A sign-out or another account cancels its context, and its
// answer is dropped, as request drops the answer of an earlier sign-in.
// done runs on the UI thread.
func (a *App) choose(what string, fn func(ctx context.Context) error, done func(error)) {
	client := a.link.client
	if client == nil {
		done(pocket.ErrSignedOut)
		return
	}
	ctx := a.accountLife.context()
	go func() {
		err := fn(ctx)
		a.post(func() {
			if a.link.client != client || ctx.Err() != nil {
				a.console.Add(levelInfo, "api", "Dropped the answer of an earlier sign-in: "+what)
				return
			}
			if err != nil {
				a.console.Add(levelError, "api", what+": "+err.Error())
			}
			a.invalidateDerived()
			defer a.invalidateDerived()
			done(err)
		})
	}()
}

// requestWithin is request with a time limit of its own, for routes that
// do slow work before they answer.
func (a *App) requestWithin(limit time.Duration, what string, fn func(ctx context.Context, c *pocket.Client) error, done func(error)) {
	client := a.link.client
	if client == nil {
		if done != nil {
			a.invalidateDerived()
			defer a.invalidateDerived()
			done(pocket.ErrSignedOut)
		}
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), limit)
		defer cancel()
		err := fn(ctx, client)
		a.post(func() {
			if a.link.client != client {
				// An answer from a sign-in the window has left.
				a.console.Add(levelInfo, "api", "Dropped the answer of an earlier sign-in: "+what)
				return
			}
			if pocket.IsSignedOut(err) {
				a.signedOut("The server no longer accepts this device's sign-in. Paste a new sign-in link.")
				return
			}
			if err != nil {
				a.console.Add(levelError, "api", what+": "+err.Error())
				if done == nil {
					a.toast(what + ": " + err.Error())
				}
			}
			if done != nil {
				a.invalidateDerived()
				defer a.invalidateDerived()
				done(err)
			}
		})
	}()
}
