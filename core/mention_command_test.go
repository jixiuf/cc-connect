package core

import (
	"strings"
	"testing"
)

type mentionCommandPlatform struct {
	stubPlatformEngine
	resets         int
	setEnabled     bool
	setPersist     bool
	setCalledCount int
}

func (p *mentionCommandPlatform) MentionStatus(string, string) (bool, bool, bool, bool, error) {
	return true, true, true, false, nil
}
func (p *mentionCommandPlatform) SetMention(_ string, _ string, enabled, persist bool) error {
	p.setEnabled = enabled
	p.setPersist = persist
	p.setCalledCount++
	return nil
}
func (p *mentionCommandPlatform) ResetMentionParticipants(string, string) { p.resets++ }

func TestCmdAtWithoutArgsIncludesStatusAndUsage(t *testing.T) {
	p := &mentionCommandPlatform{stubPlatformEngine: stubPlatformEngine{n: "feishu"}}
	e := NewEngine("test", &stubAgent{}, []Platform{p}, "", LangEnglish)
	e.cmdAt(p, &Message{SessionKey: "feishu:oc:root:m", ChatID: "oc", ChatType: "group", ReplyCtx: "ctx"}, nil)
	got := strings.Join(p.getSent(), "\n")
	for _, want := range []string{"需要每条消息都 @：关闭", "首次 @ 后自动跟随：开启", "作用域：当前话题", "来源：配置默认值", "用法：", "要求后续每条消息都 @ 机器人", "首次 @ 后自动跟随，并保存为当前群默认值"} {
		if !strings.Contains(got, want) {
			t.Fatalf("reply %q missing %q", got, want)
		}
	}
}

func TestCmdAtMapsMentionRequirementToAutoFollow(t *testing.T) {
	for _, tc := range []struct {
		name           string
		args           []string
		wantAutoFollow bool
		wantPersist    bool
		wantReply      string
	}{
		{name: "on", args: []string{"on"}, wantAutoFollow: false, wantReply: "“每条消息都需要 @”设为开启"},
		{name: "off", args: []string{"off"}, wantAutoFollow: true, wantReply: "“每条消息都需要 @”设为关闭"},
		{name: "on default", args: []string{"on", "default"}, wantAutoFollow: false, wantPersist: true, wantReply: "已保存为当前群默认值"},
		{name: "off default", args: []string{"off", "default"}, wantAutoFollow: true, wantPersist: true, wantReply: "已保存为当前群默认值"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &mentionCommandPlatform{stubPlatformEngine: stubPlatformEngine{n: "feishu"}}
			e := NewEngine("test", &stubAgent{}, []Platform{p}, "", LangEnglish)
			e.cmdAt(p, &Message{SessionKey: "feishu:oc:root:m", ChatID: "oc", ChatType: "group", ReplyCtx: "ctx"}, tc.args)
			if p.setCalledCount != 1 || p.setEnabled != tc.wantAutoFollow || p.setPersist != tc.wantPersist {
				t.Fatalf("SetMention calls=%d enabled=%v persist=%v", p.setCalledCount, p.setEnabled, p.setPersist)
			}
			if got := strings.Join(p.getSent(), "\n"); !strings.Contains(got, tc.wantReply) {
				t.Fatalf("reply %q missing %q", got, tc.wantReply)
			}
		})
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
