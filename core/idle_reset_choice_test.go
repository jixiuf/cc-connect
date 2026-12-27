package core

import (
	"strings"
	"testing"
	"time"
)

type idleChoicePlatform struct {
	stubInlineButtonPlatform
}

func (*idleChoicePlatform) SupportsIdleResetChoices() bool { return true }

func setupIdleResetChoice(t *testing.T) (*Engine, *idleChoicePlatform, *Session, *resultAgentSession, string) {
	t.Helper()
	p := &idleChoicePlatform{}
	p.n = "test"
	turn := newResultAgentSession("done")
	e := NewEngine("test", &resultAgent{session: turn}, []Platform{p}, "", LangEnglish)
	t.Cleanup(e.cancel)
	e.SetResetOnIdle(time.Minute)
	e.SetResetOnIdleAction("ask")
	key := "test:user1"
	old := e.sessions.GetOrCreateActive(key)
	old.AddHistory("user", "old context")
	old.SetAgentSessionID("saved", "stub")
	old.mu.Lock()
	old.LastUserActivity = time.Now().Add(-time.Hour)
	old.mu.Unlock()
	return e, p, old, turn, key
}

func idleChoiceMessage(key, id, content string) *Message {
	return &Message{SessionKey: key, Platform: "test", UserID: "u1", MessageID: id, Content: content, ReplyCtx: "ctx"}
}

func idleChoiceClick(p *idleChoicePlatform, col int, key string) *Message {
	return idleChoiceMessage(key, "click", strings.TrimPrefix(p.buttonRows[0][col].Data, "cmd:"))
}

func waitIdleChoiceTurn(t *testing.T, session *resultAgentSession, count int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if len(session.sentPrompts) >= count {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("sent prompts = %v, want at least %d", session.sentPrompts, count)
}

func TestCUJ_B10_IdleResetAskContinuesAndQueuesMessages(t *testing.T) {
	e, p, old, turn, key := setupIdleResetChoice(t)
	e.handleMessage(p, idleChoiceMessage(key, "m1", "first after idle"))
	if len(p.buttonRows) != 1 || len(p.buttonRows[0]) != 2 || len(turn.sentPrompts) != 0 || old.Busy() {
		t.Fatalf("choice was not held: rows=%v prompts=%v busy=%v", p.buttonRows, turn.sentPrompts, old.Busy())
	}
	e.handleMessage(p, idleChoiceMessage(key, "m2", "second while waiting"))
	e.handleMessage(p, idleChoiceClick(p, 0, key))
	waitIdleChoiceTurn(t, turn, 2)
	if active := e.sessions.GetOrCreateActive(key); active != old {
		t.Fatal("continue choice replaced the old session")
	}
	if got := turn.sentPrompts; len(got) != 2 || got[0] != "first after idle" || got[1] != "second while waiting" {
		t.Fatalf("replayed prompts = %v", got)
	}
}

func TestCUJ_B10_IdleResetAskStartsFreshAndRejectsStaleChoice(t *testing.T) {
	e, p, old, turn, key := setupIdleResetChoice(t)
	e.handleMessage(p, idleChoiceMessage(key, "m1", "first after idle"))
	stale := idleChoiceClick(p, 0, key)
	e.handleMessage(p, idleChoiceClick(p, 1, key))
	waitIdleChoiceTurn(t, turn, 1)
	active := e.sessions.GetOrCreateActive(key)
	if active == old || old.HistoryLen() != 1 || turn.sentPrompts[0] != "first after idle" {
		t.Fatalf("fresh choice failed: same=%v old_history=%d prompts=%v", active == old, old.HistoryLen(), turn.sentPrompts)
	}
	e.handleMessage(p, stale)
	if len(turn.sentPrompts) != 1 {
		t.Fatalf("stale choice replayed input: %v", turn.sentPrompts)
	}
}

func TestIdleResetAskFallsBackToAutomaticResetWithoutChoiceCallbacks(t *testing.T) {
	p := &stubPlatformEngine{n: "plain"}
	turn := newResultAgentSession("done")
	e := NewEngine("test", &resultAgent{session: turn}, []Platform{p}, "", LangEnglish)
	defer e.cancel()
	e.SetResetOnIdle(time.Minute)
	e.SetResetOnIdleAction("ask")
	key := "plain:user"
	old := e.sessions.GetOrCreateActive(key)
	old.AddHistory("user", "old")
	old.mu.Lock()
	old.LastUserActivity = time.Now().Add(-time.Hour)
	old.mu.Unlock()
	e.handleMessage(p, &Message{SessionKey: key, Platform: "plain", UserID: "u1", Content: "hello", ReplyCtx: "ctx"})
	waitIdleChoiceTurn(t, turn, 1)
	if e.sessions.GetOrCreateActive(key) == old {
		t.Fatal("plain platform did not fall back to automatic reset")
	}
}
