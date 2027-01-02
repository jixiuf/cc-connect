package codex

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	internalherdr "github.com/chenhg5/cc-connect/agent/internal/herdr"
	"github.com/google/uuid"
)

type herdrMirrorConfig struct {
	Enabled bool
	Owner   string
	Project string
	Space   string
	Tab     string
}

type herdrMirrorLease interface {
	Close(context.Context) error
	SetLabels(context.Context, map[string]string) error
}

func newHerdrMirrorConfig(enabled bool, dataDir, project, inheritedOwner, space, tab string) (herdrMirrorConfig, error) {
	if !enabled {
		return herdrMirrorConfig{}, nil
	}
	space = strings.TrimSpace(space)
	tab = strings.TrimSpace(tab)
	if tab != "" && space == "" {
		return herdrMirrorConfig{}, fmt.Errorf("codex: herdr_mirror_tab requires herdr_mirror_space")
	}
	if owner := strings.TrimSpace(inheritedOwner); owner != "" {
		return herdrMirrorConfig{Enabled: true, Owner: owner, Project: strings.TrimSpace(project), Space: space, Tab: tab}, nil
	}
	if strings.TrimSpace(dataDir) == "" {
		return herdrMirrorConfig{}, fmt.Errorf("codex: herdr_mirror requires cc_data_dir")
	}
	owner, err := loadOrCreateMirrorOwner(dataDir)
	if err != nil {
		return herdrMirrorConfig{}, err
	}
	return herdrMirrorConfig{Enabled: true, Owner: owner, Project: strings.TrimSpace(project), Space: space, Tab: tab}, nil
}

