package pocket

import (
	"context"
	"fmt"
	"strconv"
)

// Routes of Pi Pocket v0.30 that Pocket did not call before its NSGo
// client: extension commands, project trust, a session's instructions and
// goal, forks from an entry and resends, a partial entry in full, the
// transcript's images, Try now on a provider limit, a failed subagent
// dealt with, spend and budgets, the server's defaults, and the Desk's
// resolve of seeded threads (src/server/http/conversation-routes.ts and
// api.ts; pi-pocket-team's desk.ts).

// RunExtensionCommand runs an extension's slash command (one of the
// hello's ExtensionCommands, by its ID) in session id with args. requestID
// makes a retry find the first run. It returns the run's task id.
func (c *Client) RunExtensionCommand(ctx context.Context, id int, commandID, args, requestID string) (int, error) {
	var out struct {
		TaskID int `json:"taskId"`
	}
	err := c.Post(ctx, conv(id, "extension-commands"), map[string]any{"commandId": commandID, "args": args, "requestId": requestID}, &out)
	return out.TaskID, err
}

// ProjectTrust is whether Pi trusts a session's project, which its own
// skills wait on.
type ProjectTrust struct {
	// Folder is the session's folder, links resolved; Parent the folder
	// above it, which "trust-parent" trusts.
	Folder string `json:"folder"`
	Parent string `json:"parent,omitempty"`
	// Saved is the decision saved for the folder or the nearest above it.
	Saved *struct {
		Path    string `json:"path"`
		Trusted bool   `json:"trusted"`
	} `json:"saved"`
	// DefaultProjectTrust is Pi's setting for a folder with no decision.
	DefaultProjectTrust string `json:"defaultProjectTrust"`
	Trusted             bool   `json:"trusted"`
	// Folders are the project's .agents/skills/ folders, and Skills the
	// skills in them, which load only while Pi trusts it.
	Folders []string     `json:"folders"`
	Skills  []TrustSkill `json:"skills"`
	// OwnSkills are the skills in its .pi/skills/, which load unless Pi
	// was told not to trust it.
	OwnSkills []TrustSkill `json:"ownSkills"`
	// Settings says the project has a .pi/settings.json, whose model
	// defaults need trust.
	Settings bool `json:"settings"`
	// Ask says the owner is to be asked: the project has skills or
	// settings that need trust, and nothing decides for it.
	Ask bool `json:"ask"`
	// Unreadable says Pi's trust store cannot be read: nothing is
	// trusted, and no answer can be saved.
	Unreadable bool `json:"unreadable,omitempty"`
}

// TrustSkill is a skill of a project.
type TrustSkill struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

// The answers to project trust.
const (
	TrustProject    = "trust"
	TrustParent     = "trust-parent"
	DistrustProject = "distrust"
)

