package runner

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestRunPreflightDoesNotReportMainLaunch(t *testing.T) {
	runner := New(Config{})
	for _, req := range []Request{
		{Provider: "claude"},
		{Provider: "claude", Prompt: "review", Schema: json.RawMessage("invalid")},
		{Provider: "claude", Prompt: "review", CWD: filepath.Join(t.TempDir(), "missing")},
	} {
		calls := 0
		gates := 0
		req.BeforeStart = func() (func(), error) { gates++; return nil, nil }
		req.OnStarted = func() error { calls++; return nil }
		result, err := runner.Run(context.Background(), req)
		if err == nil || result.LaunchState != LaunchNotStarted || calls != 0 || gates != 0 {
			t.Fatalf("preflight reported a launch: result=%+v callbacks=%d gates=%d err=%v", result, calls, gates, err)
		}
	}
}

func TestLaunchAuthorizationBoundary(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("Unix subprocess fixtures")
	}
	for _, missing := range []bool{false, true} {
		name := "started"
		path := "/bin/sh"
		if missing {
			name = "start failure"
			path = filepath.Join(t.TempDir(), "missing")
		}
		t.Run(name, func(t *testing.T) {
			cmd := exec.CommandContext(context.Background(), path, "-c", "exit 0")
			released := false
			var hadProcessAtRelease bool
			err := startProcess(cmd, func() (func(), error) {
				if cmd.Process != nil {
					t.Fatal("authorization ran after process start")
				}
				return func() {
					released = true
					hadProcessAtRelease = cmd.Process != nil
				}, nil
			})
			if !released || hadProcessAtRelease == missing || (err != nil) != missing {
				t.Fatalf("authorization lock released at wrong boundary: released=%v process=%v err=%v", released, hadProcessAtRelease, err)
			}
			if !missing {
				if err := cmd.Wait(); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
	t.Run("gate refuses", func(t *testing.T) {
		want := errors.New("stage was canceled during preflight")
		released, notified := false, false
		result, err := runProcessEnvStarted(context.Background(), "/bin/sh", []string{"-c", "exit 0"}, "", "", time.Second, 1024, "", nil, func() (func(), error) {
			return func() { released = true }, want
		}, func() error { notified = true; return nil })
		if !errors.Is(err, want) || !released || notified || result.LaunchState != LaunchNotStarted {
			t.Fatalf("refused launch still started: %+v released=%v notified=%v err=%v", result, released, notified, err)
		}
	})
	t.Run("gate releases before launch notification", func(t *testing.T) {
		released := false
		result, err := runProcessEnvStarted(context.Background(), "/bin/sh", []string{"-c", "exit 0"}, "", "", time.Second, 1024, "", nil, func() (func(), error) {
			return func() { released = true }, nil
		}, func() error {
			if !released {
				return errors.New("launch notification ran while gate was held")
			}
			return nil
		})
		if err != nil || !released || result.LaunchState != LaunchStarted {
			t.Fatalf("gate and notification ordering failed: %+v err=%v", result, err)
		}
	})
}

func TestProcessLaunchAccounting(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("Unix subprocess fixtures")
	}
	t.Run("start failure", func(t *testing.T) {
		calls := 0
		result, err := runProcessEnvStarted(context.Background(), filepath.Join(t.TempDir(), "missing"), nil, "", "", time.Second, 1024, "", nil, nil, func() error { calls++; return nil })
		if err == nil || result.LaunchState != LaunchNotStarted || calls != 0 {
			t.Fatalf("failed start spent a launch: %+v callbacks=%d err=%v", result, calls, err)
		}
	})
	t.Run("canceled before start", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		calls := 0
		result, err := runProcessEnvStarted(ctx, "/bin/sh", []string{"-c", "exit 0"}, "", "", time.Second, 1024, "", nil, nil, func() error { calls++; return nil })
		if !errors.Is(err, context.Canceled) || result.LaunchState != LaunchNotStarted || calls != 0 {
			t.Fatalf("pre-start cancellation spent a launch: %+v callbacks=%d err=%v", result, calls, err)
		}
	})
	t.Run("started process fails", func(t *testing.T) {
		calls := 0
		result, err := runProcessEnvStarted(context.Background(), "/bin/sh", []string{"-c", "exit 7"}, "", "", time.Second, 1024, "", nil, nil, func() error { calls++; return nil })
		if err == nil || result.LaunchState != LaunchStarted || result.ExitCode != 7 || calls != 1 {
			t.Fatalf("started failure lost launch: %+v callbacks=%d err=%v", result, calls, err)
		}
	})
	t.Run("launch persistence fails", func(t *testing.T) {
		want := errors.New("fixture launch persistence failed")
		calls := 0
		start := time.Now()
		result, err := runProcessEnvStarted(context.Background(), "/bin/sh", []string{"-c", "sleep 30 & wait"}, "", "", time.Minute, 1024, "", nil, nil, func() error { calls++; return want })
		if !errors.Is(err, want) || result.LaunchState != LaunchStarted || calls != 1 || result.ExitCode == 0 || time.Since(start) > 3*time.Second {
			t.Fatalf("launch callback failure did not terminate/reap child: %+v callbacks=%d err=%v", result, calls, err)
		}
	})
	t.Run("cancel after start", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		calls := 0
		result, err := runProcessEnvStarted(ctx, "/bin/sh", []string{"-c", "sleep 30 & wait"}, "", "", time.Minute, 1024, "", nil, nil, func() error { calls++; cancel(); return nil })
		if !errors.Is(err, context.Canceled) || result.LaunchState != LaunchStarted || calls != 1 || !result.Canceled {
			t.Fatalf("post-start cancellation lost launch: %+v callbacks=%d err=%v", result, calls, err)
		}
	})
}

