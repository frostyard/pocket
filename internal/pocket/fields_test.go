package pocket

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

// wantDrift fails unless err is the *json.UnmarshalTypeError Decode
// reports for a field of another shape.
func wantDrift(t *testing.T, err error) {
	t.Helper()
	var drift *json.UnmarshalTypeError
	if !errors.As(err, &drift) {
		t.Fatalf("want the drift reported, got %v", err)
	}
}

// deskThreadsJSON is GET threads as desk.ts threadsView sends it, with
// the fields of the thread view, the GitHub read and the issue queue.
const deskThreadsJSON = `{
	"threads":[{"id":"T7","title":"Fix","origin":"delegate","agents":["sheeana"],"state":"open","next":"agent",
		"stale":false,"open":[],"prs":[],"asks":[],"answered":[],"resolved":[],"lastEventAt":5,"events":[],
		"hasSession":true,"hasAddress":true,"asleep":false,
		"queued":["repair frostyard/x#5: checks failed, queued since 2026-11-27T10:00:00Z"],
		"issues":["frostyard/x#12"],"issuesOpen":["frostyard/x#13 stays open after frostyard/x#5"],
		"watch":{"checkOn":"2026-11-28","check":"c","setBy":"brian","due":false,
			"machine":{"status":"pass","text":"merged","at":9,"key":"w1"}}}],
	"seen":1,"others":{},"otherPrs":{},
	"github":{"at":100,"ok":false,"error":"rate","skipped":["ghost"],"missing":["frostyard/x#99"],
		"incomplete":["frostyard/x: PRs left unread"],"unread":[{"thread":"T7","ref":"frostyard/x#5","age":3600000}]},
	"issues":{"at":200,"ok":true,"incomplete":["frostyard/y: issues left unread"],
		"items":[{"ref":"frostyard/x#12","title":"Bug","url":"https://example.org/x/12","urgent":false,"signal":"assigned",
			"names":["assigned"],"by":"brian","at":150,"threads":[{"id":"T7","word":"working"}],"fixedBy":[],"parts":2,"unverified":false}],
		"ignored":[{"ref":"frostyard/x#14","signal":"label agent-queue","actor":"someone","at":120}]},
	"cap":{"counted":1,"cap":12,"full":false,"grants":0,"waiting":0},
	"ready":[],
	"plans":[{"id":"T9","title":"Plan","state":"review","lead":"sheeana","rev":"3f2a9c1","asks":1,
		"graph":{"version":2,"state":"draft","tasks":4},"waiting":[],"session":44}],
	"planSessions":[{"plan":"T9","session":44}],
	"plansDone":3,
	"counts":{"open":1,"brian":0,"agent":1,"odrade":0,"reviewer":0,"none":2,"stale":0,"parked":0,"watching":0,"ready":0}}`

func TestDeskDecodesThreadQueueAndGitHub(t *testing.T) {
	var v DeskView
	if err := Decode([]byte(deskThreadsJSON), &v); err != nil {
		t.Fatal(err)
	}
	th := v.Threads[0]
	if !th.HasAddress || len(th.Queued) != 1 || th.Issues[0] != "frostyard/x#12" || len(th.IssuesOpen) != 1 || th.Watch.Machine.Key != "w1" {
		t.Fatalf("thread %+v", th)
	}
	g := v.GitHub
	if g == nil || g.At != 100 || g.OK || g.Error != "rate" || g.Skipped[0] != "ghost" || g.Missing[0] != "frostyard/x#99" ||
		len(g.Incomplete) != 1 || len(g.Unread) != 1 || g.Unread[0].Thread != "T7" || g.Unread[0].Age != 3600000 {
		t.Fatalf("github %+v", g)
	}
	q := v.Issues
	if q == nil || q.Incomplete[0] != "frostyard/y: issues left unread" || len(q.Ignored) != 1 || q.Ignored[0].Actor != "someone" || q.Ignored[0].At != 120 {
		t.Fatalf("issues %+v", q)
	}
	if it := q.Items[0]; it.Signal != "assigned" || it.At != 150 || it.Parts != 2 {
		t.Fatalf("item %+v", it)
	}
	p := v.Plans[0]
	if p.Rev != "3f2a9c1" || p.Graph == nil || p.Graph.Version != 2 || p.Graph.State != "draft" || p.Graph.Tasks != 4 {
		t.Fatalf("plan row %+v", p)
	}
	if len(v.PlanSessions) != 1 || v.PlanSessions[0] != (PlanSession{Plan: "T9", Session: 44}) || v.Counts.None != 2 {
		t.Fatalf("plan sessions %+v counts %+v", v.PlanSessions, v.Counts)
	}
}