// ProjectTrust reads whether Pi trusts session id's project.
func (c *Client) ProjectTrust(ctx context.Context, id int) (*ProjectTrust, error) {
	var out ProjectTrust
	if err := c.Get(ctx, conv(id, "trust"), &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// SetProjectTrust answers project trust for session id (the owner's):
// TrustProject, TrustParent or DistrustProject.
func (c *Client) SetProjectTrust(ctx context.Context, id int, choice string) (*ProjectTrust, error) {
	var out ProjectTrust
	if err := c.Post(ctx, conv(id, "trust"), map[string]any{"choice": choice}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// SetInstructions sets session id's instructions for Pi; empty clears
// them. The server keeps at most 8000 characters.
func (c *Client) SetInstructions(ctx context.Context, id int, text string) error {
	return c.Post(ctx, conv(id, "instructions"), map[string]any{"text": text}, nil)
}

// SetGoal makes Pi keep working in session id until command passes.
func (c *Client) SetGoal(ctx context.Context, id int, command string) error {
	return c.Post(ctx, conv(id, "goal"), map[string]any{"command": command}, nil)
}

// ClearGoal drops session id's goal.
func (c *Client) ClearGoal(ctx context.Context, id int) error {
	return c.Post(ctx, conv(id, "goal"), map[string]any{"clear": true}, nil)
}

// ForkFrom forks session id from entry, one of Pi's finished replies, in
// a worktree of its own when worktree is set, and returns the new session.
func (c *Client) ForkFrom(ctx context.Context, id, entry int, worktree bool) (int, error) {
	body := map[string]any{"entryId": entry}
	if worktree {
		body["worktree"] = true
	}
	var out struct {
		ID int `json:"id"`
	}
	err := c.Post(ctx, conv(id, "fork"), body, &out)
	return out.ID, err
}

// Resend sends entry, one of the person's messages, again in a fork that
// ends just before it: with text in its place when text is set, on model
// when model is set. It returns the new session.
func (c *Client) Resend(ctx context.Context, id, entry int, text *string, model *ModelRef) (int, error) {
	body := map[string]any{"entryId": entry}
	if text != nil {
		body["text"] = *text
	}
	if model != nil {
		body["model"] = model
	}
	var out struct {
		ID int `json:"id"`
	}
	err := c.Post(ctx, conv(id, "resend"), body, &out)
	return out.ID, err
}

// FullEntry reads entry of session id in full, for an entry the view
// sends shortened.
func (c *Client) FullEntry(ctx context.Context, id, entry int) (*Entry, error) {
	var out Entry
	if err := c.Get(ctx, conv(id, "entry/"+strconv.Itoa(entry)), &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// maxEntryImage is the largest image of an entry Pocket reads.
const maxEntryImage = 25 << 20

// EntryImage reads image i of entry in session id. Stored entries never
// change, so its bytes do not either.
func (c *Client) EntryImage(ctx context.Context, id, entry, i int) ([]byte, error) {
	return c.readFileBytes(ctx, conv(id, fmt.Sprintf("image/%d/%d", entry, i)), maxEntryImage)
}

// RetryLimit makes a run that waits for its provider's limit try now. It
// reports whether one did.
func (c *Client) RetryLimit(ctx context.Context, id int) (bool, error) {
	var out struct {
		OK bool `json:"ok"`
	}
	err := c.Post(ctx, conv(id, "limit/retry"), map[string]any{}, &out)
	return out.OK, err
}

// Dismissal is what dealing with a failed subagent did.
type Dismissal struct {
	Dismissed bool `json:"dismissed"`
	// Newer says it failed again since the failure the person saw.
	Newer bool `json:"newer,omitempty"`
}

// DismissSubagent deals with failed subagent id (its conversation): at is
// the failure the person saw (its answeredAt).
func (c *Client) DismissSubagent(ctx context.Context, id int, at Millis) (Dismissal, error) {
	var out Dismissal
	err := c.Post(ctx, conv(id, "dismiss"), map[string]any{"at": at}, &out)
	return out, err
}

// SpendSummary is what Pi spent: each session's (its subagents' with it)
// and each person's, with their budgets; Total only for the owner.
type SpendSummary struct {
	Total    *float64 `json:"total,omitempty"`
	Sessions []struct {
		ID     int      `json:"id"`
		Title  string   `json:"title"`
		Spent  float64  `json:"spent"`
		Budget *float64 `json:"budget,omitempty"`
	} `json:"sessions"`
	People []struct {
		ID     string   `json:"id"`
		Name   string   `json:"name"`
		Spent  float64  `json:"spent"`
		Budget *float64 `json:"budget,omitempty"`
	} `json:"people"`
}

// Spend reads what Pi spent.
func (c *Client) Spend(ctx context.Context) (*SpendSummary, error) {
	var out SpendSummary
	if err := c.Get(ctx, "/api/spend", &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// SetSessionBudget sets session id's budget in dollars; nil clears it.
func (c *Client) SetSessionBudget(ctx context.Context, id int, budget *float64) error {
	return c.Post(ctx, "/api/spend", map[string]any{"session": strconv.Itoa(id), "budget": budget}, nil)
}

// SetPersonBudget sets person's budget in dollars; nil clears it.
func (c *Client) SetPersonBudget(ctx context.Context, person string, budget *float64) error {
	return c.Post(ctx, "/api/spend", map[string]any{"person": person, "budget": budget}, nil)
}

// The server's settings the owner changes (POST /api/settings), one at a
// time.
const (
	SettingApprovalRule   = "approvalRule"
	SettingDefaultModel   = "defaultModel"
	SettingPipCompactAt   = "pipCompactAt"
	SettingSubagentModels = "subagentModels"
	SettingLimitWaitHours = "limitWaitHours"
)

// SetServerSetting changes one of the server's settings.
func (c *Client) SetServerSetting(ctx context.Context, name string, value any) error {
	return c.Post(ctx, "/api/settings", map[string]any{name: value}, nil)
}

// DeskResolve fills in the session of the Desk's seeded and found threads
// that supervisor (its conversation) holds, from their addresses. It
// returns how many it resolved.
func (c *Client) DeskResolve(ctx context.Context, supervisor int) (int, error) {
	var out struct {
		Resolved int `json:"resolved"`
	}
	err := c.Post(ctx, "/api/x/desk/resolve/"+strconv.Itoa(supervisor), map[string]any{}, &out)
	return out.Resolved, err
}
