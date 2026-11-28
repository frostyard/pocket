package pocket

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
)

// The Desk is pi-pocket-team's inbox of what the team has in motion:
// threads (one per delegation), the decisions they ask of the owner, the
// PRs they open, plans, and the shift board. Its routes are owner-only.

// DeskPR is a pull request on a thread.
type DeskPR struct {
	Ref     string `json:"ref"`
	URL     string `json:"url,omitempty"`
	Title   string `json:"title,omitempty"`
	State   string `json:"state,omitempty"` // OPEN, MERGED, CLOSED, FROZEN, MISSING
	Next    string `json:"next,omitempty"`
	Via     string `json:"via,omitempty"`
	Guessed bool   `json:"guessed,omitempty"`
	Ready   bool   `json:"ready,omitempty"`
	Level   string `json:"level,omitempty"`
}

// DeskReview is a verdict on a thread's work, with its status from the Desk.
type DeskReview struct {
	Kind     string `json:"kind"`    // cross-review, owner-review, plan-review
	Outcome  string `json:"outcome"` // ready, not-ready, unclear
	Reviewer string `json:"reviewer"`
	Ref      string `json:"ref,omitempty"`  // empty for work without a PR
	Head     string `json:"head,omitempty"` // the head the reviewer saw
	At       Millis `json:"at"`
	Key      string `json:"key,omitempty"`
	Stale    bool   `json:"stale"`   // the PR head differs or is unknown
	Current  bool   `json:"current"` // this verdict still applies
	Ended    bool   `json:"ended"`   // the PR merged or closed
}

// DeskAsk is a decision a thread waits on the owner for.
type DeskAsk struct {
	ID      string   `json:"id"`
	Text    string   `json:"text"`
	At      Millis   `json:"at"`
	Options []string `json:"options,omitempty"`
	From    string   `json:"from,omitempty"`
	Gen     *int     `json:"gen,omitempty"`
}

// DeskAnswered is an ask the owner answered.
type DeskAnswered struct {
	ID    string `json:"id"`
	Text  string `json:"text"`
	By    string `json:"by"`
	At    Millis `json:"at"`
	Words string `json:"words"`
}

// DeskResolved records why an ask no longer waits on the owner.
type DeskResolved struct {
	ID   string `json:"id"`
	Text string `json:"text"`
	Why  string `json:"why"`
	By   string `json:"by"`
	At   Millis `json:"at"`
}

// DeskWatch is a dated check on a thread.
type DeskWatch struct {
	CheckOn   string `json:"checkOn"`
	CheckTime string `json:"checkTime,omitempty"`
	Check     string `json:"check"`
	SetBy     string `json:"setBy,omitempty"`
	Due       bool   `json:"due"`
	Result    *struct {
		Pass bool   `json:"pass"`
		Text string `json:"text"`
		By   string `json:"by"`
		At   Millis `json:"at"`
	} `json:"result,omitempty"`
	// On is the event that makes it due early ("pr:owner/name#12 merged").
	On string `json:"on,omitempty"`
	// OnFired says how that event happened, once it did.
	OnFired string `json:"onFired,omitempty"`
	// Condition is the machine check in the Desk's normalized form.
	Condition string            `json:"condition,omitempty"`
	Machine   *DeskWatchMachine `json:"machine,omitempty"`
}

// DeskWatchMachine is the sweep's assessment of a watch condition.
type DeskWatchMachine struct {
	Status string `json:"status"` // pass, fail, unknown
	Text   string `json:"text"`
	Head   string `json:"head,omitempty"`
	At     Millis `json:"at"`
	// Key is the sweep's key of this assessment.
	Key string `json:"key,omitempty"`
}

// DeskThread is one delegation, plan or found piece of work.
type DeskThread struct {
	ID          string         `json:"id"`
	Title       string         `json:"title"`
	Origin      string         `json:"origin"` // delegate, seed, found, ask, plan
	Agents      []string       `json:"agents"`
	Repo        string         `json:"repo,omitempty"`
	State       string         `json:"state"` // starting, open, parked, closed
	Next        string         `json:"next"`  // brian, agent, odrade, reviewer, none
	Stale       bool           `json:"stale"`
	Open        []string       `json:"open"`
	PRs         []DeskPR       `json:"prs"`
	Reviews     []DeskReview   `json:"reviews,omitempty"`
	Asks        []DeskAsk      `json:"asks"`
	Answered    []DeskAnswered `json:"answered"`
	Resolved    []DeskResolved `json:"resolved"`
	LastEventAt Millis         `json:"lastEventAt"`
	Events      []struct {
		At   Millis `json:"at"`
		Text string `json:"text"`
	} `json:"events"`
	Supervisor int  `json:"supervisor,omitempty"`
	HasSession bool `json:"hasSession"`
	// HasAddress says the thread has an address: the server resolves its
	// session id.
	HasAddress bool       `json:"hasAddress"`
	Session    *int       `json:"session,omitempty"`
	Watch      *DeskWatch `json:"watch,omitempty"`
	Asleep     bool       `json:"asleep"`
	Closed     *struct {
		At      Millis `json:"at"`
		Why     string `json:"why"`
		By      string `json:"by"`
		Outcome string `json:"outcome,omitempty"`
	} `json:"closed,omitempty"`
	// Queued are the wake-ups the Desk decided and has not sent yet, 1
	// line each (desk.ts queuedWakes); absent when there is none.
	Queued []string `json:"queued,omitempty"`
	// Issues are the refs of the queued issues the thread works on
	// ("owner/name#12").
	Issues []string `json:"issues,omitempty"`
	// IssuesOpen are the issues that stay open after a PR of the thread
	// merged, in the Desk's words.
	IssuesOpen []string `json:"issuesOpen,omitempty"`
}

