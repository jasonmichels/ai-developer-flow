//go:build linux

package runner

import (
	"context"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestLinuxOfflineCheck(t *testing.T) {
	if !SandboxAvailable() {
		t.Skip("Bubblewrap namespaces unavailable")
	}
	cwd := t.TempDir()
	hostFile := filepath.Join(t.TempDir(), "outside")
	if err := os.WriteFile(hostFile, []byte("host only"), 0600); err != nil {
		t.Fatal(err)
	}
	host, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer host.Close()
	if err := os.WriteFile(filepath.Join(cwd, "input"), []byte(hostFile+"\n"+host.Addr().String()), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ANTHROPIC_API_KEY", "test-only")
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:1")
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	result, err := New(Config{DataDir: t.TempDir()}).ExecuteCheck(context.Background(), cwd, []string{self, "-test.run=^TestLinuxOfflineCheckChild$"}, 15*time.Second, 8192)
	if err != nil || !strings.Contains(result.Stdout, "PASS") {
		t.Fatalf("offline check: %v\n%s\n%s", err, result.Stdout, result.Stderr)
	}
	if _, err := os.Stat(filepath.Join(cwd, "check-output")); err != nil {
		t.Fatal("check did not write to disposable workspace", err)
	}
}

func TestLinuxOfflineCheckChild(t *testing.T) {
	if cwd, _ := os.Getwd(); cwd != "/workspace" {
		t.Skip("run by isolated parent")
	}
	input, err := os.ReadFile("input")
	if err != nil {
		t.Fatal(err)
	}
	hostFile, hostAddress, ok := strings.Cut(string(input), "\n")
	if !ok {
		t.Fatal("bad check fixture")
	}
	for _, path := range []string{hostFile, "/mnt/c", "/run/WSL", "/init", guestProxySocket} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("unexpected host path %s: %v", path, err)
		}
	}
	for _, name := range []string{"ANTHROPIC_API_KEY", "OPENAI_API_KEY", "HTTP_PROXY", "WSL_INTEROP"} {
		if _, ok := os.LookupEnv(name); ok {
			t.Fatalf("inherited %s", name)
		}
	}
	if conn, err := net.DialTimeout("tcp4", hostAddress, time.Second); err == nil {
		conn.Close()
		t.Fatal("host listener accessible")
	}
	if fd, err := unix.Socket(unix.AF_VSOCK, unix.SOCK_STREAM, 0); !errors.Is(err, unix.EPERM) {
		if err == nil {
			unix.Close(fd)
		}
		t.Fatalf("unexpected WSL socket result: %v", err)
	}
	if err := os.WriteFile("check-output", []byte("result"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(os.Getenv("HOME"), "check-cache"), nil, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestLinuxInstalledNPMCheck(t *testing.T) {
	if os.Getenv("ENGINEERING_TEST_INSTALLED_CLIS") != "1" || !SandboxAvailable() {
		t.Skip("requires installed CLI smoke checks")
	}
	if _, err := exec.LookPath("npm"); err != nil {
		t.Skip("npm unavailable")
	}
	cwd := t.TempDir()
	manifest := `{"name":"check-fixture","scripts":{"test":"node -e \"console.log('offline npm check')\""}}`
	if err := os.WriteFile(filepath.Join(cwd, "package.json"), []byte(manifest), 0600); err != nil {
		t.Fatal(err)
	}
	r, err := New(Config{DataDir: t.TempDir()}).ExecuteCheck(context.Background(), cwd, []string{"npm", "test"}, 30*time.Second, 4096)
	if err != nil || !strings.Contains(r.Stdout, "offline npm check") {
		t.Fatalf("offline npm test: %v\n%s\n%s", err, r.Stdout, r.Stderr)
	}
}

func TestLinuxInstalledGoModuleCheck(t *testing.T) {
	if os.Getenv("ENGINEERING_TEST_INSTALLED_CLIS") != "1" || !SandboxAvailable() {
		t.Skip("requires installed CLI smoke checks")
	}
	cwd := t.TempDir()
	for _, name := range []string{"go.mod", "go.sum"} {
		data, err := os.ReadFile(filepath.Join("..", "..", name))
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(filepath.Join(cwd, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	code := "package fixture\nimport \"golang.org/x/sys/unix\"\nconst _ = unix.EPERM\n"
	if err := os.WriteFile(filepath.Join(cwd, "fixture.go"), []byte(code), 0600); err != nil {
		t.Fatal(err)
	}
	r, err := New(Config{DataDir: t.TempDir()}).ExecuteCheck(context.Background(), cwd, []string{"go", "test", "./..."}, 90*time.Second, 16<<10)
	if err != nil {
		t.Fatalf("offline module build: %v\n%s\n%s", err, r.Stdout, r.Stderr)
	}
}
