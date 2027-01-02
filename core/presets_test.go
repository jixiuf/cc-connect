package core

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"
)

type presetTestAgent struct {
	stubAgent
	presets []Preset
	session *presetTestSession
}

func (a *presetTestAgent) ListPresets(context.Context) ([]Preset, error) { return a.presets, nil }
func (a *presetTestAgent) StartSession(context.Context, string) (AgentSession, error) {
	return a.session, nil
}

type presetTestSession struct {
	stubAgentSession
	events  chan Event
	mu      sync.Mutex
	prompts []string
}

func (s *presetTestSession) Send(prompt, _ string, _ []ImageAttachment, _ []FileAttachment) error {
	s.mu.Lock()
	s.prompts = append(s.prompts, prompt)
	s.mu.Unlock()
	s.events <- Event{Type: EventResult, Content: "done"}
	return nil
}
func (s *presetTestSession) Events() <-chan Event { return s.events }

func TestPresetListAndRunPrompt(t *testing.T) {
	s := &presetTestSession{events: make(chan Event, 4)}
	a := &presetTestAgent{presets: []Preset{{Slot: "1", Label: "Review", Input: "Review the changes"}}, session: s}
	p := &stubPlatformEngine{n: "test"}
	e := NewEngine("test", a, []Platform{p}, "", LangEnglish)
	t.Cleanup(func() { _ = e.Stop() })
	msg := &Message{SessionKey: "test:chat:user", Platform: "test", UserID: "user", ReplyCtx: "ctx"}

	e.handleCommand(p, msg, "/preset")
	if got := strings.Join(p.getSent(), "\n"); !strings.Contains(got, "Review") || !strings.Contains(got, "Review the changes") {
		t.Fatalf("preset list = %q", got)
	}
	p.clearSent()
	e.handleCommand(p, msg, "/preset 1")
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		s.mu.Lock()
		got := append([]string(nil), s.prompts...)
		s.mu.Unlock()
		if len(got) > 0 {
			if got[0] != "Review the changes" {
				t.Fatalf("prompt = %q", got[0])
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("preset prompt was not sent")
}

func TestPresetRejectsTUIOnlyCommand(t *testing.T) {
	a := &presetTestAgent{presets: []Preset{{Slot: "2", Input: "/model gpt-test"}}, session: &presetTestSession{events: make(chan Event, 1)}}
	p := &stubPlatformEngine{n: "test"}
	e := NewEngine("test", a, []Platform{p}, "", LangEnglish)
	t.Cleanup(func() { _ = e.Stop() })
	e.handleCommand(p, &Message{SessionKey: "test:chat:user", Platform: "test", UserID: "user", ReplyCtx: "ctx"}, "/preset 2")
	if got := strings.Join(p.getSent(), "\n"); !strings.Contains(got, "only supported by the Codex TUI") {
		t.Fatalf("reply = %q", got)
	}
}
