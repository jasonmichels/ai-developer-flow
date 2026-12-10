package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRequirementsCLIRejectsUnexpectedArgumentsBeforeSetup(t *testing.T) {
	for _, args := range [][]string{{}, {"--user", "unexpected"}} {
		var out, diagnostics bytes.Buffer
		if err := runSetup(args, &out, &diagnostics); err == nil || !strings.Contains(err.Error(), "usage:") {
			t.Fatalf("setup accepted %q: %v", args, err)
		}
		if out.Len() != 0 {
			t.Fatal("invalid setup emitted a success result")
		}
	}
	var out, diagnostics bytes.Buffer
	if err := runMCP(context.Background(), []string{"unexpected"}, &out, &diagnostics); err == nil {
		t.Fatal("MCP accepted unexpected arguments")
	}
}

func TestUnknownHostRejectedBeforeOpeningData(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "absent")
	var out bytes.Buffer
	err := runMCP(context.Background(), []string{"--data", dir, "--host", "other"}, &out, &out)
	if err == nil || !strings.Contains(err.Error(), "unknown workflow host") {
		t.Fatal(err)
	}
	if _, e := os.Stat(dir); !os.IsNotExist(e) {
		t.Fatal("invalid host created workflow data")
	}
}