func loadOrCreateMirrorOwner(dataDir string) (string, error) {
	dir := filepath.Join(dataDir, "herdr")
	path := filepath.Join(dir, "owner")
	if data, err := os.ReadFile(path); err == nil {
		if owner := strings.TrimSpace(string(data)); owner != "" {
			return owner, nil
		}
	} else if !os.IsNotExist(err) {
		return "", fmt.Errorf("codex: read herdr mirror owner: %w", err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("codex: create herdr mirror state: %w", err)
	}
	owner := uuid.NewString()
	if err := os.WriteFile(path, []byte(owner), 0o600); err != nil {
		return "", fmt.Errorf("codex: write herdr mirror owner: %w", err)
	}
	return owner, nil
}

func (s *appServerSession) startHerdrMirror(cfg herdrMirrorConfig, remoteURL string) {
	if !cfg.Enabled {
		return
	}
	threadID := strings.TrimSpace(s.CurrentSessionID())
	if threadID == "" {
		return
	}
	bin, err := resolveCodexExecutable(s.cliBin)
	if err != nil {
		slog.Warn("codex herdr mirror: resolve CLI failed", "error", err)
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.mirrorMu.Lock()
	s.mirrorStop = cancel
	s.mirrorMu.Unlock()

	argv := append([]string{bin}, s.cliExtraArgs...)
	argv = append(argv, "resume", threadID, "--remote", remoteURL)
	labels := mirrorLabels(cfg, threadID)
	spec := internalherdr.Spec{
		Name:   herdrMirrorName(threadID),
		Cwd:    s.workDir,
		Argv:   argv,
		Labels: labels,
	}
	go s.ensureHerdrMirror(ctx, cfg.Owner, threadID, spec)
}

func mirrorLabels(cfg herdrMirrorConfig, threadID string) map[string]string {
	labels := map[string]string{
		"cc-connect.agent":        "codex",
		"cc-connect.codex-thread": threadID,
		"cc-connect.project":      mirrorKey(cfg.Project),
		"cc-connect.session":      mirrorKey(threadID),
	}
	if cfg.Space != "" {
		labels["herdr.space"] = cfg.Space
		labels["herdrel.group"] = cfg.Space
	}
	tab := cfg.Tab
	if tab == "" {
		tab = "codex-" + mirrorKey(threadID)[:12]
	}
	if cfg.Space != "" {
		labels["herdr.tab"] = tab
		labels["herdrel.name"] = tab
	}
	return labels
}

func (s *appServerSession) ensureHerdrMirror(ctx context.Context, owner, threadID string, spec internalherdr.Spec) {
	lease, err := internalherdr.NewClient(owner).Ensure(ctx, spec)
	if err != nil {
		if ctx.Err() == nil {
			slog.Warn("codex herdr mirror: ensure failed", "thread_id", threadID, "error", err)
		}
		return
	}
	s.mirrorMu.Lock()
	if ctx.Err() != nil {
		s.mirrorMu.Unlock()
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cleanupCancel()
		_ = lease.Close(cleanupCtx)
		return
	}
	s.mirror = lease
	title := s.mirrorTitle
	s.mirrorMu.Unlock()
	if title != "" {
		s.setHerdrMirrorTitle(lease, title)
	}
	slog.Info("codex herdr mirror ready", "thread_id", threadID, "terminal", lease.Address)
}

func (s *appServerSession) SetSessionDisplayName(name string) {
	title := herdrMirrorTitle(name)
	if title != "" {
		s.mirrorMu.Lock()
		if s.mirrorTitle == "" {
			s.mirrorTitle = title
			lease := s.mirror
			s.mirrorMu.Unlock()
			if lease != nil {
				go s.setHerdrMirrorTitle(lease, title)
			}
		} else {
			s.mirrorMu.Unlock()
		}
	}

	threadTitle := codexThreadTitle(name)
	if threadTitle == "" || !s.claimFreshThreadName() {
		return
	}
	go s.setCodexThreadName(threadTitle)
}

func (s *appServerSession) claimFreshThreadName() bool {
	s.threadNameMu.Lock()
	defer s.threadNameMu.Unlock()
	if !s.freshThread || s.threadNameSet {
		return false
	}
	s.threadNameSet = true
	return true
}

func (s *appServerSession) setCodexThreadName(name string) {
	threadID := s.CurrentSessionID()
	if threadID == "" {
		slog.Warn("codex thread name: thread id is empty")
		return
	}
	if err := s.requestWithTimeout("thread/name/set", map[string]any{
		"threadId": threadID,
		"name":     name,
	}, &struct{}{}, 5*time.Second); err != nil {
		slog.Warn("codex thread name: set failed", "thread_id", threadID, "error", err)
	}
}

func (s *appServerSession) setHerdrMirrorTitle(lease herdrMirrorLease, title string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := lease.SetLabels(ctx, map[string]string{
		"herdr.tab": title, "herdrel.name": title,
	}); err != nil {
		slog.Warn("codex herdr mirror: set title failed", "error", err)
	}
}

func herdrMirrorTitle(prompt string) string {
	text := strings.TrimSpace(prompt)
	if text == "" {
		return ""
	}
	if index := strings.IndexAny(text, "\r\n。！？!?."); index >= 0 {
		text = strings.TrimSpace(text[:index])
	}
	runes := []rune(text)
	if len(runes) > 15 {
		text = string(runes[:15])
	}
	return strings.TrimSpace(text)
}

func codexThreadTitle(prompt string) string {
	text := strings.Join(strings.Fields(prompt), " ")
	runes := []rune(text)
	if len(runes) > 64 {
		text = string(runes[:64])
	}
	return strings.TrimSpace(text)
}

func (s *appServerSession) closeHerdrMirror() {
	s.mirrorMu.Lock()
	cancel := s.mirrorStop
	lease := s.mirror
	s.mirrorStop = nil
	s.mirror = nil
	s.mirrorMu.Unlock()
	if cancel != nil {
		cancel()
	}
	if lease != nil {
		ctx, done := context.WithTimeout(context.Background(), 10*time.Second)
		defer done()
		if err := lease.Close(ctx); err != nil {
			slog.Warn("codex herdr mirror: close failed", "error", err)
		}
	}
}

func mirrorKey(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:8])
}

func herdrMirrorName(threadID string) string {
	const keyLength = 12
	return "ccx-" + mirrorKey(threadID)[:keyLength] + "-" + mirrorKey(uuid.NewString())[:keyLength]
}
