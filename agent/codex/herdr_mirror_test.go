package codex

import (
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
