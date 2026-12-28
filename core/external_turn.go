package core

import (
	"context"
	"crypto/rand"
	"log/slog"
	"time"
)

// waitForExternalPermission exposes an externally initiated interactive turn
// through the same pending-permission state used by foreground turns. It is
// called by the unsolicited reader, which remains the sole Events consumer
// while the agent waits for the decision.
func (e *Engine) waitForExternalPermission(
	ctx context.Context, state *interactiveState, session AgentSession, p Platform, replyCtx any, event Event,
) {
	policy := e.permissionReview.Load()
	pending := &pendingPermission{
		RequestID:    event.RequestID,
		CallbackID:   rand.Text(),
		ToolName:     event.ToolName,
		ToolInput:    event.ToolInputRaw,
		InputPreview: event.ToolInput,
		Resolved:     make(chan struct{}),
	}
	if policy != nil {
		pending.review = &permissionReview{
			policy: policy, platform: p, deadline: time.Now().Add(policy.timeout),
			decision: make(chan string, 1),
		}
	}

	state.mu.Lock()
	pending.ActorID = state.currentActorID
	state.pending = pending
	state.mu.Unlock()
	if event.RequestResolved != nil {
		go func() {
			select {
			case <-event.RequestResolved:
				pending.resolve()
			case <-ctx.Done():
			case <-e.ctx.Done():
			}
		}()
	}

	toolInput := truncateIf(event.ToolInput, e.display.ToolMaxLen)
	if pending.review != nil {
		neverExpiresWithForegroundTurn := make(chan time.Time)
		_, _ = e.waitForPermissionReview(
			state, session, p, replyCtx, pending, toolInput,
			neverExpiresWithForegroundTurn, ctx.Done(),
		)
		return
	}

	prefix := e.i18n.T(MsgExternalPermissionPrefix)
	prompt := prefix + "\n\n" + e.i18n.Tf(MsgPermCardBody, event.ToolName, toolInput)
	e.sendPermissionPrompt(p, replyCtx, prompt, event.ToolName, toolInput, pending.CallbackID, prefix)

	select {
	case <-pending.Resolved:
	case <-event.RequestResolved:
	case <-ctx.Done():
	case <-e.ctx.Done():
	}

	state.mu.Lock()
	if state.pending == pending {
		state.pending = nil
	}
	state.mu.Unlock()
	pending.resolve()
	slog.Debug("external interactive permission wait ended", "request_id", event.RequestID)
}