// Group places a thread in the Desk's lists, as the web page does.
func (t *DeskThread) Group() string {
	switch {
	case t.State == "closed":
		if len(t.Asks) > 0 {
			return "need"
		}
		return "closed"
	case t.State == "parked":
		return "parked"
	case len(t.Asks) > 0:
		return "need"
	case t.Origin == "plan":
		return "plans"
	case t.Asleep:
		return "watching"
	case t.Origin == "found":
		return "found"
	case t.Next == "brian":
		return "need"
	case t.Stale:
		return "stale"
	case t.Next == "reviewer":
		return "review"
	}
	return "working"
}

// ReadyPR is a pull request labelled ready for the owner to merge.
type ReadyPR struct {
	Ref    string   `json:"ref"`
	Title  string   `json:"title,omitempty"`
	URL    string   `json:"url,omitempty"`
	Head   string   `json:"head,omitempty"`
	Checks string   `json:"checks,omitempty"`
	Level  string   `json:"level,omitempty"`
	Thread string   `json:"thread"`
	Agents []string `json:"agents"`
	At     Millis   `json:"at"`
}

// PlanRow is a plan in the Desk's list.
type PlanRow struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	State string `json:"state"`
	Lead  string `json:"lead"`
	// Rev is the plan's revision, 7 characters.
	Rev  string `json:"rev,omitempty"`
	Asks int    `json:"asks"`
	// Graph is the plan's newest task graph; nil before the first one.
	Graph   *PlanRowGraph `json:"graph,omitempty"`
	Waiting []string      `json:"waiting"`
	Session int           `json:"session,omitempty"`
}

// PlanRowGraph is a plan row's newest task graph: its version, its state
// (draft, approved, superseded) and how many tasks it has.
type PlanRowGraph struct {
	Version int    `json:"version"`
	State   string `json:"state"`
	Tasks   int    `json:"tasks"`
}

// PlanSession is a plan whose thread has a planning session (open, done
// or dropped).
type PlanSession struct {
	Plan    string `json:"plan"`
	Session int    `json:"session"`
}

// GitHubView is the Desk's last GitHub read (desk.ts githubView): when,
// whether it worked and why not, the roster names it skipped, the refs
// GitHub lacks, the parts it cut short, and the PR links no read gave
// facts for in more than 30 minutes.
type GitHubView struct {
	At         Millis       `json:"at"`
	OK         bool         `json:"ok"`
	Error      string       `json:"error,omitempty"`
	Skipped    []string     `json:"skipped,omitempty"`
	Missing    []string     `json:"missing,omitempty"`
	Incomplete []string     `json:"incomplete,omitempty"`
	Unread     []UnreadLink `json:"unread,omitempty"`
}

// UnreadLink is a PR link no read gave facts for: its thread, its ref,
// and for how long, in milliseconds.
type UnreadLink struct {
	Thread string `json:"thread"`
	Ref    string `json:"ref"`
	Age    int64  `json:"age"`
}

// DeskView is GET threads: the whole Desk.
type DeskView struct {
	Threads  []DeskThread         `json:"threads"`
	Seen     Millis               `json:"seen"`
	Issues   *DeskIssues          `json:"issues"`
	OtherPRs map[string][]OtherPR `json:"otherPrs"`
	Cap      struct {
		Counted int  `json:"counted"`
		Cap     int  `json:"cap"`
		Full    bool `json:"full"`
		Grants  int  `json:"grants"`
		Waiting int  `json:"waiting"`
	} `json:"cap"`
	Ready []ReadyPR `json:"ready"`
	Plans []PlanRow `json:"plans"`
	// PlanSessions are every plan whose thread has a planning session,
	// oldest first.
	PlanSessions []PlanSession  `json:"planSessions,omitempty"`
	PlansDone    int            `json:"plansDone"`
	Others       map[string]int `json:"others"`
	GitHub       *GitHubView    `json:"github"`
	Counts       struct {
		Open     int `json:"open"`
		Brian    int `json:"brian"`
		Agent    int `json:"agent"`
		Odrade   int `json:"odrade"`
		Reviewer int `json:"reviewer"`
		None     int `json:"none"`
		Stale    int `json:"stale"`
		Parked   int `json:"parked"`
		Watching int `json:"watching"`
		Ready    int `json:"ready"`
	} `json:"counts"`
}

