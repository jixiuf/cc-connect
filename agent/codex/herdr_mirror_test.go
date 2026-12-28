package codex

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

func TestHerdrMirrorNameIsValidAndUnique(t *testing.T) {
	const threadID = "01a2bc9f-933b-73e1-a6ff-9681d16712dc"
	first := herdrMirrorName(threadID)
	second := herdrMirrorName(threadID)

	if len(first) > 32 {
		t.Fatalf("mirror name length = %d, want <= 32: %q", len(first), first)
	}
	if !regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,31}$`).MatchString(first) {
		t.Fatalf("mirror name contains invalid characters: %q", first)
	}
	if first == second {
		t.Fatalf("mirror names must be unique, both were %q", first)
	}
}

func TestNewHerdrMirrorConfigPlacementLabels(t *testing.T) {
	dataDir := t.TempDir()
	cfg, err := newHerdrMirrorConfig(true, dataDir, "code", "", " workspace ", " codex ")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Space != "workspace" || cfg.Tab != "codex" {
		t.Fatalf("placement = (%q, %q), want (%q, %q)", cfg.Space, cfg.Tab, "workspace", "codex")
	}
	if _, err := os.Stat(filepath.Join(dataDir, "herdr", "owner")); err != nil {
		t.Fatalf("owner was not created: %v", err)
	}
}

func TestNewHerdrMirrorConfigTabRequiresSpace(t *testing.T) {
	_, err := newHerdrMirrorConfig(true, t.TempDir(), "code", "", "", "codex")
	if err == nil {
		t.Fatal("expected herdr_mirror_tab without space to fail")
	}
}

func TestStartHerdrMirrorWritesHerdrAndHerdrelPlacementLabels(t *testing.T) {
	labels := mirrorLabels(herdrMirrorConfig{Project: "code", Space: "feishu", Tab: "chat-1"}, "thread-1")
	want := map[string]string{
		"herdr.space":   "feishu",
		"herdrel.group": "feishu",
		"herdr.tab":     "chat-1",
		"herdrel.name":  "chat-1",
	}
	for key, value := range want {
		if labels[key] != value {
			t.Errorf("label %s = %q, want %q", key, labels[key], value)
		}
	}
}

func TestMirrorLabelsUseNonEmptyThreadFallback(t *testing.T) {
	labels := mirrorLabels(herdrMirrorConfig{Project: "code", Space: "feishu"}, "thread-1")
	if labels["herdr.tab"] == "" || labels["herdrel.name"] == "" {
		t.Fatalf("fallback labels must be nonempty: %#v", labels)
	}
	if labels["herdr.tab"] != labels["herdrel.name"] {
		t.Fatalf("fallback labels differ: %#v", labels)
	}
}

func TestHerdrMirrorTitleUsesFirstSentenceAndUnicodeRunes(t *testing.T) {
	tests := []struct {
		in, want string
	}{
		{"  修复登录问题。然后补测试", "修复登录问题"},
		{"first line\nsecond line", "first line"},
		{"First sentence. Second sentence.", "First sentence"},
		{"12345678901234567890", "123456789012345"},
		{"这是一个超过十五个汉字的标题用于测试截断", "这是一个超过十五个汉字的标题用"},
		{"   ", ""},
	}
	for _, tt := range tests {
		if got := herdrMirrorTitle(tt.in); got != tt.want {
			t.Errorf("herdrMirrorTitle(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}
