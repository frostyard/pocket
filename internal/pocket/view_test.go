package pocket

import (
	"encoding/json"
	"testing"
)

func update(t *testing.T, s string) *ViewUpdate {
	t.Helper()
	var u ViewUpdate
	if err := json.Unmarshal([]byte(s), &u); err != nil {
		t.Fatal(err)
	}
	return &u
}

func TestViewAppliesFullThenUpdates(t *testing.T) {
	v := NewView()
	err := v.Apply(update(t, `{"full":true,"conversation":{"id":3,"title":"T"},
		"entries":[{"id":13,"kind":"user","text":"hi"},{"id":18,"kind":"assistant","blocks":[{"type":"text","text":"echo"}]}],
		"order":[13,18],"live":{"busy":false},"approvals":[],"branch":{"branch":"main"}}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Rows()) != 2 || v.Branch == nil || v.Branch.Branch != "main" {
		t.Fatalf("rows %d branch %+v", len(v.Rows()), v.Branch)
	}
	// An update with new entries and the order's tail.
	err = v.Apply(update(t, `{"full":false,"conversation":{"id":3,"title":"T"},
		"entries":[{"id":19,"kind":"user","text":"more"},{"id":20,"kind":"toolResult","callId":"c1","text":"ok"}],
		"order":[19,20],"orderFrom":2,"live":{"busy":true},"approvals":[],"branch":null}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := len(v.Order); got != 4 {
		t.Fatalf("order = %v", v.Order)
	}
	if len(v.Rows()) != 3 || v.Results()["c1"] == nil {
		t.Fatalf("rows %d results %v", len(v.Rows()), v.Results())
	}
	if v.Branch != nil {
		t.Fatalf("branch null should clear it, got %+v", v.Branch)
	}
	// A compaction drops entries out of the order.
	err = v.Apply(update(t, `{"full":false,"conversation":{"id":3},"entries":[],"order":[19,20],"live":{"busy":false},"approvals":[]}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Entries) != 2 || v.Entries[13] != nil {
		t.Fatalf("entries after reorder: %v", v.Entries)
	}
}

func TestViewRowsIncludeTurnNote(t *testing.T) {
	v := NewView()
	err := v.Apply(update(t, `{"full":true,"conversation":{"id":1},
		"entries":[{"id":7,"kind":"turnNote","text":"Due today: 2 checks","source":"desk"}],
		"order":[7],"live":{"busy":false},"approvals":[]}`))
	if err != nil {
		t.Fatal(err)
	}
	rows := v.Rows()
	if len(rows) != 1 {
		t.Fatalf("rows = %d, want 1", len(rows))
	}
	if e := rows[0]; e.ID != 7 || e.Kind != "turnNote" || e.Text != "Due today: 2 checks" || e.Source != "desk" {
		t.Fatalf("turn note = %+v", e)
	}
}

func TestLiveDeltasGrowTheMessage(t *testing.T) {
	v := NewView()
	base := `{"full":true,"conversation":{"id":1},"entries":[],"order":[],"approvals":[],"live":{"busy":true,"generation":{"attempt":1,"message":{"blocks":[{"type":"thinking","text":"hmm"},{"type":"text","text":"Hel"}]}}}}`
	if err := v.Apply(update(t, base)); err != nil {
		t.Fatal(err)
	}
	if err := v.Apply(update(t, `{"conversation":{"id":1},"entries":[],"approvals":[],"live":{"busy":true,"generation":{"attempt":1,"message":{"keep":1,"blocks":[{"type":"text","from":3,"text":"lo"},{"type":"toolCall","id":"c","name":"bash","args":{"command":"ls"}}]}}}}`)); err != nil {
		t.Fatal(err)
	}
	b := v.Live.Generation.Message.Blocks
	if len(b) != 3 || b[1].Text != "Hello" || b[2].Name != "bash" || b[0].Text != "hmm" {
		t.Fatalf("blocks = %+v", b)
	}
	// A delta that does not fit asks for a resync and keeps the message.
	err := v.Apply(update(t, `{"conversation":{"id":1},"entries":[],"approvals":[],"live":{"busy":true,"generation":{"attempt":1,"message":{"keep":1,"blocks":[{"type":"text","from":99,"text":"x"}]}}}}`))
	if err != ErrResync {
		t.Fatalf("err = %v", err)
	}
	if v.Live.Generation.Message.Blocks[1].Text != "Hello" {
		t.Fatalf("kept = %+v", v.Live.Generation.Message.Blocks)
	}
}

// The server counts a delta's `from` in UTF-16 code units (a JavaScript
// string's length), not in UTF-8 bytes or runes.
func TestLiveDeltaOffsetsCountUTF16Units(t *testing.T) {
	cases := []struct {
		name, kind, had string
		from            int
		ok              bool
	}{
		{"ascii", "text", "Hel", 3, true},
		{"latin", "text", "café", 4, true},
		{"cjk", "text", "你好", 2, true},
		{"emoji", "text", "🙂", 2, true},
		{"mixed", "text", "ok 你好 🙂 é", 10, true},
		{"thinking cjk", "thinking", "想一想", 3, true},
		{"thinking emoji", "thinking", "a🙂b", 4, true},
		{"emoji as runes", "text", "🙂", 1, false},
		{"cjk as bytes", "text", "你好", 6, false},
		{"short", "text", "café", 3, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			had := []Block{{Type: c.kind, Text: c.had}}
			keep := 0
			from := c.from
			got, ok := applyDelta(had, &LiveMessage{Keep: &keep, Blocks: []Block{{Type: c.kind, From: &from, Text: "!"}}})
			if ok != c.ok {
				t.Fatalf("ok = %v, want %v", ok, c.ok)
			}
			if ok && (len(got) != 1 || got[0].Text != c.had+"!" || got[0].Type != c.kind) {
				t.Fatalf("blocks = %+v", got)
			}
		})
	}
}

// The same through View.Apply, as a streamed update arrives.
func TestLiveDeltaAfterNonASCIIDoesNotResync(t *testing.T) {
	v := NewView()
	if err := v.Apply(update(t, `{"full":true,"conversation":{"id":1},"entries":[],"order":[],"approvals":[],"live":{"busy":true,"generation":{"attempt":1,"message":{"blocks":[{"type":"text","text":"你好 🙂"}]}}}}`)); err != nil {
		t.Fatal(err)
	}
	if err := v.Apply(update(t, `{"conversation":{"id":1},"entries":[],"approvals":[],"live":{"busy":true,"generation":{"attempt":1,"message":{"keep":0,"blocks":[{"type":"text","from":5,"text":"!"}]}}}}`)); err != nil {
		t.Fatalf("err = %v", err)
	}
	if got := v.Live.Generation.Message.Blocks[0].Text; got != "你好 🙂!" {
		t.Fatalf("text = %q", got)
	}
}

func TestPartialEntryDoesNotReplaceWhole(t *testing.T) {
	v := NewView()
	_ = v.Apply(update(t, `{"full":true,"conversation":{"id":1},"entries":[{"id":5,"kind":"toolResult","callId":"a","text":"whole"}],"order":[5],"live":{"busy":false},"approvals":[]}`))
	_ = v.Apply(update(t, `{"conversation":{"id":1},"entries":[{"id":5,"kind":"toolResult","callId":"a","text":"","partial":true}],"live":{"busy":false},"approvals":[]}`))
	if v.Entries[5].Text != "whole" {
		t.Fatalf("entry = %+v", v.Entries[5])
	}
}

func TestDeskDecodesWatchResultsAndSurvivesDrift(t *testing.T) {
	var v DeskView
	// A watch that passed, as desk.ts sends it, and a field in a shape
	// this client does not expect (closed.at as a string).
	err := Decode([]byte(`{"threads":[
		{"id":"T1","title":"a","watch":{"checkOn":"2026-11-14","check":"c","setBy":"brian","due":true,
			"result":{"pass":true,"text":"ok","by":"brian","at":1}}},
		{"id":"T2","title":"b","closed":{"at":"yesterday","why":"done","by":"sweep"}}],
		"counts":{"open":2}}`), &v)
	if err == nil {
		t.Fatal("want the drift reported")
	}
	if len(v.Threads) != 2 || v.Threads[0].Watch.Result == nil || !v.Threads[0].Watch.Result.Pass || v.Counts.Open != 2 {
		t.Fatalf("the rest was not decoded: %+v", v)
	}
}

// TestViewMergesTheGoal checks the goal as the web app's mergeView has it:
// a missing field keeps the last goal, and null drops it.
func TestViewMergesTheGoal(t *testing.T) {
	v := NewView()
	if err := v.Apply(update(t, `{"full":true,"conversation":{"id":3},"live":{},"agent":{"cwd":"/srv/p","instructions":"Use pnpm."},
		"goal":{"command":"make test","by":"u1","status":"working","tries":2,"max":5,"last":{"passed":false,"code":1,"at":1700,"tail":"FAIL"}}}`)); err != nil {
		t.Fatal(err)
	}
	if g := v.Goal; g == nil || g.Command != "make test" || g.Tries != 2 || g.Max != 5 || g.Last == nil || g.Last.Tail != "FAIL" {
		t.Fatalf("goal %+v", v.Goal)
	}
	if v.Agent.Instructions != "Use pnpm." {
		t.Fatalf("instructions %q", v.Agent.Instructions)
	}
	if err := v.Apply(update(t, `{"conversation":{"id":3},"live":{}}`)); err != nil || v.Goal == nil {
		t.Fatalf("an update without the goal dropped it: %v", err)
	}
	if err := v.Apply(update(t, `{"conversation":{"id":3},"live":{},"goal":{"command":"make test","status":"met","tries":"3"}}`)); err != nil {
		t.Fatal(err)
	}
	if v.Goal == nil || v.Goal.Command != "make test" {
		t.Fatalf("a field of another shape dropped the goal: %+v", v.Goal)
	}
	if err := v.Apply(update(t, `{"conversation":{"id":3},"live":{},"goal":null}`)); err != nil || v.Goal != nil {
		t.Fatalf("null kept the goal %+v: %v", v.Goal, err)
	}
}

// TestReconnectKeepsLoadedHistory checks that reconnecting keeps the earlier messages already loaded.
func TestReconnectKeepsLoadedHistory(t *testing.T) {
	const count = 84
	order := make([]int, count)
	entries := make([]Entry, count)
	for i := range order {
		id := i + 1
		order[i] = id
		if i%2 == 0 {
			entries[i] = Entry{ID: id, Kind: "user", Text: "question"}
		} else {
			entries[i] = Entry{ID: id, Kind: "assistant", Blocks: []Block{{Type: "text", Text: "reply"}}}
		}
	}
	v := NewView()
	u := &ViewUpdate{Full: true, Conversation: Conversation{ID: 7}, Entries: entries[2:], Order: order}
	if err := v.Apply(u); err != nil {
		t.Fatal(err)
	}
	v.AddEarlier(entries[:2])
	if err := v.Apply(u); err != nil {
		t.Fatal(err)
	}
	if v.Entries[1] == nil || v.Entries[2] == nil {
		t.Fatal("reconnect dropped loaded entries 1 and 2")
	}
	if rows := len(v.Rows()); rows != count {
		t.Fatalf("rows = %d, want %d", rows, count)
	}
	if before, missing := v.Earliest(); missing {
		t.Fatalf("reconnect left history before entry %d missing", before)
	}
}

// TestFullViewDropsHeldPartialEntries checks that a full view does not carry old partial entries.
func TestFullViewDropsHeldPartialEntries(t *testing.T) {
	v := NewView()
	if err := v.Apply(update(t, `{"full":true,"conversation":{"id":7},"order":[1,2],"entries":[{"id":1,"kind":"user","partial":true},{"id":2,"kind":"user"}]}`)); err != nil {
		t.Fatal(err)
	}
	if err := v.Apply(update(t, `{"full":true,"conversation":{"id":7},"order":[1,2],"entries":[{"id":2,"kind":"user"}]}`)); err != nil {
		t.Fatal(err)
	}
	if v.Entries[1] != nil {
		t.Fatalf("full view kept a held partial entry: %+v", v.Entries[1])
	}
}

// TestFullViewOfOtherConversationStartsEmpty checks that a full view does not carry entries from another conversation.
func TestFullViewOfOtherConversationStartsEmpty(t *testing.T) {
	v := NewView()
	if err := v.Apply(update(t, `{"full":true,"conversation":{"id":7},"order":[1,5],"entries":[{"id":1,"kind":"user"},{"id":5,"kind":"user","text":"old session"}]}`)); err != nil {
		t.Fatal(err)
	}
	if err := v.Apply(update(t, `{"full":true,"conversation":{"id":8},"order":[5],"entries":[{"id":5,"kind":"user","text":"new session","partial":true}]}`)); err != nil {
		t.Fatal(err)
	}
	if e := v.Entries[5]; len(v.Entries) != 1 || e == nil || e.Text != "new session" {
		t.Fatalf("want only entry 5 from the new session; got %d entries, entry 5 = %+v", len(v.Entries), e)
	}
}

// TestFullViewDropsEntriesLeftOutOfOrder checks that a full view prunes entries not in its order.
func TestFullViewDropsEntriesLeftOutOfOrder(t *testing.T) {
	v := NewView()
	if err := v.Apply(update(t, `{"full":true,"conversation":{"id":7},"order":[1,2],"entries":[{"id":1,"kind":"user"},{"id":2,"kind":"user"}]}`)); err != nil {
		t.Fatal(err)
	}
	held := v.Entries
	if err := v.Apply(update(t, `{"full":true,"conversation":{"id":7},"order":[2],"entries":[{"id":2,"kind":"user"}]}`)); err != nil {
		t.Fatal(err)
	}
	if v.Entries[1] != nil {
		t.Fatalf("full view kept entry 1 outside the new order: %+v", v.Entries[1])
	}
	if held[1] == nil {
		t.Fatal("full view pruned the old entry map instead of a copy")
	}
}