// Desk reads the whole Desk; ok is false when the server has no desk
// module (or the person may not use it).
func (c *Client) Desk(ctx context.Context) (view *DeskView, ok bool, err error) {
	var out DeskView
	err = c.Get(ctx, "/api/x/desk/threads", &out)
	if e, isAPI := err.(*APIError); isAPI && (e.Status == http.StatusNotFound || e.Status == http.StatusForbidden) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return &out, true, nil
}

// DeskThreadDetail is GET threads/:id.
type DeskThreadDetail struct {
	Thread DeskThread `json:"thread"`
	// GitHub is the Desk's last GitHub read; nil before any read.
	GitHub  *GitHubView `json:"github"`
	Reports []struct {
		At   Millis `json:"at"`
		From string `json:"from"`
		Text string `json:"text"`
	} `json:"reports"`
}

// DeskThread reads one thread with its reports.
func (c *Client) DeskThread(ctx context.Context, id string) (*DeskThreadDetail, error) {
	var out DeskThreadDetail
	err := c.Get(ctx, "/api/x/desk/threads/"+url.PathEscape(id), &out)
	return &out, err
}

// DeskAnswer answers an ask with words (an option's text, or the owner's own).
func (c *Client) DeskAnswer(ctx context.Context, ask, words string, gen *int) error {
	body := map[string]any{"words": words}
	if gen != nil {
		body["gen"] = *gen
	}
	return c.Post(ctx, "/api/x/desk/asks/"+url.PathEscape(ask)+"/answer", body, nil)
}

// DeskAct runs a thread action: keep, park, wake, unwatch (body {}), or
// drop ({reason}).
func (c *Client) DeskAct(ctx context.Context, thread, action string, body map[string]any) error {
	if body == nil {
		body = map[string]any{}
	}
	return c.Post(ctx, "/api/x/desk/threads/"+url.PathEscape(thread)+"/"+action, body, nil)
}

// MergeRecord is 1 result of an approve + merge attempt (ADR-0008), for
// the Desk's receipt route.
type MergeRecord struct {
	Op     string `json:"op"`     // the attempt's id, a lowercase UUID v4
	Ref    string `json:"ref"`    // owner/name#N, a link of the thread
	Head   string `json:"head"`   // the shown head, 40 lowercase hex
	Result string `json:"result"` // approved, merged, queued, refused, failed, unknown
	Method string `json:"method,omitempty"`
	Reason string `json:"reason,omitempty"`
}

// RecordMerge posts r to the thread's merge receipts. recorded is false when
// the Desk already had the same receipt; a receipt of the same op and result
// with other fields is an error (409).
func (c *Client) RecordMerge(ctx context.Context, thread string, r MergeRecord) (recorded bool, err error) {
	body := struct {
		MergeRecord
		Via string `json:"via"`
	}{r, "pocket"}
	var out struct {
		Recorded bool `json:"recorded"`
	}
	err = c.Post(ctx, "/api/x/desk/threads/"+url.PathEscape(thread)+"/merges", body, &out)
	return err == nil && out.Recorded, err
}

// DeskGrant lets the supervisor start count more threads past the cap.
func (c *Client) DeskGrant(ctx context.Context, count int) error {
	return c.Post(ctx, "/api/x/desk/grant", map[string]any{"count": count}, nil)
}

// DeskSeen stamps the owner's last look at the Desk.
func (c *Client) DeskSeen(ctx context.Context) error {
	return c.Post(ctx, "/api/x/desk/seen", map[string]any{}, nil)
}

