//go:build linux

package runner

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// In a real installation the current executable dispatches this private
// command in cmd/engineer. Exercise the same helper in a test binary.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "sandbox-proxy-exec" {
		code, err := RunSandboxProxyExec(os.Args[2:])
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(code)
	}
	if len(os.Args) > 1 && os.Args[1] == "sandbox-check-exec" {
		code, err := RunSandboxCheckExec(os.Args[2:])
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
		}
		os.Exit(code)
	}
	os.Exit(m.Run())
}

func TestLinuxReadOnlyClaudeSandbox(t *testing.T) {
	if !providerSandboxAvailable("claude", "/usr/bin/true") {
		t.Skip("required Bubblewrap namespaces unavailable")
	}
	cwd, scratch := t.TempDir(), t.TempDir()
	outside := filepath.Join(t.TempDir(), "host-only")
	for _, file := range []string{outside, filepath.Join(cwd, "ticket"), filepath.Join(cwd, ".mcp.json")} {
		if err := os.WriteFile(file, []byte("fixture"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(cwd, ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cwd, ".git", "config"), []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(cwd, "outside")); err != nil {
		t.Fatal(err)
	}
	hostListener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer hostListener.Close()
	proxy, err := startSandboxProxy("claude")
	if err != nil {
		t.Fatal(err)
	}
	defer proxy.Close()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmdPath, args, _, err := sandboxCommand(executable, []string{"-test.run=^TestLinuxReviewChild$"},
		cwd, scratch, true, "claude", proxy.sandboxAddresses()...)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, cmdPath, args...)
	cmd.Env = []string{"REVIEW_CHILD=1", "HOST_FILE=" + outside, "HOST_PORT=" + hostListener.Addr().String()}
	output, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(output), "PASS") {
		t.Fatalf("isolated child: %v\n%s", err, output)
	}

	for _, tc := range []struct {
		name   string
		script string
		code   int
	}{
		{"nonzero reviewer exit", "exit 42", 42},
		{"terminated reviewer", "kill -TERM $$", 128 + int(unix.SIGTERM)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			command, args, _, err := sandboxCommand("/bin/sh", []string{"-c", tc.script}, cwd, scratch, true, "claude", proxy.sandboxAddresses()...)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, command, args...)
			cmd.Env = []string{"CI=1"}
			output, err := cmd.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != tc.code {
				t.Fatalf("expected reviewer exit %d, got %v: %s", tc.code, err, output)
			}
		})
	}

	t.Run("installed native CLI", func(t *testing.T) {
		if os.Getenv("ENGINEERING_TEST_INSTALLED_CLIS") != "1" {
			t.Skip("opt-in installed CLI smoke check")
		}
		claude, err := exec.LookPath("claude")
		if err != nil {
			t.Skip("optional Claude Code binary is not installed")
		}
		cmdPath, args, _, err := sandboxCommand(claude, []string{"--version"}, cwd, scratch, true, "claude", proxy.sandboxAddresses()...)
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.CommandContext(ctx, cmdPath, args...)
		cmd.Env = []string{"CI=1"}
		out, err := cmd.CombinedOutput()
		if err != nil || !strings.Contains(string(out), "Claude Code") {
			t.Fatalf("isolated claude --version: %v\n%s", err, out)
		}
	})
}

