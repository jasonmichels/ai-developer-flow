//go:build darwin || linux

package processcontrol

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"syscall"
	"testing"
	"time"
)

func TestProcessGroupCancellation(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/bin/sleep", "30")
	Configure(cmd)
	if err := cmd.Cancel(); !errors.Is(err, os.ErrProcessDone) {
		t.Fatalf("unstarted process cancellation: %v", err)
	}
	Cleanup(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer Cleanup(cmd)
	group, err := syscall.Getpgid(cmd.Process.Pid)
	if err != nil || group != cmd.Process.Pid {
		_ = cmd.Cancel()
		_ = cmd.Wait()
		t.Fatalf("child did not get an isolated process group: group=%d child=%d err=%v", group, cmd.Process.Pid, err)
	}
	if err := cmd.Cancel(); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err == nil {
		t.Fatal("canceled child completed successfully")
	}
	Cleanup(cmd)
	if err := cmd.Cancel(); !errors.Is(err, os.ErrProcessDone) {
		t.Fatalf("exited process cancellation: %v", err)
	}
}