// MetricsView is the part of the dashboard's metrics Pocket shows.
type MetricsView struct {
	Completion struct {
		Rate *float64 `json:"rate"`
		// Flag says why Rate is null ("No eligible closures").
		Flag        string `json:"flag,omitempty"`
		Success     int    `json:"success"`
		Completed   int    `json:"completed"`
		Verified    int    `json:"verified"`
		Abandoned   int    `json:"abandoned"`
		Failed      int    `json:"failed"`
		Denominator int    `json:"denominator"`
		Excluded    struct {
			Dropped int `json:"dropped"`
			Frozen  int `json:"frozen"`
			Unknown int `json:"unknown"`
		} `json:"excluded"`
		// Undated counts closed delivery threads with no valid close time.
		Undated int `json:"undated"`
	} `json:"completion"`
	Velocity struct {
		PerWeek   *float64 `json:"perWeek"`
		Successes int      `json:"successes"`
	} `json:"velocity"`
	CycleTime struct {
		MedianMs *float64 `json:"medianMs"`
		Samples  int      `json:"samples"`
		// ExcludedTimestamps counts successes with no valid start time,
		// or a close before the start.
		ExcludedTimestamps int `json:"excludedTimestamps"`
	} `json:"cycleTime"`
	Workload struct {
		Label    string `json:"label,omitempty"` // "now"
		Total    int    `json:"total"`
		Starting int    `json:"starting"`
		Open     int    `json:"open"`
		Parked   int    `json:"parked"`
	} `json:"workload"`
	PRs struct {
		Created        int `json:"created"`
		Merged         int `json:"merged"`
		ClosedUnmerged int `json:"closedUnmerged"`
		OpenNow        int `json:"openNow"`
		Tracked        int `json:"tracked"`
		Excluded       struct {
			Window  int `json:"window"`
			Missing int `json:"missing"`
			Frozen  int `json:"frozen"`
		} `json:"excluded"`
		Coverage struct {
			Unread  int `json:"unread"`
			Errored int `json:"errored"`
			Gaps    int `json:"gaps"`
		} `json:"coverage"`
	} `json:"prs"`
	Usage       UsageMetrics `json:"usage"`
	TimeToSolve struct {
		MedianMs *float64 `json:"medianMs"`
		P90Ms    *float64 `json:"p90Ms"`
		Count    int      `json:"count"`
		// Flag says why the times are null ("No eligible resolved issues").
		Flag string `json:"flag,omitempty"`
		// NowUnresolved counts issues open now, or reopened: not samples.
		NowUnresolved int `json:"nowUnresolved"`
		// Dated.Invalid counts merges in the range with no valid duration.
		Dated struct {
			Invalid int `json:"invalid"`
		} `json:"dated"`
		// Undated counts issues whose relation to the range is unknown, by
		// reason: not-planned, no-resolving-pr, ambiguous, incomplete,
		// missing, inaccessible, invalid, no-resolution, unread.
		Undated map[string]int `json:"undated,omitempty"`
	} `json:"timeToSolve"`
	Population Population `json:"population"`
}

// UsageMetrics is a scope's model use (_desk-metrics.ts UsageMetrics). The
// range sums are null when the scope's usage is unknown.
type UsageMetrics struct {
	State              string   `json:"state"` // complete, partial, unknown, none
	Entries            *float64 `json:"entries"`
	Input              *float64 `json:"input"`
	Output             *float64 `json:"output"`
	CacheRead          *float64 `json:"cacheRead"`
	CacheWrite         *float64 `json:"cacheWrite"`
	TotalTokens        *float64 `json:"totalTokens"`
	Cost               *float64 `json:"cost"`
	CostEntries        *float64 `json:"costEntries"`
	ZeroCostEntries    *float64 `json:"zeroCostEntries"`
	UnknownCostEntries *float64 `json:"unknownCostEntries"`
	// SessionStates counts the counted sessions by their own knowledge.
	SessionStates struct {
		Complete int `json:"complete"`
		Partial  int `json:"partial"`
		Unknown  int `json:"unknown"`
	} `json:"sessionStates"`
	Sessions int `json:"sessions"`
	// Excluded counts the sessions that do not count.
	Excluded struct {
		Shared   int `json:"shared"`
		Unlinked int `json:"unlinked"`
	} `json:"excluded"`
	// Missing counts counted sessions whose conversation is gone.
	Missing int `json:"missing"`
	// Unattributed counts counted sessions with no repository, by reason.
	Unattributed struct {
		NoRepo     int `json:"noRepo"`
		Conflict   int `json:"conflict"`
		Unassigned int `json:"unassigned"`
	} `json:"unattributed"`
	// Skipped sums the entries not counted, or subsets not valid.
	Skipped struct {
		Inherited    int `json:"inherited"`
		Imported     int `json:"imported"`
		Malformed    int `json:"malformed"`
		Reasoning    int `json:"reasoning"`
		CacheWrite1h int `json:"cacheWrite1h"`
	} `json:"skipped"`
	// Residuals counts the counted sessions by their residual state.
	Residuals struct {
		Settled     int `json:"settled"`
		Pending     int `json:"pending"`
		Mismatch    int `json:"mismatch"`
		Unavailable int `json:"unavailable"`
		Absent      int `json:"absent"`
	} `json:"residuals"`
	// Undated is the use outside the range totals: with no date, and the
	// settled compaction residuals (nil when none: unknown, not 0).
	Undated struct {
		Counters UsageSum `json:"counters"`
		Residual *struct {
			Sessions int `json:"sessions"`
			Counters struct {
				Input       float64 `json:"input"`
				Output      float64 `json:"output"`
				CacheRead   float64 `json:"cacheRead"`
				CacheWrite  float64 `json:"cacheWrite"`
				TotalTokens float64 `json:"totalTokens"`
				Cost        float64 `json:"cost"`
			} `json:"counters"`
		} `json:"residual"`
	} `json:"undated"`
}

// UsageSum is a sum of model use; Cost is nil when no entry reported one.
type UsageSum struct {
	Entries            int      `json:"entries"`
	Input              float64  `json:"input"`
	Output             float64  `json:"output"`
	CacheRead          float64  `json:"cacheRead"`
	CacheWrite         float64  `json:"cacheWrite"`
	TotalTokens        float64  `json:"totalTokens"`
	Cost               *float64 `json:"cost"`
	CostEntries        int      `json:"costEntries"`
	ZeroCostEntries    int      `json:"zeroCostEntries"`
	UnknownCostEntries int      `json:"unknownCostEntries"`
}

