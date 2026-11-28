package pocket

import (
	"context"
	"fmt"
	"net/url"
)

type PlanAsk struct {
	ID       string   `json:"id"`
	Text     string   `json:"text"`
	Options  []string `json:"options"`
	Open     bool     `json:"open"`
	Written  bool     `json:"written"`
	Gen      int      `json:"gen"`
	Criteria []struct {
		ID    string `json:"id"`
		Label string `json:"label"`
	} `json:"criteria"`
	Marks  map[string]string `json:"marks"`
	Answer *struct {
		Words string `json:"words"`
		By    string `json:"by"`
		At    Millis `json:"at"`
	} `json:"answer"`
	Why *struct {
		Text string `json:"text"`
		At   Millis `json:"at,omitempty"`
		By   string `json:"by,omitempty"`
	} `json:"why"`
	Resolved *struct {
		Why string `json:"why"`
		By  string `json:"by,omitempty"`
	} `json:"resolved"`
	Findings []PlanFinding `json:"findings"`
	// History is the ask's earlier answers, oldest first: a reopen moves
	// the answer, its why, marks and write here.
	History []PlanAskHistory `json:"history,omitempty"`
}

// PlanAskHistory is 1 earlier answer of a plan ask, and its reopen.
type PlanAskHistory struct {
	Answer struct {
		At    Millis `json:"at"`
		By    string `json:"by"`
		Words string `json:"words"`
	} `json:"answer"`
	Why *struct {
		Text string `json:"text"`
		At   Millis `json:"at"`
		By   string `json:"by,omitempty"`
	} `json:"why,omitempty"`
	Marks   map[string]string `json:"marks,omitempty"`
	Written *struct {
		At  Millis `json:"at"`
		Rev string `json:"rev"`
		Key string `json:"key"`
		Gen int    `json:"gen"`
	} `json:"written,omitempty"`
	Reopened struct {
		At  Millis `json:"at"`
		By  string `json:"by"`
		Key string `json:"key"`
	} `json:"reopened"`
}

// PlanFinding is a consult's answer. An ask's findings carry ID, Agent,
// Stance and Summary; the plan's findings carry the rest too.
type PlanFinding struct {
	ID      string `json:"id"`
	Kind    string `json:"kind,omitempty"` // consult
	Agent   string `json:"agent"`
	Stance  string `json:"stance"`
	Summary string `json:"summary"`
	Ask     string `json:"ask,omitempty"`
	At      Millis `json:"at,omitempty"`
	Key     string `json:"key,omitempty"`
}
type PlanComment struct {
	ID      string `json:"id"`
	Section string `json:"section"`
	Text    string `json:"text"`
	By      string `json:"by"`
	State   string `json:"state"`
	Rev     string `json:"rev"`
	At      Millis `json:"at,omitempty"`
	Key     string `json:"key,omitempty"`
	// Settled is the write that settled the comment, or the dismissal.
	Settled *struct {
		At  Millis `json:"at"`
		By  string `json:"by"`
		Rev string `json:"rev,omitempty"`
	} `json:"settled,omitempty"`
}
type PlanTask struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Agent string `json:"agent"`
	Repo  string `json:"repo"`
	// After is "closeout" when host or owner steps remain after the
	// merge.
	After      string   `json:"after,omitempty"`
	State      string   `json:"state"`
	Acceptance []string `json:"acceptance"`
	Deps       []string `json:"deps"`
	// Attempts are every delivery of the task, oldest first.
	Attempts []PlanAttempt `json:"attempts,omitempty"`
	// Carried is set when the task was carried from an older graph as
	// done.
	Carried *struct {
		Graph   int    `json:"graph"`
		Why     string `json:"why"`
		Recheck bool   `json:"recheck,omitempty"`
	} `json:"carried,omitempty"`
}

