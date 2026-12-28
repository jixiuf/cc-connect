//go:build !windows

package codex

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/chenhg5/cc-connect/core"
	"github.com/gorilla/websocket"
)

func TestAppServerUnixSocketPath(t *testing.T) {
	codexHome := t.TempDir()
	tests := []struct {
		name string
		url  string
		want string
	}{
		{name: "managed default", url: "unix://", want: filepath.Join(codexHome, "app-server-control", "app-server-control.sock")},
		{name: "absolute", url: "unix:///tmp/codex.sock", want: "/tmp/codex.sock"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := appServerUnixSocketPath(tt.url, codexHome)
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Fatalf("socket path = %q, want %q", got, tt.want)
			}
		})
	}
	if _, err := appServerUnixSocketPath("unix://relative.sock", codexHome); err == nil {
		t.Fatal("relative unix socket path should fail")
	}
}

func TestAppServerUnixWebSocketInitialize(t *testing.T) {
	socketPath := filepath.Join(os.TempDir(), fmt.Sprintf("cc-codex-%d.sock", time.Now().UnixNano()))
	t.Cleanup(func() { _ = os.Remove(socketPath) })
	listener, err := net.Listen("unix", socketPath)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	requestSeen := make(chan map[string]any, 1)
	upgrader := websocket.Upgrader{}
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/rpc" {
			http.NotFound(w, r)
			return
		}
		conn, upgradeErr := upgrader.Upgrade(w, r, nil)
		if upgradeErr != nil {
			return
		}
		defer conn.Close()
		_, data, readErr := conn.ReadMessage()
		if readErr != nil {
			return
		}
		var req map[string]any
		if json.Unmarshal(data, &req) != nil {
			return
		}
		requestSeen <- req
		_ = conn.WriteJSON(map[string]any{"jsonrpc": "2.0", "id": req["id"], "result": map[string]any{"protocolVersion": "2"}})
		_, _, _ = conn.ReadMessage() // initialized notification
		<-r.Context().Done()
	})}
	go func() { _ = server.Serve(listener) }()
	defer server.Close()

	ctx, cancel := context.WithCancel(context.Background())
	s := &appServerSession{
		url:              "unix://" + socketPath,
		events:           make(chan core.Event, 1),
		ctx:              ctx,
		cancel:           cancel,
		pending:          make(map[int64]chan rpcResponseEnvelope),
		pendingApprovals: make(map[string]chan core.PermissionResult),
	}
	s.alive.Store(true)
	if err := s.connect(); err != nil {
		t.Fatal(err)
	}
	if err := s.initialize(); err != nil {
		t.Fatal(err)
	}

	select {
	case req := <-requestSeen:
		params := req["params"].(map[string]any)
		capabilities := params["capabilities"].(map[string]any)
		if capabilities["requiredHumanApproval"] != true {
			t.Fatalf("requiredHumanApproval = %#v, want true", capabilities["requiredHumanApproval"])
		}
	case <-time.After(time.Second):
		t.Fatal("initialize request not received")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestAppServerRequestResolvedReleasesPendingApproval(t *testing.T) {
	s := &appServerSession{pendingApprovals: make(map[string]chan core.PermissionResult), approvalResolved: make(map[string]chan struct{})}
	s.threadID.Store("thread-1")
	ch := make(chan core.PermissionResult, 1)
	resolved := make(chan struct{})
	s.pendingApprovals[`"approval-1"`] = ch
	s.approvalResolved[`"approval-1"`] = resolved

	s.handleNotification("serverRequest/resolved", json.RawMessage(`{"threadId":"thread-1","requestId":"approval-1"}`))

	select {
	case result := <-ch:
		if result.Behavior != "resolved" {
			t.Fatalf("behavior = %q, want resolved", result.Behavior)
		}
	default:
		t.Fatal("pending approval was not released")
	}
	if _, ok := s.pendingApprovals[`"approval-1"`]; ok {
		t.Fatal("resolved approval remains pending")
	}
	select {
	case <-resolved:
	default:
		t.Fatal("engine-facing resolution channel remains open")
	}
}

func TestAppServerUserMessageMarksExternalInteractive(t *testing.T) {
	s := &appServerSession{events: make(chan core.Event, 2)}
	s.handleItemStarted(map[string]any{
		"type":     "userMessage",
		"clientId": "codex-tui",
		"content":  []any{map[string]any{"type": "text", "text": "run tests"}},
	})

	event := <-s.events
	if event.Type != core.EventExternalUserInput || event.TurnSource != core.TurnSourceExternalInteractive || event.Content != "run tests" {
		t.Fatalf("unexpected external event: %+v", event)
	}

	s.handleItemStarted(map[string]any{
		"type":     "userMessage",
		"clientId": "cc-connect:message-1",
		"content":  []any{map[string]any{"type": "text", "text": "do not echo"}},
	})
	select {
	case event := <-s.events:
		t.Fatalf("local user message was echoed: %+v", event)
	default:
	}
}