func TestLinuxReviewChild(t *testing.T) {
	if os.Getenv("REVIEW_CHILD") != "1" {
		t.Skip("run by the isolated parent")
	}
	if b, err := os.ReadFile("ticket"); err != nil || string(b) != "fixture" {
		t.Fatalf("read captured input: %q, %v", b, err)
	}
	for _, name := range []string{"ticket", "new-file", ".git/config", "/run/developeragent/new-file"} {
		if err := os.WriteFile(name, []byte("changed"), 0600); err == nil {
			t.Fatalf("wrote protected path %s", name)
		}
	}
	for _, name := range []string{os.Getenv("HOST_FILE"), "outside", ".git/config", ".mcp.json", "/init", "/mnt/c", "/run/WSL", "/dev/dxg", "/var/run/docker.sock"} {
		if data, err := os.ReadFile(name); err == nil && (name != ".mcp.json" || len(data) != 0) {
			t.Fatalf("read forbidden path %s", name)
		}
	}
	if _, err := os.Stat("/mnt/c"); !os.IsNotExist(err) {
		t.Fatalf("unexpected Windows mount: %v", err)
	}
	if err := os.WriteFile(filepath.Join(os.Getenv("HOME"), "private"), []byte("ok"), 0600); err != nil {
		t.Fatalf("guest temporary home: %v", err)
	}
	status, err := os.ReadFile("/proc/self/status")
	if err != nil || !strings.Contains(string(status), "CapEff:\t0000000000000000") || !strings.Contains(string(status), "NoNewPrivs:\t1") {
		t.Fatal("child retained privileges")
	}
	if fd, err := unix.Socket(unix.AF_VSOCK, unix.SOCK_STREAM, 0); !errors.Is(err, unix.EPERM) {
		if err == nil {
			_ = unix.Close(fd)
		}
		t.Fatalf("unexpected hypervisor socket result: %v", err)
	}
	if err := unix.Unshare(unix.CLONE_NEWUSER); err == nil {
		t.Fatal("nested user namespace available")
	}
	if c, err := net.DialTimeout("tcp4", os.Getenv("HOST_PORT"), time.Second); err == nil {
		c.Close()
		t.Fatal("host TCP listener reachable with direct networking")
	}
	c, err := net.DialTimeout("tcp4", guestProxyAddress, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(2 * time.Second))
	_, err = fmt.Fprint(c, "CONNECT example.com:443 HTTP/1.1\r\nHost: example.com:443\r\n\r\n")
	if err != nil {
		t.Fatal(err)
	}
	res, err := http.ReadResponse(bufio.NewReader(c), &http.Request{Method: http.MethodConnect})
	if err != nil || res.StatusCode != http.StatusForbidden {
		t.Fatalf("guest relay did not enforce the provider allowlist: %v", err)
	}
}

func TestLinuxSandboxRejectsMissingProviderProxy(t *testing.T) {
	for _, test := range []struct {
		provider string
		readOnly bool
	}{{"claude", false}, {"codex", true}, {"unknown", false}, {"claude", true}} {
		if _, _, _, err := sandboxCommand("/bin/true", nil, t.TempDir(), t.TempDir(), test.readOnly, test.provider); err == nil {
			t.Fatalf("accepted mode or missing private proxy: %+v", test)
		}
	}
}

func TestLinuxDashboardProviderRoles(t *testing.T) {
	if !SandboxAvailable() {
		t.Skip("required Bubblewrap namespaces unavailable")
	}
	codexHome := t.TempDir()
	t.Setenv("CODEX_HOME", codexHome)
	if err := os.WriteFile(filepath.Join(codexHome, "auth.json"), []byte("fixture-auth"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(codexHome, "config.toml"), []byte("host config"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, provider := range []string{"codex", "claude"} {
		for _, readOnly := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s/readOnly=%v", provider, readOnly), func(t *testing.T) {
				cwd := t.TempDir()
				for _, name := range []string{"ticket", ".mcp.json"} {
					if err := os.WriteFile(filepath.Join(cwd, name), []byte("fixture\n"), 0600); err != nil {
						t.Fatal(err)
					}
				}
				proxy, err := startSandboxProxy(provider)
				if err != nil {
					t.Fatal(err)
				}
				defer proxy.Close()
				script := `test "$PWD" = /evidence && read -r ticket <ticket && test "$ticket" = fixture && test ! -s .mcp.json && test ! -e "$1/config.toml" || exit 2`
				if provider == "codex" {
					script += `; test "$(cat "$CODEX_HOME/auth.json")" = fixture-auth && test ! -e "$CODEX_HOME/config.toml" || exit 3; echo fail > "$CODEX_HOME/auth.json" && exit 4`
				} else {
					script += `; test ! -e /tmp/codex-home/auth.json || exit 3`
				}
				if readOnly {
					script += `; echo fail > ticket && exit 5; exit 0`
				} else {
					script += `; echo changed > ticket || exit 5; exit 0`
				}
				path, args, _, err := sandboxCommand("/bin/sh", []string{"-c", script, "sh", codexHome}, cwd, t.TempDir(), readOnly, provider, proxy.sandboxAddresses()...)
				if err != nil {
					t.Fatal(err)
				}
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				cmd := exec.CommandContext(ctx, path, args...)
				cmd.Env = []string{"CI=1"}
				if output, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("provider stage: %v: %s", err, output)
				}
				want := "fixture\n"
				if !readOnly {
					want = "changed\n"
				}
				if out, err := os.ReadFile(filepath.Join(cwd, "ticket")); err != nil || string(out) != want {
					t.Fatalf("stage contains %q: %v", out, err)
				}
			})
		}
	}
}