// PlanAttempt is 1 delivery of a plan task: its thread, its PRs (with the
// merged head when one merged) and how it ended (merged, no-change,
// stopped), when it did.
type PlanAttempt struct {
	Thread string `json:"thread"`
	At     Millis `json:"at"`
	Repo   string `json:"repo,omitempty"`
	PRs    []struct {
		Ref  string `json:"ref"`
		Head string `json:"head,omitempty"`
	} `json:"prs"`
	Grace Millis `json:"grace,omitempty"`
	End   *struct {
		At       Millis `json:"at"`
		How      string `json:"how"`
		NoChange *struct {
			Reason   string `json:"reason"`
			Evidence string `json:"evidence"`
		} `json:"noChange,omitempty"`
	} `json:"end,omitempty"`
}

// PlanChange is 1 section that changed since the last approval: its
// heading now (or then, when it is gone), how (changed, added, removed),
// and its line diff, cut short when Cut.
type PlanChange struct {
	ID      string     `json:"id"`
	Heading string     `json:"heading"`
	How     string     `json:"how"`
	Lines   []DiffLine `json:"lines"`
	Cut     bool       `json:"cut"`
}

// DiffLine is 1 line of a line diff: Op is " " (kept), "-" or "+".
type DiffLine struct {
	Op   string `json:"op"`
	Text string `json:"text"`
}

