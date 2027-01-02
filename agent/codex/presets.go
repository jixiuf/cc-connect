package codex

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/chenhg5/cc-connect/core"
)

var _ core.PresetProvider = (*Agent)(nil)

type codexPreset struct {
	Input string  `json:"input"`
	Label *string `json:"label"`
}

// ListPresets reads the effective Codex configuration for this workspace. It
// deliberately uses config/read instead of parsing config.toml so profiles,
// project layers, and managed configuration are applied by Codex itself.
func (a *Agent) ListPresets(ctx context.Context) ([]core.Preset, error) {
	a.mu.RLock()
	command, workDir, codexHome := a.cmd, a.workDir, a.codexHome
	args := append([]string(nil), a.cliExtraArgs...)
	env := append([]string(nil), a.configEnv...)
	env = append(env, a.providerEnvLocked()...)
	env = append(env, a.sessionEnv...)
	a.mu.RUnlock()

	bin, err := resolveCodexExecutable(command)
	if err != nil {
		return nil, fmt.Errorf("codex: presets resolve CLI: %w", err)
	}
	absDir, err := filepath.Abs(workDir)
	if err != nil {
		return nil, fmt.Errorf("codex: presets work directory: %w", err)
	}
	if codexHome != "" {
		env = append(env, "CODEX_HOME="+codexHome)
	}

	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, append(args, "app-server")...)
	cmd.Dir = absDir
	cmd.Env = core.MergeEnv(os.Environ(), env)
	prepareCmdForKill(cmd)
	cmd.Cancel = func() error { return forceKillCmd(cmd) }
	cmd.WaitDelay = time.Second
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("codex: presets stdin: %w", err)
	}
	defer func() { _ = stdin.Close() }()
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("codex: presets stdout: %w", err)
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("codex: presets app-server: %w", err)
	}
	defer func() {
		_ = forceKillCmd(cmd)
		_ = cmd.Wait()
	}()
	reader := bufio.NewReader(stdout)
	if err := rpcRequestOverIO(stdin, reader, 1, "initialize", map[string]any{
		"clientInfo": map[string]any{"name": "cc-connect-presets", "version": "1"},
	}, nil); err != nil {
		return nil, fmt.Errorf("codex: presets initialize: %w", err)
	}
	if err := rpcNotifyOverIO(stdin, "initialized", map[string]any{}); err != nil {
		return nil, fmt.Errorf("codex: presets initialized: %w", err)
	}
	var response struct {
		Config struct {
			TUI struct {
				Presets map[string]codexPreset `json:"presets"`
			} `json:"tui"`
		} `json:"config"`
	}
	if err := rpcRequestOverIO(stdin, reader, 2, "config/read", map[string]any{
		"includeLayers": false, "excludeOrigins": true, "cwd": absDir,
	}, &response); err != nil {
		return nil, fmt.Errorf("codex: list presets: %w", err)
	}
	return loadCodexPresets(response.Config.TUI.Presets)
}

func loadCodexPresets(raw map[string]codexPreset) ([]core.Preset, error) {
	presets := make([]core.Preset, 0, len(raw))
	for slot, preset := range raw {
		if len(slot) != 1 || slot[0] < '0' || slot[0] > '9' {
			continue
		}
		input := strings.TrimSpace(preset.Input)
		if input == "" || strings.HasPrefix(input, "!") || len(preset.Input) > 8000 {
			continue
		}
		label := ""
		if preset.Label != nil {
			label = strings.TrimSpace(*preset.Label)
		}
		presets = append(presets, core.Preset{Slot: slot, Label: label, Input: preset.Input})
	}
	sort.Slice(presets, func(i, j int) bool {
		order := func(slot string) int {
			if slot == "0" {
				return 10
			}
			return int(slot[0] - '0')
		}
		return order(presets[i].Slot) < order(presets[j].Slot)
	})
	return presets, nil
}
