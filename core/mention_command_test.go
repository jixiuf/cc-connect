package core

import (
	"strings"
	"testing"
)

type mentionCommandPlatform struct {
	stubPlatformEngine
	resets int
}

func (p *mentionCommandPlatform) MentionStatus(string, string) (bool, bool, bool, bool, error) {
	return true, true, true, false, nil
}
func (p *mentionCommandPlatform) SetMention(string, string, bool, bool) error { return nil }
func (p *mentionCommandPlatform) ResetMentionParticipants(string, string)     { p.resets++ }

func TestCmdMentionWithoutArgsIncludesStatusAndUsage(t *testing.T) {
	p := &mentionCommandPlatform{stubPlatformEngine: stubPlatformEngine{n: "feishu"}}
	e := NewEngine("test", &stubAgent{}, []Platform{p}, "", LangEnglish)
	e.cmdMention(p, &Message{SessionKey: "feishu:oc:root:m", ChatID: "oc", ChatType: "group", ReplyCtx: "ctx"}, nil)
	got := strings.Join(p.getSent(), "\n")
	for _, want := range []string{"Mention auto-follow: on", "Usage:", "/mention on default", "/mention off default"} {
		if !strings.Contains(got, want) {
			t.Fatalf("reply %q missing %q", got, want)
		}
	}
}

func TestSessionCommandsResetMentionParticipants(t *testing.T) {
	p := &mentionCommandPlatform{stubPlatformEngine: stubPlatformEngine{n: "feishu"}}
	e := NewEngine("test", &stubListAgent{}, []Platform{p}, "", LangEnglish)
	msg := &Message{SessionKey: "feishu:oc:user", ChatID: "oc", ChatType: "group", ReplyCtx: "ctx"}

	e.cmdNew(p, msg, nil)
	if p.resets != 1 {
		t.Fatalf("resets after /new = %d, want 1", p.resets)
	}
	e.cmdCancel(p, msg)
	if p.resets != 2 {
		t.Fatalf("resets after /cancel = %d, want 2", p.resets)
	}

	e.sessions.NewSession(msg.SessionKey, "target")
	e.sessions.NewSession(msg.SessionKey, "current")
	e.cmdSwitch(p, msg, []string{"target"})
	if p.resets != 3 {
		t.Fatalf("resets after successful /switch = %d, want 3", p.resets)
	}
	e.cmdSwitch(p, msg, []string{"missing"})
	if p.resets != 3 {
		t.Fatalf("failed /switch changed resets to %d", p.resets)
	}
}