// PlanVerification is a plan's whole-plan check: its threads, and each
// round's result, oldest first.
type PlanVerification struct {
	Threads []string `json:"threads"`
	Rounds  []struct {
		At       Millis              `json:"at"`
		By       string              `json:"by"`
		Reviewer string              `json:"reviewer"`
		Heads    map[string][]string `json:"heads"`
		Pass     bool                `json:"pass"`
		Tasks    []struct {
			Task     string `json:"task"`
			Pass     bool   `json:"pass"`
			Evidence string `json:"evidence"`
		} `json:"tasks"`
		Key    string `json:"key"`
		Thread string `json:"thread,omitempty"`
	} `json:"rounds"`
	// Bound is the approval each verification thread checks, by thread id.
	Bound map[string]struct {
		Rev      string `json:"rev"`
		Graph    int    `json:"graph"`
		Approval string `json:"approval"`
	} `json:"bound,omitempty"`
}
type PlanGraph struct {
	Version int        `json:"version"`
	State   string     `json:"state"`
	Rev     string     `json:"rev"`
	Tasks   []PlanTask `json:"tasks"`
}
type PlanSection struct {
	ID       string        `json:"id"`
	Heading  string        `json:"heading"`
	Text     string        `json:"text"`
	Desk     bool          `json:"desk"`
	Asks     []PlanAsk     `json:"asks"`
	Comments []PlanComment `json:"comments"`
}
type PlanView struct {
	ID            string        `json:"id"`
	Title         string        `json:"title"`
	State         string        `json:"state"`
	Rev           string        `json:"rev"`
	Lead          string        `json:"lead"`
	Idea          string        `json:"idea"`
	File          string        `json:"file"`
	Session       int           `json:"session"`
	Preamble      string        `json:"preamble"`
	Waiting       []string      `json:"waiting"`
	Settled       bool          `json:"settled"`
	Sections      []PlanSection `json:"sections"`
	Graph         *PlanGraph    `json:"graph"`
	ApprovedGraph *PlanGraph    `json:"approvedGraph"`
	CanApprove    bool          `json:"canApprove"`
	ApproveOff    string        `json:"approveOff"`
	CanRevise     bool          `json:"canRevise"`
	// Approval is the last approval: the revision and graph version it
	// approved, by whom and when; nil before one.
	Approval *struct {
		Rev   string `json:"rev"`
		Graph int    `json:"graph"`
		By    string `json:"by"`
		At    Millis `json:"at"`
	} `json:"approval,omitempty"`
	// Revising is the scope change in force: no task is delegated until
	// the owner approves a new revision.
	Revising *struct {
		At    Millis   `json:"at"`
		By    string   `json:"by"`
		Why   string   `json:"why"`
		Tasks []string `json:"tasks"`
	} `json:"revising,omitempty"`
	// Verification is the whole-plan check; nil before it starts.
	Verification *PlanVerification `json:"verification,omitempty"`
	// Budget is the failed verification rounds since the approval, and the
	// most there may be.
	Budget struct {
		Failed int `json:"failed"`
		Max    int `json:"max"`
	} `json:"budget"`
	// Changes are the sections that changed since the last approval;
	// absent before an approval.
	Changes  []PlanChange `json:"changes,omitempty"`
	Progress struct {
		Steps []struct {
			ID     string `json:"id"`
			Label  string `json:"label"`
			State  string `json:"state"`
			Detail string `json:"detail"`
			// At is when the plan reached the step.
			At Millis `json:"at,omitempty"`
		} `json:"steps"`
		// Ended is how the plan ended (done, dropped), when it did.
		Ended string `json:"ended,omitempty"`
	} `json:"progress"`
	Consults []struct {
		ID       string `json:"id"`
		Agent    string `json:"agent"`
		State    string `json:"state"`
		Ask      string `json:"ask,omitempty"`
		Question string `json:"question"`
		At       Millis `json:"at,omitempty"`
		Age      Millis `json:"age"`
		Finding  string `json:"finding,omitempty"`
		// End is how the consult ended with no finding: why is timeout,
		// stopped or plan.
		End *struct {
			At   Millis `json:"at"`
			Why  string `json:"why"`
			By   string `json:"by,omitempty"`
			Text string `json:"text,omitempty"`
		} `json:"end,omitempty"`
		CanStop bool `json:"canStop"`
	} `json:"consults"`
	Findings []PlanFinding `json:"findings"`
}
type PlanRoster struct {
	Leads []struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"leads"`
	Supervisors []int `json:"supervisors"`
	StartPlan   bool  `json:"startPlan"`
	Plans       struct {
		Open int `json:"open"`
		Max  int `json:"max"`
	} `json:"plans"`
}

func (c *Client) DeskPlan(ctx context.Context, id string) (*PlanView, error) {
	var out PlanView
	err := c.Get(ctx, "/api/x/desk/plans/"+url.PathEscape(id), &out)
	return &out, err
}
func (c *Client) PlanAction(ctx context.Context, id, action string, body map[string]any) error {
	switch action {
	case "approve", "changes", "comment", "revise":
	default:
		return fmt.Errorf("unknown plan action")
	}
	return c.Post(ctx, "/api/x/desk/plans/"+url.PathEscape(id)+"/"+action, body, nil)
}
func (c *Client) PlanAskAction(ctx context.Context, id, action string, body map[string]any) error {
	switch action {
	case "answer", "marks", "reopen":
	default:
		return fmt.Errorf("unknown plan ask action")
	}
	return c.Post(ctx, "/api/x/desk/asks/"+url.PathEscape(id)+"/"+action, body, nil)
}
func (c *Client) DismissPlanComment(ctx context.Context, id, comment string) error {
	return c.Post(ctx, "/api/x/desk/plans/"+url.PathEscape(id)+"/comments/"+url.PathEscape(comment)+"/dismiss", map[string]any{}, nil)
}
func (c *Client) StopPlanConsult(ctx context.Context, id, consult string) error {
	return c.Post(ctx, "/api/x/desk/plans/"+url.PathEscape(id)+"/consults/"+url.PathEscape(consult)+"/stop", map[string]any{}, nil)
}
func (c *Client) PlanRoster(ctx context.Context) (*PlanRoster, error) {
	var out PlanRoster
	err := c.Get(ctx, "/api/x/desk/roster", &out)
	return &out, err
}
func (c *Client) NewPlan(ctx context.Context, session int, body map[string]any) (string, error) {
	var out struct {
		Plan string `json:"plan"`
	}
	err := c.Post(ctx, fmt.Sprintf("/api/x/desk/plans/new/%d", session), body, &out)
	return out.Plan, err
}
