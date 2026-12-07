package runner

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestLinuxClaudeLoginRelaysOnlyDefaultProfileAccessToken(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("ANTHROPIC_API_KEY", "")
	t.Setenv("CLAUDE_CODE_OAUTH_TOKEN", "")
	profile := filepath.Join(home, ".claude")
	if err := os.Mkdir(profile, 0700); err != nil {
		t.Fatal(err)
	}
	const login = `{"claudeAiOauth":{"accessToken":"fixture-access-token","refreshToken":"fixture-refresh-token"}}`
	if err := os.WriteFile(filepath.Join(profile, ".credentials.json"), []byte(login), 0600); err != nil {
		t.Fatal(err)
	}
	env, err := claudeCredentialEnv(context.Background())
	if err != nil || len(env) != 1 || env[0] != "CLAUDE_CODE_OAUTH_TOKEN=fixture-access-token" {
		t.Fatal("default Linux credential did not yield the expected access token", err)
	}
}

func TestLinuxClaudeLoginRejectsRedirectsAndNonregularFiles(t *testing.T) {
	for _, kind := range []string{"profile symlink", "file symlink", "fifo", "oversize", "shared writable"} {
		t.Run(kind, func(t *testing.T) {
			home := t.TempDir()
			profile := filepath.Join(home, ".claude")
			other := t.TempDir()
			if err := os.WriteFile(filepath.Join(other, ".credentials.json"), []byte("unrelated"), 0600); err != nil {
				t.Fatal(err)
			}
			if kind == "profile symlink" {
				if err := os.Symlink(other, profile); err != nil {
					t.Fatal(err)
				}
			} else if err := os.Mkdir(profile, 0700); err != nil {
				t.Fatal(err)
			}
			file := filepath.Join(profile, ".credentials.json")
			var err error
			switch kind {
			case "file symlink":
				err = os.Symlink(filepath.Join(other, ".credentials.json"), file)
			case "fifo":
				err = syscall.Mkfifo(file, 0600)
			case "oversize":
				err = os.WriteFile(file, make([]byte, claudeCredentialLimit+1), 0600)
			case "shared writable":
				if err = os.WriteFile(file, []byte("unrelated"), 0600); err == nil {
					err = os.Chmod(file, 0666)
				}
			}
			if err != nil {
				t.Fatal(err)
			}
			if body, err := readNativeClaudeLogin(context.Background(), home); err == nil || len(body) != 0 {
				t.Fatal("unexpected credential store accepted")
			}
		})
	}
}