// Population is which threads a scope counts (_desk-metrics.ts Population).
type Population struct {
	Delivery     int `json:"delivery"`
	Coordinators int `json:"coordinators"`
	Excluded     struct {
		AskOnly int `json:"askOnly"`
		NoWork  int `json:"noWork"`
	} `json:"excluded"`
	// Gone counts threads gone from the Desk: their facts still count.
	Gone int `json:"gone"`
}

// SourceView is the state of 1 of the dashboard's sources. Status is ok,
// stale, failed, partial or never; Kind is auth, rate, network, partial
// or other.
type SourceView struct {
	Status     string  `json:"status"`
	At         *Millis `json:"at"`
	OK         *bool   `json:"ok"`
	Kind       string  `json:"kind"`
	Error      string  `json:"error"`
	LastGoodAt *Millis `json:"lastGoodAt"`
	CheckedAt  *Millis `json:"checkedAt"`
}

// Dashboard is the Desk's delivery numbers over a range.
type Dashboard struct {
	AsOf    Millis `json:"asOf"`
	Choices struct {
		Owners []string `json:"owners"`
		Repos  []string `json:"repos"`
	} `json:"choices"`
	Coverage struct {
		Status        string  `json:"status"`
		Boundary      *Millis `json:"boundary"`
		BoundaryDay   string  `json:"boundaryDay"`
		InitializedAt *Millis `json:"initializedAt"`
		Sources       struct {
			Threads SourceView `json:"threads"`
			GitHub  struct {
				SourceView
				BackoffUntil *Millis `json:"backoffUntil"`
			} `json:"github"`
			Usage SourceView `json:"usage"`
		} `json:"sources"`
		Progress struct {
			GitHub struct {
				Pending  *int  `json:"pending"`
				Complete *bool `json:"complete"`
				// Overdue counts tracked refs whose next read is overdue.
				Overdue int `json:"overdue"`
			} `json:"github"`
			Usage struct {
				Pending           *int  `json:"pending"`
				Complete          *bool `json:"complete"`
				LedgerUnavailable *int  `json:"ledgerUnavailable"`
			} `json:"usage"`
		} `json:"progress"`
		Population  Population `json:"population"`
		Limitations []struct {
			Code string `json:"code"`
			Text string `json:"text"`
		} `json:"limitations"`
	} `json:"coverage"`
	Range struct {
		From string `json:"from"`
		To   string `json:"to"`
		// DayStart is midnight UTC of From; Start the effective start (the
		// recovery boundary when later); End the exclusive end.
		DayStart     Millis `json:"dayStart,omitempty"`
		Start        Millis `json:"start,omitempty"`
		End          Millis `json:"end,omitempty"`
		Days         int    `json:"days,omitempty"`
		PartialToday bool   `json:"partialToday,omitempty"`
		Clamped      bool   `json:"clamped,omitempty"`
	} `json:"range"`
	// Scope is the dashboard's scope: kind all, owner (Owner) or repo
	// (Owner and Repo).
	Scope struct {
		Kind  string `json:"kind"`
		Owner string `json:"owner,omitempty"`
		Repo  string `json:"repo,omitempty"`
	} `json:"scope"`
	Totals MetricsView `json:"totals"`
	Daily  []struct {
		Day       string `json:"day"`
		Successes int    `json:"successes"`
	} `json:"daily"`
	Rows struct {
		Projects []ProjectRow `json:"projects"`
		Owners   []struct {
			Owner   string      `json:"owner"`
			Metrics MetricsView `json:"metrics"`
		} `json:"owners"`
		// Unattributed is the numbers of the records with no repository;
		// nil when there are none.
		Unattributed *MetricsView `json:"unattributed"`
	} `json:"rows"`
	// Meter is the Desk's subscription meter (pi-pocket-team's `MeterView`);
	// nil when the server sends none.
	Meter *MeterView `json:"meter,omitempty"`
	// Agents is the list price of model use by named agent (pi-pocket-team's
	// `AgentCostView`); nil when the server sends none.
	Agents *AgentCost `json:"agents,omitempty"`
}

// AgentCost is the Desk's list price of model use, rolled up by named agent,
// today and over the last 7 days, split by provider and model. The server
// sorts the rows, the providers and the models by 7-day cost, highest first.
type AgentCost struct {
	At      Millis         `json:"at"`
	Partial bool           `json:"partial"` // the ledger does not cover 7 days yet
	Pending int            `json:"pending"` // conversations not attributed yet
	Rows    []AgentCostRow `json:"rows"`
}

// AgentCostRow is 1 agent's use, or the use the Desk could not attribute
// (kind "unattributed") or has not attributed yet (kind "pending"). Agent is
// the roster id, present only for kind "agent"; Label is always there to
// show. Sessions counts the distinct sessions with use in 7 days (for a
// pending row, the conversations).
type AgentCostRow struct {
	Kind      string              `json:"kind"` // agent, unattributed, pending
	Agent     string              `json:"agent,omitempty"`
	Label     string              `json:"label"`
	Sessions  int                 `json:"sessions"`
	Today     AgentCostTotals     `json:"today"`
	Days7     AgentCostTotals     `json:"days7"`
	Providers []AgentCostProvider `json:"providers"`
}

