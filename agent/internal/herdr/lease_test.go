package herdr

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
)

type runnerFunc func(context.Context, ...string) ([]byte, []byte, error)

func (f runnerFunc) Run(ctx context.Context, args ...string) ([]byte, []byte, error) {
	return f(ctx, args...)
}

func TestEnsureCreatesWithExactArgvAndManagedLabels(t *testing.T) {
	spec := Spec{Name: "codex-s1", Cwd: "/work dir", Argv: []string{"codex", "--model", "x y"}, Labels: map[string]string{
		"cc-connect.project": "p1", managedLabel: "false", ownerLabel: "caller", runLabel: "caller",
	}}
	var calls [][]string
	c := testClient(func(_ context.Context, args ...string) ([]byte, []byte, error) {
		calls = append(calls, append([]string(nil), args...))
		if args[0] == "get" {
			if args[2] == "t7" {
				return terminalBytes(terminalJSON{Address: "t7", Name: spec.Name, Cwd: spec.Cwd, Argv: spec.Argv, CreatedMS: 42, State: "live", Labels: map[string]string{
					managedLabel: "true", ownerLabel: "owner-1", runLabel: "nonce-1", "cc-connect.project": "p1",
				}}), nil, nil
			}
			return nil, cliErrorJSON("not_found"), errors.New("exit 3")
		}
		return []byte(`{"address":"t7"}`), nil, nil
	})

	lease, err := c.Ensure(context.Background(), spec)
	if err != nil {
		t.Fatal(err)
	}
	if lease.Address != "t7" || lease.Owner != "owner-1" || lease.RunNonce != "nonce-1" || lease.CreatedMS != 42 {
		t.Fatalf("lease = %+v", lease)
	}
	want := []string{"run", "--json", "--bg", "--name", "codex-s1", "--cwd", "/work dir", "--no-parent", "--no-notify",
		"--label", "cc-connect.managed=true", "--label", "cc-connect.owner=owner-1", "--label", "cc-connect.project=p1",
		"--label", "cc-connect.run=nonce-1", "--", "codex", "--model", "x y"}
	if !reflect.DeepEqual(calls[1], want) {
		t.Fatalf("run argv = %#v, want %#v", calls[1], want)
	}
}

func TestEnsureAdoptsOwnedMatchingTerminal(t *testing.T) {
	terminal := ownedTerminal()
	c := testClient(func(_ context.Context, args ...string) ([]byte, []byte, error) {
		if args[0] != "get" {
			t.Fatalf("unexpected command: %v", args)
		}
		return terminalBytes(terminal), nil, nil
	})
	lease, err := c.Ensure(context.Background(), ownedSpec())
	if err != nil {
		t.Fatal(err)
	}
	if lease.Address != terminal.Address || lease.RunNonce != "old-run" {
		t.Fatalf("lease = %+v", lease)
	}
}

func TestEnsureRejectsForeignTerminal(t *testing.T) {
	terminal := ownedTerminal()
	terminal.Labels[ownerLabel] = "somebody-else"
	c := testClient(func(context.Context, ...string) ([]byte, []byte, error) {
		return terminalBytes(terminal), nil, nil
	})
	_, err := c.Ensure(context.Background(), ownedSpec())
	if !errors.Is(err, ErrForeign) {
		t.Fatalf("error = %v, want ErrForeign", err)
	}
}

func TestEnsureDoesNotCreateWhenLookupFails(t *testing.T) {
	var calls [][]string
	c := testClient(func(_ context.Context, args ...string) ([]byte, []byte, error) {
		calls = append(calls, append([]string(nil), args...))
		return nil, cliErrorJSON("unavailable"), errors.New("exit 1")
	})
	_, err := c.Ensure(context.Background(), ownedSpec())
	if err == nil {
		t.Fatal("expected lookup error")
	}
	if len(calls) != 1 || calls[0][0] != "get" {
		t.Fatalf("calls = %#v, want one get and no run", calls)
	}
}

func TestEnsureRechecksNameTakenAndAdopts(t *testing.T) {
	terminal := ownedTerminal()
	getCount := 0
	c := testClient(func(_ context.Context, args ...string) ([]byte, []byte, error) {
		if args[0] == "get" {
			getCount++
			if getCount == 1 {
				return nil, cliErrorJSON("not_found"), errors.New("exit 3")
			}
			return terminalBytes(terminal), nil, nil
		}
		return nil, cliErrorJSON("name_taken"), errors.New("exit 1")
	})
	lease, err := c.Ensure(context.Background(), ownedSpec())
	if err != nil {
		t.Fatal(err)
	}
	if lease.RunNonce != "old-run" || getCount != 2 {
		t.Fatalf("lease=%+v getCount=%d", lease, getCount)
	}
}

