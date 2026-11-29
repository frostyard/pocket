package pocket

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

// ownerRoute is one request the client sends and the answer it gets.
type ownerRoute struct {
	method, path string
	// body is the JSON the request carries, compared after decoding; "" for none.
	body, answer string
	call         func(c *Client) (any, error)
	want         any
}

func TestOwnerRoutesSpeakTheServersProtocol(t *testing.T) {
	text := "edited"
	two := 2.5
	routes := []ownerRoute{
		{"POST", "/api/c/7/extension-commands", `{"commandId":"team.shift","args":"status","requestId":"r1"}`, `{"taskId":41}`,
			func(c *Client) (any, error) {
				return c.RunExtensionCommand(context.Background(), 7, "team.shift", "status", "r1")
			}, 41},
		{"GET", "/api/c/7/trust", "", `{"folder":"/srv/p","trusted":false,"saved":null,"defaultProjectTrust":"ask","folders":["/srv/p/.agents/skills"]}`,
			func(c *Client) (any, error) {
				p, err := c.ProjectTrust(context.Background(), 7)
				return p.Folders[0], err
			}, "/srv/p/.agents/skills"},
		{"POST", "/api/c/7/trust", `{"choice":"trust-parent"}`, `{"folder":"/srv/p","trusted":true}`,
			func(c *Client) (any, error) {
				p, err := c.SetProjectTrust(context.Background(), 7, TrustParent)
				return p.Trusted, err
			}, true},
		{"POST", "/api/c/7/instructions", `{"text":"Be brief"}`, `{"ok":true}`,
			func(c *Client) (any, error) { return nil, c.SetInstructions(context.Background(), 7, "Be brief") }, nil},
		{"POST", "/api/c/7/goal", `{"command":"make test"}`, `{"ok":true}`,
			func(c *Client) (any, error) { return nil, c.SetGoal(context.Background(), 7, "make test") }, nil},
		{"POST", "/api/c/7/goal", `{"clear":true}`, `{"ok":true}`,
			func(c *Client) (any, error) { return nil, c.ClearGoal(context.Background(), 7) }, nil},
		{"POST", "/api/c/7/fork", `{"entryId":12,"worktree":true}`, `{"id":9}`,
			func(c *Client) (any, error) { return c.ForkFrom(context.Background(), 7, 12, true) }, 9},
		{"POST", "/api/c/7/resend", `{"entryId":11,"text":"edited","model":{"provider":"anthropic","modelId":"claude-opus-5-5"}}`, `{"id":10}`,
			func(c *Client) (any, error) {
				return c.Resend(context.Background(), 7, 11, &text, &ModelRef{Provider: "anthropic", ModelID: "claude-opus-5-5"})
			}, 10},
		{"GET", "/api/c/7/entry/11", "", `{"id":11,"kind":"user","text":"the whole text"}`,
			func(c *Client) (any, error) { e, err := c.FullEntry(context.Background(), 7, 11); return e.Text, err }, "the whole text"},
		{"POST", "/api/c/7/limit/retry", `{}`, `{"ok":true}`,
			func(c *Client) (any, error) { return c.RetryLimit(context.Background(), 7) }, true},
		{"POST", "/api/c/8/dismiss", `{"at":1700}`, `{"dismissed":false,"newer":true}`,
			func(c *Client) (any, error) { return c.DismissSubagent(context.Background(), 8, 1700) }, Dismissal{Newer: true}},
		{"GET", "/api/spend", "", `{"total":3.5,"sessions":[{"id":1,"title":"A","spent":2,"budget":5}],"people":[]}`,
			func(c *Client) (any, error) {
				s, err := c.Spend(context.Background())
				return *s.Sessions[0].Budget, err
			}, 5.0},
		{"POST", "/api/spend", `{"session":"7","budget":2.5}`, `{"ok":true}`,
			func(c *Client) (any, error) { return nil, c.SetSessionBudget(context.Background(), 7, &two) }, nil},
		{"POST", "/api/spend", `{"person":"u2","budget":null}`, `{"ok":true}`,
			func(c *Client) (any, error) { return nil, c.SetPersonBudget(context.Background(), "u2", nil) }, nil},
		{"POST", "/api/settings", `{"limitWaitHours":6}`, `{"ok":true}`,
			func(c *Client) (any, error) {
				return nil, c.SetServerSetting(context.Background(), SettingLimitWaitHours, 6)
			}, nil},
		{"POST", "/api/x/desk/resolve/1", `{}`, `{"resolved":2}`,
			func(c *Client) (any, error) { return c.DeskResolve(context.Background(), 1) }, 2},
	}
	for _, r := range routes {
		t.Run(r.method+" "+r.path, func(t *testing.T) {
			c, _ := NewClient("https://example.org", "test")
			c.HTTP = &http.Client{Transport: sessionToolTransport(func(req *http.Request) (*http.Response, error) {
				if req.Method != r.method || req.URL.Path != r.path {
					t.Errorf("request %s %s, want %s %s", req.Method, req.URL.Path, r.method, r.path)
				}
				if req.Header.Get("Authorization") != "Bearer test" || req.Header.Get("X-Pocket") != "1" || req.Header.Get("Cookie") != "" {
					t.Errorf("headers %v", req.Header)
				}
				if r.body != "" {
					data, _ := io.ReadAll(req.Body)
					var got, want any
					if err := json.Unmarshal(data, &got); err != nil {
						t.Fatalf("body %s: %v", data, err)
					}
					_ = json.Unmarshal([]byte(r.body), &want)
					if g, _ := json.Marshal(got); string(g) != mustJSON(want) {
						t.Errorf("body %s, want %s", g, mustJSON(want))
					}
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(r.answer)), Header: make(http.Header)}, nil
			})}
			got, err := r.call(c)
			if err != nil {
				t.Fatal(err)
			}
			if r.want != nil && got != r.want {
				t.Errorf("got %#v, want %#v", got, r.want)
			}
		})
	}
}

func TestProjectTrustDecodesWhatTheBarAsksAbout(t *testing.T) {
	var p ProjectTrust
	if err := json.Unmarshal([]byte(`{"folder":"/srv/p","parent":"/srv","saved":null,"defaultProjectTrust":"ask","trusted":false,
		"folders":["/srv/p/.agents/skills"],"skills":[{"name":"deploy","description":"Ship it"}],"ownSkills":[{"name":"lint","description":""}],
		"settings":true,"ask":true}`), &p); err != nil {
		t.Fatal(err)
	}
	if !p.Ask || !p.Settings || p.Unreadable || len(p.Skills) != 1 || p.Skills[0].Name != "deploy" || p.OwnSkills[0].Name != "lint" || p.Parent != "/srv" {
		t.Fatalf("decoded %+v", p)
	}
}

func TestEntryImageReadsTheBytes(t *testing.T) {
	c, _ := NewClient("https://example.org", "test")
	c.HTTP = &http.Client{Transport: sessionToolTransport(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path != "/api/c/7/image/11/1" {
			t.Errorf("path %s", req.URL.Path)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("\x89PNG")), Header: http.Header{"Content-Type": {"image/png"}}}, nil
	})}
	data, err := c.EntryImage(context.Background(), 7, 11, 1)
	if err != nil || string(data) != "\x89PNG" {
		t.Fatalf("%q, %v", data, err)
	}
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
