// Package herdr manages cc-connect-owned Herdr Core terminals.
package herdr

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"sort"
	"strings"
	"time"
)

const (
	managedLabel = "cc-connect.managed"
	ownerLabel   = "cc-connect.owner"
	runLabel     = "cc-connect.run"
)

var (
	ErrForeign   = errors.New("herdr: terminal is not owned by this client")
	ErrLeaseLost = errors.New("herdr: terminal no longer matches lease")
)

type Spec struct {
	Name   string
	Cwd    string
	Argv   []string
	Labels map[string]string
}

type Lease struct {
	Address   string
	Owner     string
	RunNonce  string
	CreatedMS int64
	Argv      []string
	Cwd       string
	client    *Client
}

type runner interface {
	Run(context.Context, ...string) ([]byte, []byte, error)
}

type Client struct {
	Owner  string
	runner runner
	nonce  func() (string, error)
}

func NewClient(owner string) *Client {
	return &Client{Owner: owner, runner: commandRunner{binary: "hc"}, nonce: randomNonce}
}

func (c *Client) Ensure(ctx context.Context, spec Spec) (*Lease, error) {
	if err := c.validate(spec); err != nil {
		return nil, err
	}
	terminal, err := c.get(ctx, spec.Name)
	if err == nil {
		return c.adopt(terminal, spec)
	}
	if !isKind(err, "not_found") {
		return nil, err
	}

	runNonce, err := c.nonce()
	if err != nil {
		return nil, fmt.Errorf("herdr: generate run nonce: %w", err)
	}
	labels := cloneLabels(spec.Labels)
	labels[managedLabel] = "true"
	labels[ownerLabel] = c.Owner
	labels[runLabel] = runNonce
	stdout, stderr, runErr := c.runner.Run(ctx, createArgs(spec, labels)...)
	if runErr != nil {
		createErr := commandError("run", stderr, runErr)
		if ctx.Err() != nil {
			c.compensate(spec.Name, runNonce)
			return nil, fmt.Errorf("herdr: create terminal: %w", ctx.Err())
		}
		if isKind(createErr, "name_taken") {
			terminal, getErr := c.get(ctx, spec.Name)
			if getErr != nil {
				return nil, fmt.Errorf("herdr: recheck terminal after name conflict: %w", getErr)
			}
			return c.adopt(terminal, spec)
		}
		return nil, createErr
	}

	var created struct {
		Address string `json:"address"`
	}
	if err := json.Unmarshal(stdout, &created); err != nil || created.Address == "" {
		c.compensate(spec.Name, runNonce)
		if err == nil {
			err = errors.New("missing address")
		}
		return nil, fmt.Errorf("herdr: decode created terminal: %w", err)
	}
	if ctx.Err() != nil {
		c.compensate(created.Address, runNonce)
		return nil, fmt.Errorf("herdr: create terminal: %w", ctx.Err())
	}
	terminal, err = c.get(ctx, created.Address)
	if err != nil {
		c.compensate(created.Address, runNonce)
		return nil, fmt.Errorf("herdr: verify created terminal: %w", err)
	}
	lease, err := c.leaseFrom(terminal, spec, runNonce)
	if err != nil {
		c.compensate(created.Address, runNonce)
		return nil, err
	}
	return lease, nil
}

func (l *Lease) Close(ctx context.Context) error {
	if l == nil || l.client == nil {
		return errors.New("herdr: invalid lease")
	}
	terminal, err := l.client.get(ctx, l.Address)
	if err != nil {
		return fmt.Errorf("herdr: verify lease before close: %w", err)
	}
	if !l.matches(terminal) {
		return fmt.Errorf("%w: %s", ErrLeaseLost, l.Address)
	}
	if terminal.State == "live" {
		if _, stderr, err := l.client.runner.Run(ctx, "kill", "--json", l.Address); err != nil {
			return commandError("kill", stderr, err)
		}
		terminal, err = l.client.get(ctx, l.Address)
		if err != nil {
			return fmt.Errorf("herdr: verify lease before remove: %w", err)
		}
		if !l.matches(terminal) {
			return fmt.Errorf("%w: %s changed after kill", ErrLeaseLost, l.Address)
		}
	}
	if _, stderr, err := l.client.runner.Run(ctx, "rm", "--json", l.Address); err != nil {
		return commandError("rm", stderr, err)
	}
	return nil
}

// SetLabels updates presentation metadata on the terminal while preserving
// the address- and nonce-based lease identity. Empty values remove labels.
func (l *Lease) SetLabels(ctx context.Context, labels map[string]string) error {
	if l == nil || l.client == nil {
		return errors.New("herdr: invalid lease")
	}
	terminal, err := l.client.get(ctx, l.Address)
	if err != nil {
		return fmt.Errorf("herdr: verify lease before label: %w", err)
	}
	if !l.matches(terminal) {
		return fmt.Errorf("%w: %s", ErrLeaseLost, l.Address)
	}
	args := []string{"label", "--json", l.Address}
	keys := make([]string, 0, len(labels))
	for key := range labels {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		args = append(args, key+"="+labels[key])
	}
	if _, stderr, err := l.client.runner.Run(ctx, args...); err != nil {
		return commandError("label", stderr, err)
	}
	return nil
}

func (c *Client) validate(spec Spec) error {
	if strings.TrimSpace(c.Owner) == "" {
		return errors.New("herdr: owner is required")
	}
	if spec.Name == "" {
		return errors.New("herdr: terminal name is required")
	}
	if spec.Cwd == "" {
		return errors.New("herdr: terminal cwd is required")
	}
	if len(spec.Argv) == 0 || spec.Argv[0] == "" {
		return errors.New("herdr: terminal argv is required")
	}
	return nil
}

