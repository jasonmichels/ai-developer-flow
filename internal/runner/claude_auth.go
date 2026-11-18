package runner

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"developeragent/internal/processcontrol"
)

const claudeCredentialLimit = 64 << 10

// claudeCredentialEnv relays only the selected provider's access token. Native
// macOS Keychain APIs require read access to the whole login database; granting
// that to a reviewer would defeat the provider-specific credential boundary.
// The host instead reads the exact Claude item, without changing it, and gives
// the child the documented OAuth access-token environment variable. It never
// forwards a refresh token, changes process-wide environment, or writes auth.
func claudeCredentialEnv(ctx context.Context) ([]string, error) {
	if runtime.GOOS != "darwin" {
		return nil, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	return claudeCredentialEnvFrom(ctx, os.Getenv, home, readClaudeKeychain, time.Now())
}

func claudeCredentialEnvFrom(ctx context.Context, getenv func(string) string, home string, lookup func(context.Context) ([]byte, error), now time.Time) ([]string, error) {
	if getenv("ANTHROPIC_API_KEY") != "" || getenv("CLAUDE_CODE_OAUTH_TOKEN") != "" {
		return nil, nil // Explicit native authentication already passes through.
	}
	if custom := getenv("CLAUDE_CONFIG_DIR"); custom != "" && filepath.Clean(custom) != filepath.Join(home, ".claude") {
		return nil, errors.New("sandboxed Claude review cannot resolve the Keychain namespace for custom CLAUDE_CONFIG_DIR; use an explicitly configured CLAUDE_CODE_OAUTH_TOKEN or ANTHROPIC_API_KEY, or the default local Claude profile")
	}
	raw, err := lookup(ctx)
	defer clear(raw)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New("could not read the local Claude Code login from Keychain; open Claude Code and sign in normally, then explicitly retry the review")
	}
	if len(raw) == 0 || len(raw) > claudeCredentialLimit {
		return nil, errors.New("local Claude Code credential is missing or oversized; sign in again through Claude Code")
	}
	var state struct {
		OAuth struct {
			AccessToken string `json:"accessToken"`
			ExpiresAt   *int64 `json:"expiresAt"`
		} `json:"claudeAiOauth"`
	}
	if json.Unmarshal(raw, &state) != nil || len(state.OAuth.AccessToken) < 8 || strings.ContainsAny(state.OAuth.AccessToken, " \t\r\n\x00") {
		return nil, errors.New("local Claude Code OAuth credential is not usable; sign in again through Claude Code")
	}
	if state.OAuth.ExpiresAt != nil && !time.UnixMilli(*state.OAuth.ExpiresAt).After(now) {
		return nil, errors.New("local Claude Code OAuth login has expired; open Claude Code to refresh it or sign in normally, then explicitly retry the review")
	}
	return []string{"CLAUDE_CODE_OAUTH_TOKEN=" + state.OAuth.AccessToken}, nil
}

// readClaudeKeychain never returns stderr or command output through an error.
// Only this fixed service is queried: no keychain enumeration or write occurs.
func readClaudeKeychain(parent context.Context) ([]byte, error) {
	ctx, cancel := context.WithTimeout(parent, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/bin/security", "find-generic-password", "-s", "Claude Code-credentials", "-w")
	cmd.Env = processEnv("")
	buffer := &credentialBuffer{limit: claudeCredentialLimit, cancel: cancel}
	cmd.Stdout = buffer
	cmd.Stderr = io.Discard
	processcontrol.Configure(cmd)
	cmd.WaitDelay = time.Second
	err := cmd.Run()
	processcontrol.Cleanup(cmd)
	if err != nil || buffer.exceeded {
		clear(buffer.data)
		if parent.Err() != nil {
			return nil, parent.Err()
		}
		return nil, errors.New("Claude Keychain lookup failed or exceeded its bounds")
	}
	return buffer.data, nil
}

type credentialBuffer struct {
	data     []byte
	limit    int
	exceeded bool
	cancel   context.CancelFunc
}

func (b *credentialBuffer) Write(p []byte) (int, error) {
	n := len(p)
	remaining := b.limit - len(b.data)
	if len(p) > remaining {
		p = p[:remaining]
		b.exceeded = true
		b.cancel()
	}
	b.data = append(b.data, p...)
	return n, nil
}

func redactPrivateCredential(result *Result, err error, environment []string) error {
	for _, entry := range environment {
		key, value, found := strings.Cut(entry, "=")
		if !found || value == "" || key != "CLAUDE_CODE_OAUTH_TOKEN" && key != "ANTHROPIC_API_KEY" {
			continue
		}
		result.Stdout = strings.ReplaceAll(result.Stdout, value, "[REDACTED]")
		result.Stderr = strings.ReplaceAll(result.Stderr, value, "[REDACTED]")
		result.Output = strings.ReplaceAll(result.Output, value, "[REDACTED]")
		if err != nil && strings.Contains(err.Error(), value) {
			err = errors.New(strings.ReplaceAll(err.Error(), value, "[REDACTED]"))
		}
	}
	return err
}
