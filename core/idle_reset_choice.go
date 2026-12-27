package core

import (
	"crypto/rand"
	"strings"
	"time"
)

// IdleResetChoicePrefix identifies the private callback used by an idle-reset
// question. It is intentionally not a public slash command.
const IdleResetChoicePrefix = "/_idle_reset_choice "

type idleResetChoice struct {
	token     string
	sessionID string
	userID    string
	platform  string
	messages  []Message
}

// IdleResetChoicePlatform opts a platform into one-shot callbacks for held
// user messages. Implementations must preserve the clicker's identity and
// session key when dispatching cmd: button values.
type IdleResetChoicePlatform interface {
	SupportsIdleResetChoices() bool
}

func supportsIdleResetChoices(p Platform) bool {
	cp, ok := p.(IdleResetChoicePlatform)
	return ok && cp.SupportsIdleResetChoices()
}

func cloneIdleResetMessage(msg *Message) Message {
	copy := *msg
	copy.Images = append([]ImageAttachment(nil), msg.Images...)
	copy.Files = append([]FileAttachment(nil), msg.Files...)
	// processMessage has already merged ExtraContent into Content before the
	// idle check. Do not prepend it a second time when replaying the held input.
	copy.ExtraContent = ""
	return copy
}

func (e *Engine) offerIdleResetChoice(p Platform, msg *Message, key string, session *Session) {
	choice := &idleResetChoice{
		token: rand.Text(), sessionID: session.ID, userID: msg.UserID, platform: msg.Platform,
		messages: []Message{cloneIdleResetMessage(msg)},
	}
	e.idleResetChoiceMu.Lock()
	if e.idleResetChoices == nil {
		e.idleResetChoices = make(map[string]*idleResetChoice)
	}
	if current := e.idleResetChoices[key]; current != nil && current.sessionID == session.ID {
		current.messages = append(current.messages, cloneIdleResetMessage(msg))
		e.idleResetChoiceMu.Unlock()
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgIdleResetQueued))
		return
	}
	e.idleResetChoices[key] = choice
	e.idleResetChoiceMu.Unlock()

	// Do not retain attachments forever if the user walks away from the prompt.
	time.AfterFunc(30*time.Minute, func() {
		e.idleResetChoiceMu.Lock()
		if e.idleResetChoices[key] == choice {
			delete(e.idleResetChoices, key)
		}
		e.idleResetChoiceMu.Unlock()
	})

	command := func(action string) string {
		return "cmd:" + IdleResetChoicePrefix + action + " " + choice.token
	}
	continueBtn := ButtonOption{Text: e.i18n.T(MsgIdleResetContinue), Data: command("continue")}
	newBtn := ButtonOption{Text: e.i18n.T(MsgIdleResetNew), Data: command("new")}
	text := e.i18n.Tf(MsgIdleResetAsk, int(e.resetOnIdle/time.Minute))
	if supportsCards(p) {
		card := NewCard().Title(e.i18n.T(MsgIdleResetTitle), "blue").Markdown(text).
			ButtonsEqual(
				CardButton{Text: continueBtn.Text, Type: "default", Value: continueBtn.Data},
				CardButton{Text: newBtn.Text, Type: "primary", Value: newBtn.Data},
			).Build()
		e.replyWithCard(p, msg.ReplyCtx, card)
		return
	}
	e.replyWithButtons(p, msg.ReplyCtx, text, [][]ButtonOption{{continueBtn, newBtn}})
}

// queueIdleResetChoiceMessage keeps messages that arrive while the question is
// open. They are replayed in arrival order after the choice is made.
func (e *Engine) queueIdleResetChoiceMessage(p Platform, msg *Message, key string, sm *SessionManager) bool {
	e.idleResetChoiceMu.Lock()
	choice := e.idleResetChoices[key]
	if choice != nil && sm.ActiveSessionID(e.messageLaneKey(msg)) != choice.sessionID {
		delete(e.idleResetChoices, key)
		choice = nil
	}
	if choice == nil || choice.platform != msg.Platform {
		e.idleResetChoiceMu.Unlock()
		return false
	}
	choice.messages = append(choice.messages, cloneIdleResetMessage(msg))
	e.idleResetChoiceMu.Unlock()
	e.reply(p, msg.ReplyCtx, e.i18n.T(MsgIdleResetQueued))
	return true
}

func (e *Engine) handleIdleResetChoice(p Platform, msg *Message, content, key, _ string, sm *SessionManager, _ Agent) {
	action, token, _ := strings.Cut(strings.TrimPrefix(content, IdleResetChoicePrefix), " ")
	e.idleResetChoiceMu.Lock()
	choice := e.idleResetChoices[key]
	if choice == nil || choice.token != token || choice.userID != msg.UserID || choice.platform != msg.Platform ||
		(action != "continue" && action != "new") || sm.ActiveSessionID(e.messageLaneKey(msg)) != choice.sessionID {
		e.idleResetChoiceMu.Unlock()
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgIdleResetExpired))
		return
	}
	delete(e.idleResetChoices, key)
	messages := append([]Message(nil), choice.messages...)
	e.idleResetChoiceMu.Unlock()

	if action == "new" {
		e.cleanupInteractiveState(key)
		sm.NewSession(e.messageLaneKey(msg), "")
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgIdleResetStartedNew))
	} else {
		// Refresh the baseline before replaying, otherwise the held message would
		// immediately open the same question again.
		sm.GetOrCreateActive(e.messageLaneKey(msg)).TouchUserActivity()
		e.reply(p, msg.ReplyCtx, e.i18n.T(MsgIdleResetContinued))
	}
	for i := range messages {
		m := messages[i]
		// The original platform delivery has already passed dedup/admission. An
		// internal replay must resume after that boundary, just like voice/STT
		// continuation, or durable replay protection would discard it.
		e.processMessage(p, &m)
	}
}