func TestDeskNewFieldDriftKeepsTheRest(t *testing.T) {
	var v DeskView
	bad := strings.Replace(deskThreadsJSON, `"queued":["repair`, `"queued":"repair`, 1)
	bad = strings.Replace(bad, `queued since 2026-11-27T10:00:00Z"]`, `queued since 2026-11-27T10:00:00Z"`, 1)
	bad = strings.Replace(bad, `"parts":2`, `"parts":"two"`, 1)
	wantDrift(t, Decode([]byte(bad), &v))
	if len(v.Threads) != 1 || !v.Threads[0].HasAddress || v.Threads[0].Issues[0] != "frostyard/x#12" ||
		v.GitHub == nil || len(v.GitHub.Unread) != 1 || v.Issues.Items[0].Signal != "assigned" || v.Counts.None != 2 {
		t.Fatalf("the rest was not decoded: %+v", v)
	}
}

func TestDeskThreadDetailGitHub(t *testing.T) {
	var d DeskThreadDetail
	if err := Decode([]byte(`{"thread":{"id":"T7","title":"Fix","hasAddress":true},
		"github":{"at":100,"ok":true,"incomplete":["frostyard/x#5: checks left unread"]},
		"reports":[{"at":1,"from":"sheeana","text":"done"}]}`), &d); err != nil {
		t.Fatal(err)
	}
	if !d.Thread.HasAddress || d.GitHub == nil || !d.GitHub.OK || len(d.GitHub.Incomplete) != 1 || len(d.Reports) != 1 {
		t.Fatalf("detail %+v", d)
	}
	var drift DeskThreadDetail
	wantDrift(t, Decode([]byte(`{"thread":{"id":"T7"},"github":{"at":"now","ok":true},"reports":[{"at":1,"text":"x"}]}`), &drift))
	if drift.Thread.ID != "T7" || drift.GitHub == nil || !drift.GitHub.OK || len(drift.Reports) != 1 {
		t.Fatalf("the rest was not decoded: %+v", drift)
	}
}

func TestBoardRowDecodesHeldAndAttempts(t *testing.T) {
	const board = `{"supervisors":[3],"supervisor":3,"titles":{},"limits":null,"rows":[
		{"id":1,"rev":2,"state":"waiting","agent":"sheeana","title":"t","task":"do","stopWhen":"done","max":5,"until":"06:00",
		 "kind":"fix","order":1,"by":"brian","changedAt":10,"startAt":1000,"untilAt":2000,
		 "attempts":[{"n":1,"at":900,"outcome":"cap","error":"cap full","minutes":120},{"n":2,"at":950}],
		 "held":{"reason":"meter: 92% of the week","at":960}}]}`
	var b Board
	if err := Decode([]byte(board), &b); err != nil {
		t.Fatal(err)
	}
	r := b.Rows[0]
	if r.StartAt != 1000 || r.UntilAt != 2000 || len(r.Attempts) != 2 || r.Held == nil || r.Held.Reason != "meter: 92% of the week" || r.Held.At != 960 {
		t.Fatalf("row %+v", r)
	}
	if a := r.Attempts[0]; a.N != 1 || a.Outcome != "cap" || a.Error != "cap full" || a.Minutes == nil || *a.Minutes != 120 {
		t.Fatalf("attempt %+v", a)
	}
	if r.Attempts[1].Outcome != "" {
		t.Fatalf("an attempt in flight has no outcome: %+v", r.Attempts[1])
	}
	var drift Board
	wantDrift(t, Decode([]byte(strings.Replace(board, `"held":{"reason":"meter: 92% of the week","at":960}`, `"held":"meter"`, 1)), &drift))
	if len(drift.Rows) != 1 || (drift.Rows[0].Held != nil && drift.Rows[0].Held.Reason != "") || len(drift.Rows[0].Attempts) != 2 || drift.Rows[0].UntilAt != 2000 {
		t.Fatalf("the rest was not decoded: %+v", drift)
	}
}