// AgentCostTotals is 1 span's use: its cost in US dollars at list price, its
// token counts, and how many answers it counts (with those that have no cost).
type AgentCostTotals struct {
	Cost        float64 `json:"cost"`
	Input       float64 `json:"input"`
	Output      float64 `json:"output"`
	CacheRead   float64 `json:"cacheRead"`
	CacheWrite  float64 `json:"cacheWrite"`
	Entries     int     `json:"entries"`
	UnknownCost int     `json:"unknownCost"`
}

// AgentCostProvider is 1 provider's part of a row's use, with its models'.
type AgentCostProvider struct {
	Provider string           `json:"provider"`
	Today    AgentCostTotals  `json:"today"`
	Days7    AgentCostTotals  `json:"days7"`
	Models   []AgentCostModel `json:"models"`
}

// AgentCostModel is 1 model's part of a provider's use.
type AgentCostModel struct {
	Model string          `json:"model"`
	Today AgentCostTotals `json:"today"`
	Days7 AgentCostTotals `json:"days7"`
}

// MeterView is the Desk's subscription meter: 1 row for each provider, as
// the server reads and projects it. Optional fields are absent when unknown.
type MeterView struct {
	At        Millis          `json:"at"`
	Providers []MeterProvider `json:"providers"`
	Coverage  MeterCoverage   `json:"coverage"`
	Hold      *float64        `json:"hold,omitempty"`
}

// MeterCoverage says how much of the usage ledger the server has read.
type MeterCoverage struct {
	Since    *Millis `json:"since,omitempty"`
	Complete bool    `json:"complete"`
	Done     int     `json:"done"`
	Total    int     `json:"total"`
}

// MeterProvider is 1 provider's subscription usage and ledger. Line is the
// server's text, with its times already in the server's zone.
type MeterProvider struct {
	Provider     string        `json:"provider"`
	Label        string        `json:"label"`
	Line         string        `json:"line"`
	Off          string        `json:"off,omitempty"`
	LastAttempt  *MeterAttempt `json:"lastAttempt,omitempty"`
	ReadAt       *Millis       `json:"readAt,omitempty"`
	MainWindowID string        `json:"mainWindowId,omitempty"`
	Windows      []MeterWindow `json:"windows"`
	Grants       []MeterGrant  `json:"grants,omitempty"`
	GrantsNote   string        `json:"grantsNote,omitempty"`
	Ledger       MeterLedger   `json:"ledger"`
}

// MeterAttempt is the server's last try to read a provider's report.
type MeterAttempt struct {
	At    Millis `json:"at"`
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
}

// MeterWindow is 1 usage window of a provider (a week, a model's week).
// State is "fresh", "stale" or "awaiting".
type MeterWindow struct {
	ID               string   `json:"id"`
	Label            string   `json:"label"`
	Scoped           bool     `json:"scoped"`
	State            string   `json:"state"`
	Percent          *float64 `json:"percent,omitempty"`
	ResetsAt         *Millis  `json:"resetsAt,omitempty"`
	Severity         string   `json:"severity,omitempty"`
	Active           bool     `json:"active"`
	BurnPerHour      *float64 `json:"burnPerHour,omitempty"`
	BurnSpanMinutes  *float64 `json:"burnSpanMinutes,omitempty"`
	HoursToFull      *float64 `json:"hoursToFull,omitempty"`
	FullBeforeReset  *bool    `json:"fullBeforeReset,omitempty"`
	ProjectedAtReset *float64 `json:"projectedAtReset,omitempty"`
	ResetSeenAt      *Millis  `json:"resetSeenAt,omitempty"`
}

// MeterGrant is a grant of extra resets that a provider gave.
type MeterGrant struct {
	Label      string  `json:"label"`
	Type       string  `json:"type,omitempty"`
	ResetsLeft float64 `json:"resetsLeft"`
	EndsAt     *Millis `json:"endsAt,omitempty"`
}

// MeterLedger is a provider's usage at the API's list price, in US dollars.
type MeterLedger struct {
	LastHour    float64          `json:"lastHour"`
	Today       float64          `json:"today"`
	Days7       float64          `json:"days7"`
	Partial     bool             `json:"partial"`
	Top         []MeterModelCost `json:"top"`
	UnknownCost *int             `json:"unknownCost,omitempty"`
}

// MeterModelCost is 1 model's list price in a ledger's top list.
type MeterModelCost struct {
	Model string  `json:"model"`
	Cost  float64 `json:"cost"`
}

// ProjectRow is one repository's numbers.
type ProjectRow struct {
	Repo    string      `json:"repo"`
	Owner   string      `json:"owner"`
	Metrics MetricsView `json:"metrics"`
}

