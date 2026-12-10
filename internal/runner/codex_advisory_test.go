package runner

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestCodexAdvisoryNormalProfile(t *testing.T) {
	project, cli, data := t.TempDir(), filepath.Join(t.TempDir(), "codex"), t.TempDir()
	t.Setenv("HOST_SETTING_SENTINEL", "normal")
	t.Setenv("TEST_PROJECT", project)
	// The fake accepts the exact protocol. In particular there is no permission
	// override, model override, added workspace, persistent trust, or resume.
	const stub = `#!/bin/sh
set -eu
test "$PWD" = "$TEST_PROJECT" && test "$HOST_SETTING_SENTINEL" = normal
test "$#" = 8
test "$1" = exec && test "$2" = --ephemeral && test "$3" = --skip-git-repo-check
test "$4" = --output-schema && test "$6" = --output-last-message && test "$8" = -
grep -q '"input_hash"' "$5" && grep -q '"report"' "$5"
input=$(cat)
case "$input" in *Antigravity*'"review-digest"'*'My rubric'*) ;; *) exit 8;; esac
printf '%s' "$TEST_RESULT" > "$7"
`
	if err := os.WriteFile(cli, []byte(stub), 0700); err != nil {
		t.Fatal(err)
	}
	r := New(Config{CodexPath: cli, DataDir: data})
	for _, tc := range []struct {
		name, result string
		ok           bool
	}{
		{"success", `{"input_hash":"review-digest","report":"Review result"}`, true},
		{"wrong input", `{"input_hash":"some other review","report":"Review result"}`, false},
		{"empty report", `{"input_hash":"review-digest","report":"  "}`, false},
		{"bad output", "`formatted`", false},
		{"oversized report", `{"input_hash":"review-digest","report":"` + strings.Repeat("x", AdvisoryReportLimit+1) + `"}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("TEST_RESULT", tc.result)
			got, model, err := r.RunCodexAdvisory(context.Background(), project, "My rubric", "review-digest", data)
			if tc.ok {
				if err != nil || got != "Review result" || model != "" {
					t.Fatal(got, model, err)
				}
			} else if err == nil || got != "" || model != "" {
				t.Fatal("accepted invalid result", err)
			}
			entries, err := os.ReadDir(filepath.Join(data, "runner"))
			if err != nil || len(entries) != 0 {
				t.Fatal("left advisory response in scratch", err)
			}
		})
	}
}

func TestCodexAdvisoryExecutableAvailability(t *testing.T) {
	project := t.TempDir()
	r := New(Config{CodexPath: filepath.Join(t.TempDir(), "missing-codex")})
	_, _, err := r.RunCodexAdvisory(context.Background(), project, "rubric", "hash", "")
	if !errors.Is(err, ErrCodexMissing) {
		t.Fatal(err)
	}
	local := filepath.Join(project, "codex")
	if err = os.WriteFile(local, []byte("#!/bin/sh\nexit 99\n"), 0700); err != nil {
		t.Fatal(err)
	}
	r = New(Config{CodexPath: local})
	if _, _, err = r.RunCodexAdvisory(context.Background(), project, "rubric", "hash", ""); err == nil || errors.Is(err, ErrCodexMissing) || !strings.Contains(err.Error(), "inside the reviewed project") {
		t.Fatal("repository executable must be diagnosed without running it", err)
	}
	// The desktop CLI is usable even when Antigravity's PATH omits it.
	home := t.TempDir()
	desktop := filepath.Join(home, ".local", "share", "codex", "desktop-cli", "public", "current", "codex")
	if err = os.MkdirAll(filepath.Dir(desktop), 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(desktop, []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("PATH", "")
	if runtime.GOOS == "linux" {
		if got, err := NormalCodexPath(project); err != nil || got != desktop {
			t.Fatalf("desktop CLI resolution: %q %v", got, err)
		}
	}
}