// planJSON is GET plans/:id as desk.ts planView sends it, with an
// approval, its changes, a verification and a reopened ask.
const planJSON = `{"id":"T9","title":"Plan","state":"verifying","rev":"abc","lead":"sheeana","idea":"i","file":"f","session":44,
	"preamble":"","waiting":[],"settled":true,
	"sections":[{"id":"decisions","heading":"Decisions","text":"x","desk":true,
		"asks":[{"id":"T9a","text":"Which?","options":["a","b"],"open":false,"written":true,"gen":2,
			"answer":{"words":"b","by":"brian","at":30},"why":{"text":"cheaper","at":31,"by":"brian"},
			"resolved":{"why":"gone","by":"odrade"},
			"history":[{"answer":{"at":10,"by":"brian","words":"a"},"why":{"text":"first","at":11},
				"marks":{"0/c1":"yes"},"written":{"at":12,"rev":"r1","key":"k","gen":1},
				"reopened":{"at":20,"by":"brian","key":"k2"}}]}],
		"comments":[{"id":"c1","section":"decisions","rev":"r1","text":"why?","by":"brian","at":5,"key":"ck","state":"done",
			"settled":{"at":6,"by":"sheeana","rev":"r2"}}]}],
	"graph":{"version":2,"state":"approved","rev":"abc","tasks":[
		{"id":"t1","title":"Do","agent":"sheeana","after":"closeout","acceptance":["works"],"deps":[],"state":"done",
		 "attempts":[{"thread":"T10","at":40,"repo":"frostyard/x","prs":[{"ref":"frostyard/x#5","head":"deadbeef"}],
			"end":{"at":50,"how":"merged"}},
			{"thread":"T11","at":60,"prs":[],"end":{"at":70,"how":"no-change","noChange":{"reason":"r","evidence":"e"}}}],
		 "carried":{"graph":1,"why":"same","recheck":true}}]},
	"approval":{"rev":"abc","graph":2,"by":"brian","at":35},
	"canApprove":false,"approveOff":"Approved by brian","canRevise":true,
	"revising":{"at":80,"by":"brian","why":"scope","tasks":["t1"]},
	"approvedGraph":{"version":2,"tasks":[{"id":"t1","title":"Do","agent":"sheeana","acceptance":[],"deps":[],"state":"done","attempts":[]}]},
	"verification":{"threads":["T12"],"rounds":[{"at":90,"by":"sheeana","reviewer":"m","heads":{"t1":["deadbeef"]},"pass":false,
		"tasks":[{"task":"t1","pass":false,"evidence":"broken"}],"key":"vk","thread":"T12"}],
		"bound":{"T12":{"rev":"abc","graph":2,"approval":"ak"}}},
	"budget":{"failed":1,"max":4},
	"changes":[{"id":"decisions","heading":"Decisions","how":"changed","lines":[{"op":" ","text":"## Decisions"},{"op":"-","text":"a"},{"op":"+","text":"b"}],"cut":false}],
	"consults":[{"id":"k1","agent":"irulan","state":"stopped","ask":"T9a","question":"q","at":15,"age":100,"finding":"f1",
		"end":{"at":16,"why":"stopped","by":"brian"},"canStop":false}],
	"findings":[{"id":"f1","kind":"consult","agent":"irulan","stance":"objects","summary":"no","ask":"T9a","at":14,"key":"fk"}],
	"progress":{"steps":[{"id":"draft","label":"Draft","state":"done","at":1},{"id":"verifying","label":"Verifying","state":"current","detail":"round 1","at":85}],"ended":"dropped"}}`

func TestPlanViewDecodesApprovalChangesAndVerification(t *testing.T) {
	var p PlanView
	if err := Decode([]byte(planJSON), &p); err != nil {
		t.Fatal(err)
	}
	if p.Approval == nil || p.Approval.Rev != "abc" || p.Approval.Graph != 2 || p.Approval.By != "brian" || p.Approval.At != 35 {
		t.Fatalf("approval %+v", p.Approval)
	}
	if p.Revising == nil || p.Revising.Why != "scope" || p.Revising.Tasks[0] != "t1" || p.Budget.Failed != 1 || p.Budget.Max != 4 {
		t.Fatalf("revising %+v budget %+v", p.Revising, p.Budget)
	}
	if len(p.Changes) != 1 || p.Changes[0].How != "changed" || len(p.Changes[0].Lines) != 3 || p.Changes[0].Lines[1] != (DiffLine{Op: "-", Text: "a"}) {
		t.Fatalf("changes %+v", p.Changes)
	}
	vr := p.Verification
	if vr == nil || vr.Threads[0] != "T12" || len(vr.Rounds) != 1 || vr.Rounds[0].Heads["t1"][0] != "deadbeef" || vr.Rounds[0].Tasks[0].Evidence != "broken" || vr.Bound["T12"].Approval != "ak" {
		t.Fatalf("verification %+v", vr)
	}
	ask := p.Sections[0].Asks[0]
	if ask.Why.At != 31 || ask.Why.By != "brian" || ask.Resolved.By != "odrade" || len(ask.History) != 1 {
		t.Fatalf("ask %+v", ask)
	}
	if h := ask.History[0]; h.Answer.Words != "a" || h.Why.Text != "first" || h.Marks["0/c1"] != "yes" || h.Written.Gen != 1 || h.Reopened.Key != "k2" {
		t.Fatalf("history %+v", h)
	}
	if c := p.Sections[0].Comments[0]; c.At != 5 || c.Key != "ck" || c.Settled == nil || c.Settled.Rev != "r2" {
		t.Fatalf("comment %+v", c)
	}
	task := p.Graph.Tasks[0]
	if task.After != "closeout" || len(task.Attempts) != 2 || task.Carried == nil || !task.Carried.Recheck {
		t.Fatalf("task %+v", task)
	}
	if a := task.Attempts[0]; a.Thread != "T10" || a.Repo != "frostyard/x" || a.PRs[0].Head != "deadbeef" || a.End.How != "merged" {
		t.Fatalf("attempt %+v", a)
	}
	if a := task.Attempts[1]; a.End.NoChange == nil || a.End.NoChange.Evidence != "e" {
		t.Fatalf("no-change attempt %+v", a)
	}
	if p.Progress.Ended != "dropped" || p.Progress.Steps[0].At != 1 || p.Progress.Steps[1].At != 85 {
		t.Fatalf("progress %+v", p.Progress)
	}
	k := p.Consults[0]
	if k.Ask != "T9a" || k.At != 15 || k.Finding != "f1" || k.End == nil || k.End.Why != "stopped" {
		t.Fatalf("consult %+v", k)
	}
	if f := p.Findings[0]; f.Kind != "consult" || f.Ask != "T9a" || f.At != 14 || f.Key != "fk" {
		t.Fatalf("finding %+v", f)
	}
}