func (c *Client) get(ctx context.Context, target string) (terminalJSON, error) {
	stdout, stderr, err := c.runner.Run(ctx, "get", "--json", target)
	if err != nil {
		return terminalJSON{}, commandError("get", stderr, err)
	}
	var terminal terminalJSON
	if err := json.Unmarshal(stdout, &terminal); err != nil {
		return terminalJSON{}, fmt.Errorf("herdr: decode get response: %w", err)
	}
	return terminal, nil
}

func (c *Client) adopt(terminal terminalJSON, spec Spec) (*Lease, error) {
	if terminal.Labels[managedLabel] != "true" || terminal.Labels[ownerLabel] != c.Owner {
		return nil, fmt.Errorf("%w: %s", ErrForeign, terminal.Address)
	}
	runNonce := terminal.Labels[runLabel]
	if runNonce == "" {
		return nil, fmt.Errorf("%w: %s has no run nonce", ErrLeaseLost, terminal.Address)
	}
	return c.leaseFrom(terminal, spec, runNonce)
}

func (c *Client) leaseFrom(terminal terminalJSON, spec Spec, runNonce string) (*Lease, error) {
	if terminal.State != "live" || terminal.Name != spec.Name || terminal.Cwd != spec.Cwd || !equalStrings(terminal.Argv, spec.Argv) ||
		terminal.Labels[managedLabel] != "true" || terminal.Labels[ownerLabel] != c.Owner || terminal.Labels[runLabel] != runNonce ||
		!containsLabels(terminal.Labels, spec.Labels) {
		return nil, fmt.Errorf("%w: terminal %s does not match requested process", ErrLeaseLost, terminal.Address)
	}
	return &Lease{Address: terminal.Address, Owner: c.Owner, RunNonce: runNonce, CreatedMS: terminal.CreatedMS, Argv: append([]string(nil), terminal.Argv...), Cwd: terminal.Cwd, client: c}, nil
}

func containsLabels(got, want map[string]string) bool {
	for key, value := range want {
		if key == managedLabel || key == ownerLabel || key == runLabel {
			continue
		}
		if strings.HasPrefix(key, "herdr.") || strings.HasPrefix(key, "herdrel.") {
			continue
		}
		if got[key] != value {
			return false
		}
	}
	return true
}

func (l *Lease) matches(t terminalJSON) bool {
	return t.Address == l.Address && t.CreatedMS == l.CreatedMS && t.Cwd == l.Cwd && equalStrings(t.Argv, l.Argv) &&
		t.Labels[managedLabel] == "true" && t.Labels[ownerLabel] == l.Owner && t.Labels[runLabel] == l.RunNonce
}

func (c *Client) compensate(target, runNonce string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	t, err := c.get(ctx, target)
	if err != nil || t.Labels[managedLabel] != "true" || t.Labels[ownerLabel] != c.Owner || t.Labels[runLabel] != runNonce {
		return
	}
	if t.State == "live" {
		_, _, _ = c.runner.Run(ctx, "kill", "--json", t.Address)
		t, err = c.get(ctx, t.Address)
		if err != nil || t.Labels[managedLabel] != "true" || t.Labels[ownerLabel] != c.Owner || t.Labels[runLabel] != runNonce {
			return
		}
	}
	_, _, _ = c.runner.Run(ctx, "rm", "--json", t.Address)
}

func createArgs(spec Spec, labels map[string]string) []string {
	args := []string{"run", "--json", "--bg", "--name", spec.Name, "--cwd", spec.Cwd, "--no-parent", "--no-notify"}
	keys := make([]string, 0, len(labels))
	for key := range labels {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		args = append(args, "--label", key+"="+labels[key])
	}
	args = append(args, "--")
	return append(args, spec.Argv...)
}

func cloneLabels(labels map[string]string) map[string]string {
	cloned := make(map[string]string, len(labels)+3)
	for key, value := range labels {
		cloned[key] = value
	}
	return cloned
}

func randomNonce() (string, error) {
	var data [16]byte
	if _, err := rand.Read(data[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(data[:]), nil
}

type commandRunner struct{ binary string }

func (r commandRunner) Run(ctx context.Context, args ...string) ([]byte, []byte, error) {
	cmd := exec.CommandContext(ctx, r.binary, args...)
	var stdout, stderr strings.Builder
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	return []byte(stdout.String()), []byte(stderr.String()), err
}

type terminalJSON struct {
	Address   string            `json:"address"`
	Name      string            `json:"name"`
	Cwd       string            `json:"cwd"`
	Argv      []string          `json:"argv"`
	Labels    map[string]string `json:"labels"`
	CreatedMS int64             `json:"created_ms"`
	State     string            `json:"state"`
}

type hcError struct {
	Kind    string `json:"kind"`
	Message string `json:"message"`
	Hint    string `json:"hint"`
}

type errorEnvelope struct {
	Error hcError `json:"error"`
}

type cliError struct {
	operation string
	detail    hcError
	cause     error
}

func (e *cliError) Error() string {
	if e.detail.Message != "" {
		return fmt.Sprintf("herdr: hc %s: %s", e.operation, e.detail.Message)
	}
	return fmt.Sprintf("herdr: hc %s: %v", e.operation, e.cause)
}
func (e *cliError) Unwrap() error { return e.cause }

func commandError(operation string, stderr []byte, cause error) error {
	var envelope errorEnvelope
	_ = json.Unmarshal(stderr, &envelope)
	return &cliError{operation: operation, detail: envelope.Error, cause: cause}
}

func isKind(err error, kind string) bool {
	var cliErr *cliError
	return errors.As(err, &cliErr) && cliErr.detail.Kind == kind
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