// DeskDashboard reads the numbers from the UTC days from to to
// (YYYY-MM-DD; empty for the Desk's default range).
func (c *Client) DeskDashboard(ctx context.Context, from, to, owner, repo string) (*Dashboard, error) {
	q := url.Values{}
	if from != "" {
		q.Set("from", from)
	}
	if to != "" {
		q.Set("to", to)
	}
	if owner != "" {
		q.Set("owner", owner)
	}
	if repo != "" {
		q.Set("repo", repo)
	}
	path := "/api/x/desk/dashboard"
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	var out Dashboard
	err := c.Get(ctx, path, &out)
	return &out, err
}

// BoardRow is one row of shift work on the goal board.
type BoardRow struct {
	ID        int    `json:"id"`
	Rev       int    `json:"rev"`
	State     string `json:"state"` // proposed, picked, waiting, starting, launched, failed, unknown, dropped
	Agent     string `json:"agent"`
	Repo      string `json:"repo,omitempty"`
	Title     string `json:"title"`
	Task      string `json:"task"`
	Objective string `json:"objective,omitempty"`
	StopWhen  string `json:"stopWhen"`
	Max       int    `json:"max"`
	Until     string `json:"until"`
	Worker    string `json:"worker,omitempty"`
	Start     string `json:"start,omitempty"`
	PRCheck   *struct {
		PR     int    `json:"pr,omitempty"`
		Repo   string `json:"repo,omitempty"`
		Checks string `json:"checks,omitempty"`
		Label  string `json:"label,omitempty"`
	} `json:"prCheck,omitempty"`
	Kind        string `json:"kind"`
	Note        string `json:"note,omitempty"`
	Order       int    `json:"order"`
	By          string `json:"by"`
	Thread      string `json:"thread,omitempty"`
	LaunchedAt  Millis `json:"launchedAt,omitempty"`
	ChangedAt   Millis `json:"changedAt"`
	Error       string `json:"error,omitempty"`
	Next        string `json:"next,omitempty"`
	ThreadState string `json:"threadState,omitempty"`
	ShiftEnded  bool   `json:"shiftEnded,omitempty"`
	// StartAt and UntilAt are the times the pick bound the row's start and
	// until to; 0 before a pick.
	StartAt Millis `json:"startAt,omitempty"`
	UntilAt Millis `json:"untilAt,omitempty"`
	// Attempts are the row's start attempts, oldest first.
	Attempts []BoardAttempt `json:"attempts,omitempty"`
	// Held is the meter's hold of a waiting row: its reason, and when that
	// reason was first seen; nil when the row is not held.
	Held *BoardHeld `json:"held,omitempty"`
}

// BoardAttempt is 1 start attempt of a board row. Outcome (started, cap,
// refused, unknown) is empty while the attempt is in flight.
type BoardAttempt struct {
	N       int    `json:"n"`
	At      Millis `json:"at"`
	Outcome string `json:"outcome,omitempty"`
	Thread  string `json:"thread,omitempty"`
	Error   string `json:"error,omitempty"`
	Minutes *int   `json:"minutes,omitempty"`
}

// BoardHeld is why the meter holds a board row.
type BoardHeld struct {
	Reason string `json:"reason"`
	At     Millis `json:"at"`
}

// Board is the goal board of one supervisor.
type Board struct {
	Supervisors []int          `json:"supervisors"`
	Supervisor  *int           `json:"supervisor"`
	Titles      map[string]any `json:"titles"`
	Rows        []BoardRow     `json:"rows"`
	Limits      *struct {
		Line      string `json:"line"`
		AtOnce    int    `json:"atOnce"`
		Running   int    `json:"running"`
		Cap       int    `json:"cap"`
		Counted   int    `json:"counted"`
		Reserve   int    `json:"reserve"`
		Rounds    int    `json:"rounds"`
		RoundsMax int    `json:"roundsMax"`
	} `json:"limits"`
}

// DeskBoard reads the board of supervisor (0 for the Desk's choice).
func (c *Client) DeskBoard(ctx context.Context, supervisor int) (*Board, error) {
	path := "/api/x/desk/board"
	if supervisor != 0 {
		path += "?supervisor=" + strconv.Itoa(supervisor)
	}
	var out Board
	err := c.Get(ctx, path, &out)
	return &out, err
}

// BoardBody is the exact operation payload before its retry key. It excludes
// display-only row facts, so a refresh cannot change an uncertain retry's key.
func BoardBody(op string, row *BoardRow, launch []BoardRow, fields map[string]any, thread string) map[string]any {
	body := map[string]any{"op": op}
	if row != nil {
		body["row"], body["rev"] = row.ID, row.Rev
	}
	if op == "pick" || op == "unpick" {
		if row != nil {
			launch = []BoardRow{*row}
		}
		delete(body, "row")
		delete(body, "rev")
	}
	if fields != nil {
		body["fields"] = fields
	}
	if thread != "" {
		body["thread"] = thread
	}
	if op == "launch" || op == "pick" || op == "unpick" {
		rows := make([]map[string]int, len(launch))
		for i, r := range launch {
			rows[i] = map[string]int{"row": r.ID, "rev": r.Rev}
		}
		body["rows"] = rows
	}
	return body
}