func TestPlanViewNewFieldDriftKeepsTheRest(t *testing.T) {
	var p PlanView
	bad := strings.Replace(planJSON, `"budget":{"failed":1,"max":4}`, `"budget":4`, 1)
	bad = strings.Replace(bad, `"after":"closeout"`, `"after":["closeout"]`, 1)
	wantDrift(t, Decode([]byte(bad), &p))
	if p.Approval == nil || len(p.Changes) != 1 || p.Verification == nil || len(p.Graph.Tasks[0].Attempts) != 2 || p.Progress.Ended != "dropped" || len(p.Consults) != 1 {
		t.Fatalf("the rest was not decoded: %+v", p)
	}
}

// metricsJSON is 1 Metrics of _desk-metrics.ts, with its breakdowns.
const metricsJSON = `{
	"completion":{"rate":null,"flag":"No eligible closures","success":0,"completed":0,"verified":0,"abandoned":0,"failed":0,"denominator":0,
		"excluded":{"dropped":1,"frozen":2,"unknown":3},"undated":4},
	"velocity":{"perWeek":null,"successes":0},
	"cycleTime":{"medianMs":null,"samples":0,"excludedTimestamps":5},
	"workload":{"label":"now","total":1,"starting":0,"open":1,"parked":0},
	"prs":{"created":1,"merged":1,"closedUnmerged":0,"openNow":0,"tracked":1,"excluded":{"window":1,"missing":2,"frozen":3},"coverage":{"unread":4,"errored":5,"gaps":6}},
	"usage":{"state":"partial","entries":10,"input":100,"output":50,"cacheRead":20,"cacheWrite":5,"totalTokens":175,"cost":1.5,
		"costEntries":9,"zeroCostEntries":1,"unknownCostEntries":0,
		"sessionStates":{"complete":3,"partial":1,"unknown":2},"sessions":6,"excluded":{"shared":1,"unlinked":2},"missing":1,
		"unattributed":{"noRepo":1,"conflict":2,"unassigned":3},
		"skipped":{"inherited":1,"imported":2,"malformed":3,"reasoning":4,"cacheWrite1h":5},
		"residuals":{"settled":1,"pending":2,"mismatch":3,"unavailable":4,"absent":5},
		"undated":{"counters":{"entries":2,"input":1,"output":1,"cacheRead":0,"cacheWrite":0,"totalTokens":2,"cost":null,"costEntries":0,"zeroCostEntries":0,"unknownCostEntries":2},
			"residual":{"sessions":1,"counters":{"input":7,"output":0,"cacheRead":0,"cacheWrite":0,"totalTokens":7,"cost":0.1}}}},
	"timeToSolve":{"medianMs":null,"p90Ms":null,"count":0,"flag":"No eligible resolved issues","nowUnresolved":7,"dated":{"invalid":1},
		"undated":{"no-resolving-pr":2,"unread":3}},
	"population":{"delivery":5,"coordinators":1,"excluded":{"askOnly":2,"noWork":3},"gone":1}}`

