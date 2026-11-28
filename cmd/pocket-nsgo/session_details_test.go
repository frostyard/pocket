package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/frostyard/pocket/internal/pocket"
)

func detailReply(r *http.Request) *http.Response {
	if strings.Contains(r.URL.Path, "/night-shift/") {
		return reply(r, `{"goal":{"status":"running","round":2,"maxRounds":8,"objective":"Finish the build","stop":"All checks pass","deadlineLabel":"07:00 EST"}}`)
	}
	return reply(r, `{"identity":{"id":"duncan","name":"Duncan"},"implicit":true}`)
}

func TestSessionDetailsReadAndRefreshOnMatchingEvents(t *testing.T) {
	var mu sync.Mutex
	counts := map[string]int{}
	app, a := startWindow(t, testOptions(t), func(a *App) {
		teamFixture(a)
		a.link.client.HTTP = &http.Client{Transport: inspectorRoutes(func(r *http.Request) (*http.Response, error) {
			mu.Lock()
			counts[r.URL.Path]++
			mu.Unlock()
			return detailReply(r), nil
		})}
	})
	inspectorDo(app, a, func() { a.open(2) })
	inspectorWait(t, app, func() bool { return !a.details.identityLoading && !a.details.goalLoading })
	if a.details.identity.Identity.ID != "duncan" || a.details.goal.Round != 2 {
		t.Fatal("missing session details")
	}
	inspectorDo(app, a, func() {
		for _, event := range []string{
			`{"module":"team","event":"identity","data":{"conversationId":3}}`,
			`{"module":"night-shift","event":"changed","data":{"conversation":3}}`,
		} {
			a.handle(pocket.Event{Name: "ext", Data: []byte(event)})
		}
		if a.details.identityLoading || a.details.goalLoading {
			t.Error("another session caused detail reads")
		}
		for _, event := range []string{
			`{"module":"team","event":"identity","data":{"conversationId":2}}`,
			`{"module":"night-shift","event":"changed","data":{"conversation":2}}`,
		} {
			a.handle(pocket.Event{Name: "ext", Data: []byte(event)})
		}
	})
	inspectorWait(t, app, func() bool { return !a.details.identityLoading && !a.details.goalLoading })
	mu.Lock()
	defer mu.Unlock()
	if counts["/api/x/team/session/2"] != 2 || counts["/api/x/night-shift/goal/2"] != 2 {
		t.Fatalf("detail requests: %v", counts)
	}
}

func TestSessionDetailsDropLateAnswersAfterNavigation(t *testing.T) {
	release := make(chan struct{})
	applied := 0
	app, a := startWindow(t, testOptions(t), func(a *App) {
		teamFixture(a)
		a.link.client.HTTP = &http.Client{Transport: inspectorRoutes(func(r *http.Request) (*http.Response, error) {
			if strings.HasSuffix(r.URL.Path, "/1") {
				<-release
			}
			return detailReply(r), nil
		})}
	})
	var old, current *sessionDetails
	inspectorDo(app, a, func() {
		post := a.post
		a.post = func(fn func()) { post(func() { fn(); applied++ }) }
		a.open(1)
		old = a.details
		a.open(2)
	})
	inspectorWait(t, app, func() bool { return !a.details.identityLoading && !a.details.goalLoading })
	current = a.details
	close(release)
	inspectorWait(t, app, func() bool { return applied >= 4 })
	if a.details != current || current == old || current.id != 2 {
		t.Fatal("late answer replaced the current session")
	}
	if old.identity != nil || old.goal != nil {
		t.Fatal("late answer was applied to a departed session")
	}
}

func TestSessionIdentityActionsUseServerContracts(t *testing.T) {
	for _, tc := range []struct {
		name, agent, path string
		pin               bool
	}{
		{"choose", "duncan", "/identity", false}, {"clear", "", "/identity", false}, {"pin", "duncan", "/pin", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			type post struct {
				path  string
				agent any
			}
			posted := make(chan post, 1)
			app, a := startWindow(t, testOptions(t), func(a *App) {
				teamFixture(a)
				a.link.client.HTTP = &http.Client{Transport: inspectorRoutes(func(r *http.Request) (*http.Response, error) {
					if r.Method == http.MethodPost {
						var body map[string]any
						if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
							return nil, err
						}
						posted <- post{r.URL.Path, body["agent"]}
					}
					return detailReply(r), nil
				})}
			})
			inspectorDo(app, a, func() {
				a.current = 2
				a.setSessionIdentity(tc.agent, tc.pin)
			})
			inspectorWait(t, app, func() bool { return !a.details.identityBusy && !a.details.identityLoading })
			got := <-posted
			var want any
			if tc.agent != "" {
				want = tc.agent
			}
			if got.path != "/api/x/team/session/2"+tc.path || got.agent != want {
				t.Fatalf("posted %+v, want %s / %v", got, tc.path, want)
			}
		})
	}
}

// TestSessionDetailsShowInTheInspector opens a session whose folder named
// its agent and whose shift has a goal, and reads the right panel.
func TestSessionDetailsShowInTheInspector(t *testing.T) {
	app, a := startWindow(t, testOptions(t), func(a *App) {
		teamFixture(a)
		a.link.client.HTTP = &http.Client{Transport: inspectorRoutes(func(r *http.Request) (*http.Response, error) { return detailReply(r), nil })}
	})
	inspectorDo(app, a, func() { a.open(2) })
	inspectorWait(t, app, func() bool { return a.details.identity != nil && a.details.goal != nil })
	app.Settle()
	inspectorHas(t, app, "id:inspector", "Duncan", "From this session's folder", "Shift", "Finish the build", "Stop when: All checks pass", "2 of 8", "07:00 EST",
		"Use /team-shift status, stop or resume in the composer.")
	app.Find("id:inspector >> role:button Keep this identity")
	app.Find("id:inspector-persona >> role:button Open Duncan's page")
}

// TestSessionIdentityMenuChoosesAnAgent chooses Irulan from the identity
// menu, and keeps the folder's identity with Keep this identity.
func TestSessionIdentityMenuChoosesAnAgent(t *testing.T) {
	posted := make(chan string, 4)
	app, a := startWindow(t, testOptions(t), func(a *App) {
		teamFixture(a)
		a.link.client.HTTP = &http.Client{Transport: inspectorRoutes(func(r *http.Request) (*http.Response, error) {
			if r.Method == http.MethodPost {
				var body map[string]any
				_ = json.NewDecoder(r.Body).Decode(&body)
				agent, _ := body["agent"].(string)
				posted <- strings.TrimPrefix(r.URL.Path, "/api/x/team/session/2") + " " + agent
			}
			return detailReply(r), nil
		})}
	})
	inspectorDo(app, a, func() { a.open(2) })
	inspectorWait(t, app, func() bool { return a.details.identity != nil && !a.details.identityLoading })
	app.Press("id:session-identity")
	app.Press("role:menuitem Irulan")
	inspectorWait(t, app, func() bool { return len(posted) == 1 && !a.details.identityBusy && !a.details.identityLoading })
	if got := <-posted; got != "/identity irulan" {
		t.Fatalf("chose %q", got)
	}
	app.Press("role:button Keep this identity")
	inspectorWait(t, app, func() bool { return len(posted) == 1 && !a.details.identityBusy })
	if got := <-posted; got != "/pin duncan" {
		t.Fatalf("kept %q", got)
	}
}
