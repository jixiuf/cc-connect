package feishu

import (
	"strings"
	"testing"

	"github.com/chenhg5/cc-connect/core"
)

func TestThreadAutoFollow_WithGroupHistoryShare(t *testing.T) {
	messages := make(chan *core.Message, 3)
	p := newGroupReplyAllTestPlatform(t, "feishu", map[string]any{
		"thread_isolation": true, "thread_auto_follow": true,
		"group_chat_history_share": true,
	}, func(_ core.Platform, msg *core.Message) { messages <- msg })

	sendGroupHistoryText(t, p, "root", "ou_alice", "start", "oc_main", "", true)
	awaitGroupHistoryMessage(t, messages)
	sendGroupHistoryText(t, p, "other", "ou_other", "background", "oc_main", "root", false)
	assertNoGroupHistoryMessage(t, messages)
	sendGroupHistoryText(t, p, "reply", "ou_alice", "follow up", "oc_main", "root", false)
	got := awaitGroupHistoryMessage(t, messages)
	if got.Content != "follow up" {
		t.Fatalf("follow-up content = %q", got.Content)
	}
	if !strings.Contains(got.ExtraContent, "Other:\nbackground") {
		t.Fatalf("follow-up did not include captured group history: %q", got.ExtraContent)
	}
}

func TestThreadAutoFollow_AfterFirstMention(t *testing.T) {
	messages := make(chan *core.Message, 3)
	p := newGroupReplyAllTestPlatform(t, "feishu", map[string]any{
		"thread_isolation": true, "thread_auto_follow": true,
	}, func(_ core.Platform, msg *core.Message) { messages <- msg })

	sendGroupHistoryText(t, p, "root", "ou_alice", "start", "oc_main", "", true)
	awaitGroupHistoryMessage(t, messages)
	sendGroupHistoryText(t, p, "reply", "ou_alice", "follow up", "oc_main", "root", false)
	if got := awaitGroupHistoryMessage(t, messages).Content; got != "follow up" {
		t.Fatalf("follow-up content = %q", got)
	}
	sendGroupHistoryText(t, p, "other", "ou_alice", "other thread", "oc_main", "other-root", false)
	assertNoGroupHistoryMessage(t, messages)
}

func TestThreadAutoFollow_NonIsolatedAppliesToWholeGroup(t *testing.T) {
	messages := make(chan *core.Message, 3)
	p := newGroupReplyAllTestPlatform(t, "feishu", map[string]any{
		"thread_auto_follow_overrides": map[string]any{"oc_main": true},
	}, func(_ core.Platform, msg *core.Message) { messages <- msg })
	sendGroupHistoryText(t, p, "m1", "ou_alice", "start", "oc_main", "", true)
	awaitGroupHistoryMessage(t, messages)
	sendGroupHistoryText(t, p, "m2", "ou_alice", "no mention", "oc_main", "", false)
	awaitGroupHistoryMessage(t, messages)
	sendGroupHistoryText(t, p, "m3", "ou_other", "other user", "oc_main", "", false)
	assertNoGroupHistoryMessage(t, messages)
}

func TestThreadAutoFollow_ResetParticipants(t *testing.T) {
	messages := make(chan *core.Message, 3)
	p := newGroupReplyAllTestPlatform(t, "feishu", map[string]any{
		"thread_auto_follow": true,
	}, func(_ core.Platform, msg *core.Message) { messages <- msg })
	sendGroupHistoryText(t, p, "m1", "ou_alice", "start", "oc_main", "", true)
	awaitGroupHistoryMessage(t, messages)
	sendGroupHistoryText(t, p, "m2", "ou_alice", "follow", "oc_main", "", false)
	awaitGroupHistoryMessage(t, messages)
	p.ResetMentionParticipants("feishu:oc_main:ou_alice", "oc_main")
	sendGroupHistoryText(t, p, "m3", "ou_alice", "after reset", "oc_main", "", false)
	assertNoGroupHistoryMessage(t, messages)
}

func TestMentionRuntimeScopeHonorsIsolationOverride(t *testing.T) {
	p := newGroupReplyAllTestPlatform(t, "feishu", map[string]any{
		"thread_isolation": true, "thread_isolation_override_chats": "oc_main",
	}, nil)
	if err := p.SetMention("feishu:oc_main:ou_alice", "oc_main", true, false); err != nil {
		t.Fatal(err)
	}
	enabled, _, isolated, overridden, err := p.MentionStatus("feishu:oc_main:ou_bob", "oc_main")
	if err != nil || !enabled || isolated || !overridden {
		t.Fatalf("status = enabled:%v isolated:%v overridden:%v err:%v", enabled, isolated, overridden, err)
	}
}