func TestDashboardDecodesCoverageAndBreakdowns(t *testing.T) {
	body := `{"asOf":1,"range":{"from":"2026-11-01","to":"2026-11-28","dayStart":10,"start":11,"end":12,"days":28,"partialToday":true,"clamped":true},
		"scope":{"kind":"repo","owner":"frostyard","repo":"frostyard/x"},
		"totals":` + metricsJSON + `,"daily":[],
		"rows":{"projects":[],"owners":[],"unattributed":` + metricsJSON + `},
		"coverage":{"status":"started","boundary":100,"boundaryDay":"2026-10-01","initializedAt":90,
			"sources":{"threads":{"status":"ok","at":1,"ok":true,"kind":null,"error":null,"lastGoodAt":1,"checkedAt":2},
				"github":{"status":"failed","at":3,"ok":false,"kind":"rate","error":"limited","lastGoodAt":null,"checkedAt":null,"backoffUntil":500},
				"usage":{"status":"never","at":null,"ok":null,"kind":null,"error":null,"lastGoodAt":null,"checkedAt":null}},
			"progress":{"github":{"pending":4,"complete":false,"overdue":2},"usage":{"pending":null,"complete":null,"ledgerUnavailable":1}},
			"population":{"delivery":9,"coordinators":2,"excluded":{"askOnly":1,"noWork":0},"gone":3},
			"limitations":[{"code":"c","text":"t"}]},
		"choices":{"owners":[],"repos":[]}}`
	var d Dashboard
	if err := Decode([]byte(body), &d); err != nil {
		t.Fatal(err)
	}
	cv := d.Coverage
	if cv.Boundary == nil || *cv.Boundary != 100 || cv.InitializedAt == nil || cv.Sources.Threads.Status != "ok" || cv.Sources.Threads.OK == nil || !*cv.Sources.Threads.OK {
		t.Fatalf("coverage %+v", cv)
	}
	if g := cv.Sources.GitHub; g.Status != "failed" || g.Kind != "rate" || g.Error != "limited" || g.LastGoodAt != nil || g.BackoffUntil == nil || *g.BackoffUntil != 500 {
		t.Fatalf("github source %+v", g)
	}
	if u := cv.Sources.Usage; u.Status != "never" || u.At != nil || u.OK != nil {
		t.Fatalf("usage source %+v", u)
	}
	if p := cv.Progress; p.GitHub.Pending == nil || *p.GitHub.Pending != 4 || p.GitHub.Overdue != 2 || p.Usage.Pending != nil || *p.Usage.LedgerUnavailable != 1 {
		t.Fatalf("progress %+v", p)
	}
	if cv.Population.Delivery != 9 || cv.Population.Gone != 3 {
		t.Fatalf("coverage population %+v", cv.Population)
	}
	if r := d.Range; r.DayStart != 10 || r.Days != 28 || !r.PartialToday || !r.Clamped || d.Scope.Kind != "repo" || d.Scope.Repo != "frostyard/x" {
		t.Fatalf("range %+v scope %+v", r, d.Scope)
	}
	m := d.Totals
	if m.Completion.Flag != "No eligible closures" || m.Completion.Excluded.Frozen != 2 || m.Completion.Undated != 4 || m.CycleTime.ExcludedTimestamps != 5 {
		t.Fatalf("completion %+v", m.Completion)
	}
	if m.PRs.Excluded.Missing != 2 || m.PRs.Coverage.Gaps != 6 || m.Workload.Label != "now" {
		t.Fatalf("prs %+v", m.PRs)
	}
	tts := m.TimeToSolve
	if tts.Flag != "No eligible resolved issues" || tts.NowUnresolved != 7 || tts.Dated.Invalid != 1 || tts.Undated["no-resolving-pr"] != 2 || tts.Undated["unread"] != 3 {
		t.Fatalf("time to solve %+v", tts)
	}
	u := m.Usage
	if u.State != "partial" || *u.Entries != 10 || *u.CacheWrite != 5 || *u.CostEntries != 9 || u.SessionStates.Unknown != 2 || u.Excluded.Unlinked != 2 ||
		u.Missing != 1 || u.Unattributed.Unassigned != 3 || u.Skipped.CacheWrite1h != 5 || u.Residuals.Absent != 5 {
		t.Fatalf("usage %+v", u)
	}
	if u.Undated.Counters.UnknownCostEntries != 2 || u.Undated.Counters.Cost != nil || u.Undated.Residual == nil || u.Undated.Residual.Counters.Input != 7 {
		t.Fatalf("usage undated %+v", u.Undated)
	}
	if m.Population.Delivery != 5 || m.Population.Excluded.NoWork != 3 {
		t.Fatalf("population %+v", m.Population)
	}
	if d.Rows.Unattributed == nil || d.Rows.Unattributed.Usage.Sessions != 6 {
		t.Fatalf("unattributed row %+v", d.Rows.Unattributed)
	}

	var drift Dashboard
	bad := strings.Replace(body, `"population":{"delivery":9`, `"population":[{"delivery":9`, 1)
	bad = strings.Replace(bad, `"gone":3},`, `"gone":3}],`, 1)
	wantDrift(t, Decode([]byte(bad), &drift))
	if drift.Coverage.Sources.GitHub.BackoffUntil == nil || drift.Totals.Usage.Residuals.Absent != 5 || len(drift.Coverage.Limitations) != 1 || drift.Rows.Unattributed == nil {
		t.Fatalf("the rest was not decoded: %+v", drift)
	}
}

