package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestClaudeCredentialRelayPreservesExplicitAuthentication(t *testing.T) {
	for _, name := range []string{"ANTHROPIC_API_KEY", "CLAUDE_CODE_OAUTH_TOKEN"} {
		t.Run(name, func(t *testing.T) {
			env := func(key string) string {
				if key == name {
					return "explicit-private-value"
				}
				if key == "CLAUDE_CONFIG_DIR" {
					return "/custom/profile"
				}
				return ""
			}
			lookup := func(context.Context) ([]byte, error) {
				t.Fatal("explicit authentication unexpectedly read Keychain")
				return nil, nil
			}
			got, err := claudeCredentialEnvFrom(context.Background(), env, "/fixture", lookup, time.Now())
			if err != nil || len(got) != 0 {
				t.Fatalf("explicit authentication overridden: %v", err)
			}
		})
	}
}

func TestClaudeCredentialRelayReturnsOnlyUnexpiredAccessToken(t *testing.T) {
	now := time.Now()
	raw, _ := json.Marshal(map[string]any{"claudeAiOauth": map[string]any{
		"accessToken": "opaque-private-access-value", "refreshToken": "private-refresh-value", "expiresAt": now.Add(time.Hour).UnixMilli(),
	}, "unrelated": "private-other-value"})
	got, err := claudeCredentialEnvFrom(context.Background(), func(string) string { return "" }, "/fixture", func(context.Context) ([]byte, error) { return raw, nil }, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0] != "CLAUDE_CODE_OAUTH_TOKEN=opaque-private-access-value" {
		t.Fatal("relay did not select exactly the access token")
	}
	if !bytes.Equal(raw, make([]byte, len(raw))) {
		t.Fatal("raw credential envelope was not cleared")
	}
}

func TestClaudeCredentialRelayRejectsInvalidOrUnresolvedCredentials(t *testing.T) {
	now := time.Now()
	for _, tc := range []struct{ name, body, config, want string }{
		{"expired", `{"claudeAiOauth":{"accessToken":"private-access-value","expiresAt":1}}`, "", "expired"},
		{"invalid", `{"secret":"private-access-value"`, "", "not usable"},
		{"missing", `{"claudeAiOauth":{"refreshToken":"private-refresh-value"}}`, "", "not usable"},
		{"newline", `{"claudeAiOauth":{"accessToken":"private\naccess-value"}}`, "", "not usable"},
		{"oversize", strings.Repeat("private-value", 8000), "", "oversized"},
		{"custom profile", "", "/fixture/custom", "custom CLAUDE_CONFIG_DIR"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			called := false
			getenv := func(key string) string {
				if key == "CLAUDE_CONFIG_DIR" {
					return tc.config
				}
				return ""
			}
			got, err := claudeCredentialEnvFrom(context.Background(), getenv, "/fixture", func(context.Context) ([]byte, error) {
				called = true
				return []byte(tc.body), nil
			}, now)
			if err == nil || !strings.Contains(err.Error(), tc.want) || len(got) != 0 || strings.Contains(err.Error(), "private-") {
				t.Fatalf("invalid credentials not rejected safely: %v", err)
			}
			if tc.config != "" && called {
				t.Fatal("custom profile guessed a Keychain namespace")
			}
		})
	}
	_, err := claudeCredentialEnvFrom(context.Background(), func(string) string { return "" }, "/fixture", func(context.Context) ([]byte, error) {
		return nil, errors.New("lookup failure with private-credential-output")
	}, now)
	if err == nil || strings.Contains(err.Error(), "private-credential-output") {
		t.Fatal("Keychain diagnostic output escaped")
	}
}

func TestCredentialBufferBoundsAndCancels(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	buffer := credentialBuffer{limit: 8, cancel: cancel}
	if n, err := buffer.Write([]byte("0123456789")); n != 10 || err != nil {
		t.Fatal("unexpected bounded writer result", n, err)
	}
	if len(buffer.data) != 8 || !buffer.exceeded || !errors.Is(ctx.Err(), context.Canceled) {
		t.Fatal("credential read was not bounded and canceled")
	}
}

func TestPrivateCredentialRedactsAllReturnedChannels(t *testing.T) {
	for _, key := range []string{"CLAUDE_CODE_OAUTH_TOKEN", "ANTHROPIC_API_KEY"} {
		secret := "opaque-private-value-without-known-prefix"
		result := Result{Stdout: secret, Stderr: "error:" + secret, Output: "result:" + secret}
		err := redactPrivateCredential(&result, errors.New("failed:"+secret), []string{key + "=" + secret})
		if strings.Contains(result.Stdout+result.Stderr+result.Output+err.Error(), secret) {
			t.Fatal("ephemeral access token escaped returned diagnostics")
		}
		if redactPrivateCredential(&result, context.Canceled, []string{key + "=" + secret}) != context.Canceled {
			t.Fatal("unrelated error identity was changed")
		}
	}
}