func TestCloseRechecksFullLeaseBeforeKill(t *testing.T) {
	terminal := ownedTerminal()
	var commands []string
	c := testClient(func(_ context.Context, args ...string) ([]byte, []byte, error) {
		commands = append(commands, args[0])
		terminal.CreatedMS++
		return terminalBytes(terminal), nil, nil
	})
	lease := leaseFor(c, ownedTerminal())
	err := lease.Close(context.Background())
	if !errors.Is(err, ErrLeaseLost) {
		t.Fatalf("error = %v, want ErrLeaseLost", err)
	}
	if !reflect.DeepEqual(commands, []string{"get"}) {
		t.Fatalf("commands = %v", commands)
	}
}

func TestCloseKillsAndRemovesVerifiedLease(t *testing.T) {
	terminal := ownedTerminal()
	var calls [][]string
	c := testClient(func(_ context.Context, args ...string) ([]byte, []byte, error) {
		calls = append(calls, append([]string(nil), args...))
		return terminalBytes(terminal), nil, nil
	})
	if err := leaseFor(c, terminal).Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	want := [][]string{{"get", "--json", "t9"}, {"kill", "--json", "t9"}, {"get", "--json", "t9"}, {"rm", "--json", "t9"}}
	if !reflect.DeepEqual(calls, want) {
		t.Fatalf("calls = %#v, want %#v", calls, want)
	}
}

func TestLeaseSetLabelsUsesAddressAndSortedUTF8Values(t *testing.T) {
	terminal := ownedTerminal()
	var calls [][]string
	c := testClient(func(_ context.Context, args ...string) ([]byte, []byte, error) {
		calls = append(calls, append([]string(nil), args...))
		return terminalBytes(terminal), nil, nil
	})
	lease := leaseFor(c, terminal)
	if err := lease.SetLabels(context.Background(), map[string]string{
		"herdrel.name": "修复登录问题", "herdr.tab": "修复登录问题",
	}); err != nil {
		t.Fatal(err)
	}
	want := [][]string{
		{"get", "--json", "t9"},
		{"label", "--json", "t9", "herdr.tab=修复登录问题", "herdrel.name=修复登录问题"},
	}
	if !reflect.DeepEqual(calls, want) {
		t.Fatalf("calls = %#v, want %#v", calls, want)
	}
}

func TestEnsureAdoptsAfterPresentationLabelsChange(t *testing.T) {
	terminal := ownedTerminal()
	terminal.Labels["herdr.tab"] = "用户重命名"
	terminal.Labels["herdrel.name"] = "用户重命名"
	spec := ownedSpec()
	spec.Labels["herdr.tab"] = "initial"
	spec.Labels["herdrel.name"] = "initial"
	c := testClient(func(context.Context, ...string) ([]byte, []byte, error) {
		return terminalBytes(terminal), nil, nil
	})
	if _, err := c.Ensure(context.Background(), spec); err != nil {
		t.Fatalf("presentation label change should not lose lease: %v", err)
	}
}

func TestEnsureCancellationCompensatesCreatedTerminal(t *testing.T) {
	spec := ownedSpec()
	terminal := ownedTerminal()
	terminal.Labels[runLabel] = "nonce-1"
	ctx, cancel := context.WithCancel(context.Background())
	var commands []string
	c := testClient(func(_ context.Context, args ...string) ([]byte, []byte, error) {
		commands = append(commands, args[0])
		switch len(commands) {
		case 1:
			return nil, cliErrorJSON("not_found"), errors.New("exit 3")
		case 2:
			cancel()
			return []byte(`{"address":"t9"}`), nil, nil
		default:
			return terminalBytes(terminal), nil, nil
		}
	})
	_, err := c.Ensure(ctx, spec)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want canceled", err)
	}
	want := []string{"get", "run", "get", "kill", "get", "rm"}
	if !reflect.DeepEqual(commands, want) {
		t.Fatalf("commands = %v, want %v", commands, want)
	}
}

func testClient(run runnerFunc) *Client {
	return &Client{Owner: "owner-1", runner: run, nonce: func() (string, error) { return "nonce-1", nil }}
}

func ownedSpec() Spec {
	return Spec{Name: "codex-s1", Cwd: "/repo", Argv: []string{"codex", "--no-daemon"}, Labels: map[string]string{"cc-connect.session": "s1"}}
}

func ownedTerminal() terminalJSON {
	return terminalJSON{Address: "t9", Name: "codex-s1", Cwd: "/repo", Argv: []string{"codex", "--no-daemon"}, CreatedMS: 100, State: "live", Labels: map[string]string{
		managedLabel: "true", ownerLabel: "owner-1", runLabel: "old-run", "cc-connect.session": "s1",
	}}
}

func leaseFor(c *Client, terminal terminalJSON) *Lease {
	return &Lease{Address: terminal.Address, Owner: c.Owner, RunNonce: terminal.Labels[runLabel], CreatedMS: terminal.CreatedMS, Argv: terminal.Argv, Cwd: terminal.Cwd, client: c}
}

func terminalBytes(terminal terminalJSON) []byte {
	data, _ := json.Marshal(terminal)
	return data
}

func cliErrorJSON(kind string) []byte {
	data, _ := json.Marshal(errorEnvelope{Error: hcError{Kind: kind, Message: kind}})
	return data
}