type BoardResult struct {
	Text string   `json:"text"`
	Pass []string `json:"pass"`
}

// BoardOp sends one revision-checked owner operation with its retry key.
func (c *Client) BoardOp(ctx context.Context, supervisor int, op, key string, row *BoardRow, launch []BoardRow, fields map[string]any, thread string) (*BoardResult, error) {
	body := BoardBody(op, row, launch, fields, thread)
	body["key"] = key
	var out BoardResult
	err := c.Post(ctx, "/api/x/desk/board/"+strconv.Itoa(supervisor), body, &out)
	if err != nil {
		return nil, fmt.Errorf("board %s: %w", op, err)
	}
	return &out, nil
}

type OtherPR struct {
	Ref    string `json:"ref"`
	Title  string `json:"title"`
	URL    string `json:"url"`
	Author string `json:"author"`
}

type DeskIssues struct {
	OK    bool          `json:"ok"`
	Off   bool          `json:"off"`
	Error string        `json:"error"`
	At    Millis        `json:"at"`
	Items []QueuedIssue `json:"items"`
	// Incomplete are the parts of the queue read that are not complete,
	// in short lines.
	Incomplete []string `json:"incomplete,omitempty"`
	// Ignored are the signals that do not count.
	Ignored []IgnoredIssue `json:"ignored,omitempty"`
}

// IgnoredIssue is a queue signal that does not count: who made it
// ("unknown" when not known), and when.
type IgnoredIssue struct {
	Ref    string `json:"ref"`
	Signal string `json:"signal"`
	Actor  string `json:"actor"`
	At     Millis `json:"at"`
}

type QueuedIssue struct {
	Ref    string   `json:"ref"`
	Title  string   `json:"title"`
	URL    string   `json:"url"`
	Urgent bool     `json:"urgent"`
	Agent  string   `json:"agent"`
	Owners []string `json:"owners"`
	// Signal is the newest counted signal: "label" or "assigned".
	Signal string   `json:"signal,omitempty"`
	Names  []string `json:"names"`
	By     string   `json:"by"`
	// At is when By made the newest counted signal.
	At         Millis   `json:"at,omitempty"`
	FixedBy    []string `json:"fixedBy"`
	Unverified bool     `json:"unverified"`
	// Parts counts the merged PRs that did only a part of the issue.
	Parts   int `json:"parts,omitempty"`
	Threads []struct {
		ID   string `json:"id"`
		Word string `json:"word"`
	} `json:"threads"`
}

type CompletedPlan struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Lead    string `json:"lead"`
	Outcome string `json:"outcome"`
	EndedAt Millis `json:"endedAt"`
	Rounds  int    `json:"rounds"`
	Failed  int    `json:"failed"`
	Session int    `json:"session"`
	Tasks   *struct {
		Done  int `json:"done"`
		Total int `json:"total"`
	} `json:"tasks"`
}

func (c *Client) CompletedPlans(ctx context.Context) ([]CompletedPlan, error) {
	var out struct {
		Plans []CompletedPlan `json:"plans"`
	}
	err := c.Get(ctx, "/api/x/desk/plans/completed", &out)
	return out.Plans, err
}

// DeskFile reads one exported Markdown file. The server validates the path,
// containment, file type and size; Pocket sends no local filesystem request.
func (c *Client) DeskFile(ctx context.Context, path string) (string, error) {
	var out struct {
		Text string `json:"text"`
	}
	err := c.Get(ctx, "/api/x/desk/file?path="+url.QueryEscape(path), &out)
	return out.Text, err
}

type DashboardQuery struct {
	From, To, Owner, Repo string
	Unattributed          bool
}

type DashboardRecords struct {
	Threads []struct {
		ID    string   `json:"id"`
		Repo  string   `json:"repo"`
		State string   `json:"state"`
		Kind  string   `json:"kind"`
		Gone  bool     `json:"gone"`
		PRs   []string `json:"prs"`
	} `json:"threads"`
	PRs []struct {
		Ref     string   `json:"ref"`
		State   string   `json:"state"`
		Events  []string `json:"events"`
		Threads []string `json:"threads"`
	} `json:"prs"`
	Truncated struct {
		Threads int `json:"threads"`
		PRs     int `json:"prs"`
	} `json:"truncated"`
}

func (c *Client) DashboardRecords(ctx context.Context, q DashboardQuery) (*DashboardRecords, error) {
	values := url.Values{"from": {q.From}, "to": {q.To}}
	if q.Owner != "" {
		values.Set("owner", q.Owner)
	}
	if q.Repo != "" {
		values.Set("repo", q.Repo)
	}
	if q.Unattributed {
		values.Set("unattributed", "1")
	}
	var out DashboardRecords
	err := c.Get(ctx, "/api/x/desk/dashboard/records?"+values.Encode(), &out)
	return &out, err
}