func TestShiftGoalAndSupervisorDecode(t *testing.T) {
	var g ShiftGoal
	if err := Decode([]byte(`{"status":"stopped","reason":"deadline","reasonWord":"its deadline passed","round":3,"maxRounds":5,"waiting":false,
		"start":1000,"startLabel":"02:00","deadline":2000,"deadlineLabel":"06:00","objective":"o","stop":"s","check":null,"worker":null,
		"startWhy":"deepseek-peak","standing":"stopped: its deadline passed","card":"Shift: stopped.\nObjective: o"}`), &g); err != nil {
		t.Fatal(err)
	}
	if g.Reason != "deadline" || g.Start == nil || *g.Start != 1000 || g.Deadline == nil || *g.Deadline != 2000 || g.StartWhy != "deepseek-peak" ||
		g.Standing != "stopped: its deadline passed" || !strings.HasPrefix(g.Card, "Shift: stopped.") || g.Check != "" {
		t.Fatalf("goal %+v", g)
	}
	var none ShiftGoal
	if err := Decode([]byte(`{"status":"running","reason":null,"start":null,"deadline":null,"startWhy":null,"standing":"round 1"}`), &none); err != nil {
		t.Fatal(err)
	}
	if none.Start != nil || none.Deadline != nil || none.Reason != "" || none.Standing != "round 1" {
		t.Fatalf("goal with nulls %+v", none)
	}
	var drift ShiftGoal
	wantDrift(t, Decode([]byte(`{"status":"running","start":"02:00","standing":"round 1","card":"c"}`), &drift))
	if drift.Status != "running" || drift.Standing != "round 1" || drift.Card != "c" {
		t.Fatalf("the rest was not decoded: %+v", drift)
	}

	var s Supervisor
	if err := Decode([]byte(`{"found":true,"conversationId":3,"title":"Sup","name":"Odrade","asks":2,"archived":true}`), &s); err != nil {
		t.Fatal(err)
	}
	if !s.Archived || s.ConversationID != 3 {
		t.Fatalf("supervisor %+v", s)
	}
	var sd Supervisor
	wantDrift(t, Decode([]byte(`{"found":true,"conversationId":3,"asks":2,"archived":"yes"}`), &sd))
	if !sd.Found || sd.Asks != 2 {
		t.Fatalf("the rest was not decoded: %+v", sd)
	}
}