func TestLinuxReadOnlyRunCannotBecomeWritableCheck(t *testing.T) {
	if _, _, _, err := sandboxCommand("/bin/true", nil, t.TempDir(), t.TempDir(), true, ""); err == nil {
		t.Fatal("accepted read-only request as a writable verification command")
	}
}

// Exercise the actual Desktop distribution's app-server and shell helper without
// starting a model turn. The guest proxy socket is deliberately offline.
func TestInstalledLinuxCodexShell(t *testing.T) {
	if os.Getenv("ENGINEERING_TEST_INSTALLED_CLIS") != "1" {
		t.Skip("opt-in installed Codex smoke check")
	}
	binary, err := ResolvePath("codex", "")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("CODEX_HOME", t.TempDir())
	cwd := t.TempDir()
	if err := os.WriteFile(filepath.Join(cwd, "ticket"), []byte("worktree evidence"), 0600); err != nil {
		t.Fatal(err)
	}
	proxyDir, err := os.MkdirTemp("/tmp", "codex-shell-test-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(proxyDir)
	socket := filepath.Join(proxyDir, "offline.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go func() {
		for {
			conn, e := listener.Accept()
			if e != nil {
				return
			}
			conn.Close()
		}
	}()
	args, _, err := buildArgs(Request{Provider: "codex"}, "/evidence", "/tmp", true)
	if err != nil {
		t.Fatal(err)
	}
	path, args, _, err := sandboxCommand(binary, args, cwd, t.TempDir(), true, "codex", guestProxyAddress, socket)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Env = []string{"LANG=C", "CI=1"}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { stdin.Close(); cancel(); _ = cmd.Wait() }()
	in := json.NewEncoder(stdin)
	out := json.NewDecoder(stdout)
	call := func(id int, method string, params any) json.RawMessage {
		t.Helper()
		if err := in.Encode(map[string]any{"id": id, "method": method, "params": params}); err != nil {
			t.Fatal(err)
		}
		for {
			var msg rpcMessage
			if err := out.Decode(&msg); err != nil {
				t.Fatalf("%s response: %v", method, err)
			}
			if string(msg.ID) != fmt.Sprint(id) {
				continue
			}
			if msg.Error != nil {
				t.Fatalf("%s: %s", method, msg.Error.Message)
			}
			return msg.Result
		}
	}
	call(0, "initialize", map[string]any{"clientInfo": map[string]string{"name": "dashboard_shell_test", "version": "1"}, "capabilities": map[string]bool{"experimentalApi": true}})
	if err := in.Encode(map[string]any{"method": "initialized", "params": map[string]any{}}); err != nil {
		t.Fatal(err)
	}
	result := call(1, "command/exec", map[string]any{
		"command": []string{"/bin/sh", "-c", "cat ticket"}, "cwd": "/evidence",
		"sandboxPolicy": map[string]any{"type": "externalSandbox", "networkAccess": "enabled"},
	})
	var shell struct {
		ExitCode       int
		Stdout, Stderr string
	}
	if err := json.Unmarshal(result, &shell); err != nil || shell.ExitCode != 0 || shell.Stdout != "worktree evidence" {
		t.Fatalf("unexpected shell result %s: %v", result, err)
	}
}
