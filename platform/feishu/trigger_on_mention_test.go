package feishu

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/chenhg5/cc-connect/core"
	lark "github.com/larksuite/oapi-sdk-go/v3"
	larkim "github.com/larksuite/oapi-sdk-go/v3/service/im/v1"
)

func TestFeishuTriggerOnMention_RoutesConfiguredUserOnly(t *testing.T) {
	messages := make(chan *core.Message, 3)
	p := newGroupReplyAllTestPlatform(t, "feishu", map[string]any{
		"trigger_on_mention": []string{"ou_target"},
	}, func(_ core.Platform, msg *core.Message) { messages <- msg })

	sendMentionedUserText(t, p, "m-target", "ou_target", "Target", "please handle this")
	if msg := awaitGroupHistoryMessage(t, messages); msg.Content != "@Target please handle this" {
		t.Fatalf("configured mention content = %q, want preserved target mention", msg.Content)
	}

	sendMentionedUserText(t, p, "m-other", "ou_other_target", "Other", "ignore this")
	assertNoGroupHistoryMessage(t, messages)

	sendGroupHistoryText(t, p, "m-bot", "ou_alice", "bot still works", "oc_main", "", true)
	if msg := awaitGroupHistoryMessage(t, messages); msg.Content != "bot still works" {
		t.Fatalf("bot mention content = %q", msg.Content)
	}
}

func TestFeishuTriggerOnMention_AcceptsSupportedConfigForms(t *testing.T) {
	tests := []struct {
		name string
		raw  any
	}{
		{name: "csv", raw: "ou_a, ou_b"},
		{name: "string array", raw: []string{"ou_a", "ou_b"}},
		{name: "toml array", raw: []any{"ou_a", "ou_b"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			platform, err := newPlatform("feishu", lark.FeishuBaseUrl, map[string]any{
				"app_id": "cli_test", "app_secret": "secret_test", "trigger_on_mention": tc.raw,
			})
			if err != nil {
				t.Fatalf("newPlatform: %v", err)
			}
			p := extractBasePlatform(platform)
			for _, id := range []string{"ou_a", "ou_b"} {
				if _, ok := p.triggerOnMention[id]; !ok {
					t.Errorf("trigger_on_mention missing %q: %#v", id, p.triggerOnMention)
				}
			}
		})
	}
}

func TestFeishuTriggerOnMention_RejectsInvalidConfig(t *testing.T) {
	for _, raw := range []any{true, 123, []any{"ou_target", 123}} {
		_, err := newPlatform("feishu", lark.FeishuBaseUrl, map[string]any{
			"app_id": "cli_test", "app_secret": "secret_test", "trigger_on_mention": raw,
		})
		if err == nil || !strings.Contains(err.Error(), "trigger_on_mention") {
			t.Errorf("raw %T: error = %v, want trigger_on_mention configuration error", raw, err)
		}
	}
}

func sendMentionedUserText(t *testing.T, p *Platform, messageID, mentionedOpenID, mentionedName, text string) {
	t.Helper()
	event := makeGroupHistoryEvent(t, messageID, "ou_alice", "text", mustTextContent(t, "@_target "+text), "oc_main", "", false)
	event.Event.Message.Mentions = []*larkim.MentionEvent{{
		Key: stringPtr("@_target"), Id: &larkim.UserId{OpenId: stringPtr(mentionedOpenID)}, Name: stringPtr(mentionedName),
	}}
	if err := p.onMessage(context.Background(), event); err != nil {
		t.Fatalf("onMessage(%s): %v", messageID, err)
	}
}

func mustTextContent(t *testing.T, text string) string {
	t.Helper()
	content, err := json.Marshal(map[string]string{"text": text})
	if err != nil {
		t.Fatalf("marshal text: %v", err)
	}
	return string(content)
}