func TestLessonActExpected(t *testing.T) {
	text := "new words"
	lesson := &Lesson{ID: "l1", Text: "old", Proposal: &struct {
		Text   *string `json:"text,omitempty"`
		Forget bool    `json:"forget,omitempty"`
		ByPi   bool    `json:"byPi"`
	}{Text: &text, ByPi: true}}
	for _, tc := range []struct {
		name     string
		call     func(c *Client) error
		expected any // nil: no expected in the body
	}{
		{"edit sends none", func(c *Client) error { return c.LessonAct(context.Background(), "a", lesson, "edit", "x") }, nil},
		{"forget sends none", func(c *Client) error { return c.LessonAct(context.Background(), "a", lesson, "forget", "") }, nil},
		{"approve sends what waits", func(c *Client) error { return c.LessonAct(context.Background(), "a", lesson, "approve", "") }, map[string]any{"text": "new words"}},
		{"edit sends the caller's", func(c *Client) error {
			return c.LessonActExpected(context.Background(), "a", lesson, "edit", "x", map[string]any{"text": "old"})
		}, map[string]any{"text": "old"}},
		{"forget sends the caller's", func(c *Client) error {
			return c.LessonActExpected(context.Background(), "a", lesson, "forget", "", map[string]any{"forget": true})
		}, map[string]any{"forget": true}},
		{"discard without one sends what waits", func(c *Client) error {
			return c.LessonActExpected(context.Background(), "a", lesson, "discard", "", nil)
		}, map[string]any{"text": "new words"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := NewClient("https://example.org", "test")
			c.HTTP = &http.Client{Transport: sessionToolTransport(func(r *http.Request) (*http.Response, error) {
				var body map[string]any
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
				}
				if r.URL.Path != "/api/x/team/memory/a/l1" {
					t.Errorf("path %s", r.URL.Path)
				}
				got, has := body["expected"]
				if (tc.expected == nil) == has {
					t.Errorf("expected in %v, want %v", body, tc.expected)
				}
				if tc.expected != nil {
					want, _ := json.Marshal(tc.expected)
					seen, _ := json.Marshal(got)
					if string(want) != string(seen) {
						t.Errorf("expected %s, want %s", seen, want)
					}
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{}`)), Header: make(http.Header)}, nil
			})}
			if err := tc.call(c); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// helloJSON is a hello as app.ts hello and #helloFor send it.
const helloJSON = `{"connection":"c1","user":{"id":"u1","name":"Owner","role":"owner"},"users":[],"models":[],
	"guard":{"available":true,"enabled":false,"detail":"off"},
	"server":{"pocketVersion":"0.30.1","supervised":true,"startedAt":5,"home":"/home/team","defaultCwd":"/home/team",
		"extensions":["team"],"scheduleRepeatMinutes":10,
		"ui":[{"module":"team-web","tools":["team_memory"]}],
		"extensionCommands":[],"chat":true,"refreshModels":true,"peeks":true,"switches":true,"build":"b1","deviceCache":true,
		"now":9,"collab":2,"reactions":["+1","eyes"],"approvalRule":"others",
		"defaultModel":{"provider":"anthropic","modelId":"m","thinkingLevel":"high"},"themeDefault":null,
		"subagentModels":["anthropic/m"],"pip":true,"pipCompactAt":150000,"limitWaitHours":6},
	"folderFavorites":["/home/team/src"],"themes":[]}`

func TestHelloDecodesServerFields(t *testing.T) {
	var h Hello
	if err := Decode([]byte(helloJSON), &h); err != nil {
		t.Fatal(err)
	}
	s := h.Server
	if s.ApprovalRule != "others" || s.LimitWaitHours != 6 || !s.PiP || s.PipCompactAt != 150000 || s.DefaultModel == nil || s.DefaultModel.ThinkingLevel != "high" {
		t.Fatalf("server %+v", s)
	}
	if !s.Chat || !s.RefreshModels || !s.DeviceCache || !s.Supervised || s.StartedAt != 5 || s.ScheduleRepeatMinutes != 10 ||
		len(s.Reactions) != 2 || s.SubagentModels[0] != "anthropic/m" || s.Extensions[0] != "team" {
		t.Fatalf("server flags %+v", s)
	}
	var ui []struct {
		Module string   `json:"module"`
		Tools  []string `json:"tools"`
	}
	if err := json.Unmarshal(s.UI, &ui); err != nil || len(ui) != 1 || ui[0].Module != "team-web" {
		t.Fatalf("ui %s: %v", s.UI, err)
	}
	if !h.Guard.Available || h.FolderFavorites[0] != "/home/team/src" {
		t.Fatalf("hello %+v", h)
	}
	var drift Hello
	wantDrift(t, Decode([]byte(strings.Replace(helloJSON, `"limitWaitHours":6`, `"limitWaitHours":"6h"`, 1)), &drift))
	if drift.Server.ApprovalRule != "others" || drift.Server.PocketVersion != "0.30.1" || len(drift.FolderFavorites) != 1 || drift.Connection != "c1" {
		t.Fatalf("the rest was not decoded: %+v", drift)
	}
}

func TestViewAppliesWatchArtifactsAndHeldReports(t *testing.T) {
	v := NewView()
	if err := v.Apply(update(t, `{"full":true,"conversation":{"id":1},"entries":[],"order":[],"live":{"busy":false},"approvals":[],
		"artifacts":[{"id":"a1","title":"Notes","type":"markdown","group":"g","versions":[{"version":1,"size":10,"createdAt":3}]}],
		"artifactsEnded":{"a0":7},
		"watch":{"number":5,"url":"https://example.org/pr/5","title":"Fix","status":"watching","checks":null,"sent":1,"max":10,"note":null,"errors":0,"by":"u1"},
		"subagentsHeld":"The spend limit holds 2 reports"}`)); err != nil {
		t.Fatal(err)
	}
	if len(v.Artifacts) != 1 || v.Artifacts[0].Versions[0].Size != 10 || v.ArtifactsEnded["a0"] != 7 {
		t.Fatalf("artifacts %+v %+v", v.Artifacts, v.ArtifactsEnded)
	}
	if v.Watch == nil || v.Watch.Number != 5 || v.Watch.Status != "watching" || v.Watch.Checks != "" || v.SubagentsHeld != "The spend limit holds 2 reports" {
		t.Fatalf("watch %+v held %q", v.Watch, v.SubagentsHeld)
	}
	// An update that leaves them out keeps them, as mergeView does.
	if err := v.Apply(update(t, `{"conversation":{"id":1},"entries":[],"live":{"busy":true},"approvals":[]}`)); err != nil {
		t.Fatal(err)
	}
	if len(v.Artifacts) != 1 || v.Watch == nil || v.SubagentsHeld == "" || len(v.ArtifactsEnded) != 1 {
		t.Fatalf("an update without them dropped them: %+v", v)
	}
	// A field of another shape inside the watch keeps the rest of it.
	if err := v.Apply(update(t, `{"conversation":{"id":1},"entries":[],"live":{"busy":false},"approvals":[],
		"watch":{"number":5,"status":"merged","sent":"many","by":"u1"}}`)); err != nil {
		t.Fatal(err)
	}
	if v.Watch == nil || v.Watch.Status != "merged" || v.Watch.Sent != 0 {
		t.Fatalf("watch drift %+v", v.Watch)
	}
	// null clears the watch and the held reports.
	if err := v.Apply(update(t, `{"conversation":{"id":1},"entries":[],"live":{"busy":false},"approvals":[],
		"watch":null,"subagentsHeld":null,"artifacts":[]}`)); err != nil {
		t.Fatal(err)
	}
	if v.Watch != nil || v.SubagentsHeld != "" || len(v.Artifacts) != 0 {
		t.Fatalf("null did not clear: %+v", v)
	}
	// A full view of another session starts empty.
	v.Watch, v.SubagentsHeld = &PRWatch{Number: 1}, "held"
	if err := v.Apply(update(t, `{"full":true,"conversation":{"id":2},"entries":[],"order":[],"live":{"busy":false},"approvals":[]}`)); err != nil {
		t.Fatal(err)
	}
	if v.Watch != nil || v.SubagentsHeld != "" || v.Artifacts != nil {
		t.Fatalf("a new session kept the old one's: %+v", v)
	}
}

func TestViewUpdateNewFieldDriftKeepsTheRest(t *testing.T) {
	var u ViewUpdate
	wantDrift(t, Decode([]byte(`{"conversation":{"id":1},"entries":[{"id":3,"kind":"user","text":"hi"}],"order":[3],
		"live":{"busy":false},"approvals":[],"artifacts":"none","artifactsEnded":{"a0":7},"subagentsHeld":"held"}`), &u))
	if u.Conversation.ID != 1 || len(u.Entries) != 1 || u.ArtifactsEnded == nil || (*u.ArtifactsEnded)["a0"] != 7 || string(u.SubagentsHeld) != `"held"` {
		t.Fatalf("the rest was not decoded: %+v", u)
	}
	v := NewView()
	if err := v.Apply(&u); err != nil {
		t.Fatal(err)
	}
	if v.SubagentsHeld != "held" || len(v.Order) != 1 {
		t.Fatalf("view %+v", v)
	}
	// A subagentsHeld of another shape is no reason.
	if err := v.Apply(update(t, `{"conversation":{"id":1},"entries":[],"live":{"busy":false},"approvals":[],"subagentsHeld":3}`)); err != nil {
		t.Fatal(err)
	}
	if v.SubagentsHeld != "" {
		t.Fatalf("held %q", v.SubagentsHeld)
	}
}

// The view marks what it sent shortened (projection.ts: a shell or command
// entry's truncated, a tool result's clipped, a call's clipped arguments),
// which a client reads in full with GET entry/:id.
func TestEntryDecodesShortenedMarkers(t *testing.T) {
	var got []Entry
	err := Decode([]byte(`[
		{"id":3,"kind":"shell","command":"make test","output":"…tail","truncated":24000},
		{"id":4,"kind":"toolResult","callId":"c1","name":"read","text":"start","isError":false,"clipped":9000},
		{"id":5,"kind":"assistant","blocks":[{"type":"toolCall","id":"c2","name":"write","args":{"path":"a.go","content":"pack"},"clipped":{"content":12000}}]}
	]`), &got)
	if err != nil {
		t.Fatal(err)
	}
	if got[0].Truncated != 24000 || got[1].Clipped != 9000 || got[2].Blocks[0].Clipped["content"] != 12000 {
		t.Fatalf("shortened markers %+v", got)
	}
}