func TestAppServerLaunchAccounting(t *testing.T) {
	calls := 0
	req := Request{CWD: "/fixture", Prompt: "inspect", Timeout: 5 * time.Second, OnStarted: func() error { calls++; return nil }}
	result, err := runCodexAppServer(context.Background(), os.Args[0], []string{"-test.run=TestRPCFixtureProcess"}, t.TempDir(), req, []string{"ENGINEERING_RPC_FIXTURE=1"})
	if err != nil || result.LaunchState != LaunchStarted || !result.Completed || calls != 1 {
		t.Fatalf("app-server launch missing: %+v callbacks=%d err=%v", result, calls, err)
	}

	want := errors.New("fixture launch persistence failed")
	req.OnStarted = func() error { return want }
	start := time.Now()
	result, err = runCodexAppServer(context.Background(), os.Args[0], []string{"-test.run=TestRPCFixtureProcess"}, t.TempDir(), req, []string{"ENGINEERING_RPC_FIXTURE=1"})
	if !errors.Is(err, want) || result.LaunchState != LaunchStarted || result.Completed || time.Since(start) > 3*time.Second {
		t.Fatalf("app-server continued after launch callback failed: %+v err=%v", result, err)
	}

	calls = 0
	req.OnStarted = func() error { calls++; return nil }
	result, err = runCodexAppServer(context.Background(), filepath.Join(t.TempDir(), "missing"), nil, t.TempDir(), req, nil)
	if err == nil || result.LaunchState != LaunchNotStarted || calls != 0 {
		t.Fatalf("app-server failed start reported launched: %+v callbacks=%d err=%v", result, calls, err)
	}

	released := false
	req.BeforeStart = func() (func(), error) { return func() { released = true }, want }
	result, err = runCodexAppServer(context.Background(), os.Args[0], []string{"-test.run=TestRPCFixtureProcess"}, t.TempDir(), req, []string{"ENGINEERING_RPC_FIXTURE=1"})
	if !errors.Is(err, want) || result.LaunchState != LaunchNotStarted || calls != 0 || !released {
		t.Fatalf("app-server ignored refused launch gate: %+v callbacks=%d released=%v err=%v", result, calls, released, err)
	}
}
