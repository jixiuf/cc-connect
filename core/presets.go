package core

import (
	"context"
	"fmt"
	"strings"
	"time"
)

const presetListTimeout = 7 * time.Second

func (e *Engine) cmdPreset(p Platform, msg *Message, args []string) {
	agent, _, _, err := e.commandContext(p, msg)
	if err != nil {
		e.reply(p, msg.ReplyCtx, e.i18n.Tf(MsgWsResolutionError, err))
		return
	}
	provider, ok := agent.(PresetProvider)
	if !ok {
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgPresetNotSupported))
		return
	}

	ctx, cancel := context.WithTimeout(e.ctx, presetListTimeout)
	defer cancel()
	presets, err := provider.ListPresets(ctx)
	if err != nil {
		e.reply(p, msg.ReplyCtx, e.i18n.Tf(MsgPresetListFailed, err))
		return
	}

	if len(args) == 0 || (len(args) == 1 && strings.EqualFold(args[0], "list")) {
		e.replyWithCard(p, msg.ReplyCtx, e.renderPresetCard(presets))
		return
	}
	slot := args[0]
	if strings.EqualFold(slot, "run") {
		if len(args) != 2 {
			e.reply(p, msg.ReplyCtx, e.i18n.T(MsgPresetUsage))
			return
		}
		slot = args[1]
	} else if len(args) != 1 {
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgPresetUsage))
		return
	}

	var selected *Preset
	for i := range presets {
		if presets[i].Slot == slot {
			selected = &presets[i]
			break
		}
	}
	if selected == nil {
		e.reply(p, msg.ReplyCtx, e.i18n.Tf(MsgPresetNotFound, slot))
		return
	}
	e.executePreset(p, msg, *selected)
}

func (e *Engine) renderPresetCard(presets []Preset) *Card {
	cb := NewCard().Title(e.i18n.T(MsgPresetTitle), "indigo")
	if len(presets) == 0 {
		return cb.Markdown(e.i18n.T(MsgPresetEmpty)).Build()
	}
	for _, preset := range presets {
		label := strings.TrimSpace(preset.Label)
		if label == "" {
			label = presetFirstLine(preset.Input)
		}
		preview := truncateRunes(strings.TrimSpace(preset.Input), 180)
		desc := fmt.Sprintf("**%s · %s**\n%s", preset.Slot, label, preview)
		cb.ListItem(desc, e.i18n.T(MsgPresetRun), "cmd:/preset "+preset.Slot)
	}
	return cb.Note(e.i18n.T(MsgPresetUsage)).Build()
}

func presetFirstLine(input string) string {
	line := strings.TrimSpace(input)
	if i := strings.IndexByte(line, '\n'); i >= 0 {
		line = line[:i]
	}
	return truncateRunes(line, 60)
}

func (e *Engine) executePreset(p Platform, msg *Message, preset Preset) {
	input := strings.TrimSpace(preset.Input)
	if input == "" || strings.HasPrefix(input, "!") {
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgPresetUnsafe))
		return
	}
	label := strings.TrimSpace(preset.Label)
	if label == "" {
		label = presetFirstLine(input)
	}

	if strings.HasPrefix(input, "/") {
		mapped, ok := supportedPresetCommand(input)
		if !ok {
			e.reply(p, msg.ReplyCtx, e.i18n.Tf(MsgPresetCommandUnsupported, strings.Fields(input)[0]))
			return
		}
		e.reply(p, msg.ReplyCtx, e.i18n.Tf(MsgPresetRunning, preset.Slot, label))
		copyMsg := *msg
		copyMsg.Content = mapped
		copyMsg.DisplayContent = mapped
		copyMsg.MessageID = ""
		copyMsg.ReplayIDs = nil
		e.handleCommand(p, &copyMsg, mapped)
		return
	}

	e.reply(p, msg.ReplyCtx, e.i18n.Tf(MsgPresetRunning, preset.Slot, label))
	copyMsg := *msg
	copyMsg.Content = preset.Input
	copyMsg.DisplayContent = preset.Input
	copyMsg.MessageID = ""
	copyMsg.ReplayIDs = nil
	copyMsg.UserMessageTimeMs = 0
	copyMsg.SentAtMs = 0
	copyMsg.ProviderTimestampAbsent = false
	copyMsg.OnAccepted = nil
	copyMsg.presetExpanded = true
	e.handleMessage(p, &copyMsg)
}

// supportedPresetCommand maps only Codex commands whose cc-connect behavior is
// equivalent. TUI-only settings commands are rejected instead of being sent
// to the model as misleading plain text.
func supportedPresetCommand(input string) (string, bool) {
	parts := splitCommandArgs(input)
	if len(parts) == 0 {
		return "", false
	}
	name := strings.ToLower(strings.TrimPrefix(parts[0], "/"))
	switch name {
	case "new", "goal", "status", "usage", "diff":
		return input, true
	case "compact":
		if len(parts) == 1 {
			return "/compress", true
		}
	}
	return "", false
}
