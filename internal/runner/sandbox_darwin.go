//go:build darwin

package runner

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

func SandboxAvailable() bool {
	st, err := os.Stat("/usr/bin/sandbox-exec")
	return err == nil && !st.IsDir() && st.Mode()&0111 != 0
}

// The whole process and its descendants inherit this Seatbelt boundary. This
// intentionally differs from a CLI sandbox that covers shell tools only. The
// profile permits reads, but writes only to one run's scratch directory and,
// for implementation/checks, the disposable staging checkout. It never grants
// git metadata writes, Apple Events, or arbitrary Mach IPC. The only network
// route is a per-run proxy that binds CONNECT and TLS SNI to provider hosts.
// The selected CLI's own authentication is a narrow read exception; this is
// not a credential-isolation boundary between that CLI and its shell tools.
func sandboxCommand(path string, args []string, cwd, scratch string, readOnly bool, provider string, proxyAddress ...string) (string, []string, string, error) {
	if !SandboxAvailable() {
		return "", nil, "", fmt.Errorf("macOS sandbox-exec unavailable; refusing unsandboxed execution")
	}
	var err error
	cwd, err = filepath.EvalSymlinks(cwd)
	if err != nil {
		return "", nil, "", err
	}
	scratch, err = filepath.EvalSymlinks(scratch)
	if err != nil {
		return "", nil, "", err
	}
	path, err = filepath.EvalSymlinks(path)
	if err != nil {
		return "", nil, "", err
	}
	profile := `(version 1)
(deny default)
(allow process-exec process-fork)
(allow signal (target same-sandbox))
(allow process-info* (target same-sandbox))
(allow file-read-metadata)
(allow file-read-data (literal "/"))
(allow sysctl-read)
(allow system-socket (require-all (socket-domain AF_SYSTEM) (socket-protocol 2)))
(allow file-write-data (literal "/dev/null"))
(allow mach-lookup
 (global-name "com.apple.system.opendirectoryd.libinfo")
 (global-name "com.apple.system.opendirectoryd.membership")
 (global-name "com.apple.system.notification_center")
 (global-name "com.apple.bsd.dirhelper")
 (global-name "com.apple.SecurityServer")
 (global-name "com.apple.securityd")
 (global-name "com.apple.TrustEvaluationAgent")
 (global-name "com.apple.trustd.agent")
 (global-name "com.apple.ocspd")
 (global-name "com.apple.networkd")
 (global-name "com.apple.SystemConfiguration.DNSConfiguration")
 (global-name "com.apple.SystemConfiguration.configd"))
`
	// System/tool installations may be read, along with the selected checkout.
	// Other user projects, key files, and sibling snapshots remain unreadable.
	readRoots := []string{cwd, scratch, "/System", "/usr", "/bin", "/sbin", "/opt/homebrew", "/Library/Apple", "/Library/Preferences", "/private/etc", "/private/var/db/timezone", "/dev", "/Applications", path}
	home, _ := os.UserHomeDir()
	readRoots = append(readRoots, filepath.Join(home, ".nvm", "versions", "node"), filepath.Join(home, "go", "pkg", "mod"))
	if provider == "codex" {
		// The CLI still needs its own authentication. These narrow exceptions
		// do not grant access to all of HOME or sibling repositories.
		codexHome := os.Getenv("CODEX_HOME")
		if codexHome == "" {
			codexHome = filepath.Join(home, ".codex")
		}
		readRoots = append(readRoots, filepath.Join(codexHome, "auth.json"), filepath.Join(codexHome, "models_cache.json"))
	}
	if provider == "claude" {
		claudeHome := os.Getenv("CLAUDE_CONFIG_DIR")
		if claudeHome == "" {
			claudeHome = filepath.Join(home, ".claude")
		}
		readRoots = append(readRoots, filepath.Join(claudeHome, ".credentials.json"))
	}
	if !readOnly {
		readRoots = append(readRoots, gitMetadataRoots(cwd)...)
	}
	for _, p := range readRoots {
		if real, e := filepath.EvalSymlinks(p); e == nil {
			p = real
		}
		profile += "(allow file-read* (subpath " + strconv.Quote(p) + "))\n"
	}
	// Quote paths as SBPL string literals; never splice raw user input.
	profile += "(allow file-write* (subpath " + strconv.Quote(scratch) + "))\n"
	if !readOnly {
		profile += "(allow file-write* (subpath " + strconv.Quote(cwd) + "))\n"
	}
	// Exclude runtime configuration from both write-capable and read-only runs.
	for _, name := range []string{".git", ".codex", ".claude", ".agents", ".mcp.json"} {
		p := filepath.Join(cwd, name)
		profile += "(deny file-write* (subpath " + strconv.Quote(p) + "))\n"
		if name != ".git" || readOnly {
			profile += "(deny file-read-data (subpath " + strconv.Quote(p) + "))\n"
		}
	}
	if provider != "" && len(proxyAddress) > 0 {
		host, port, e := net.SplitHostPort(proxyAddress[0])
		if e != nil || host != "127.0.0.1" {
			return "", nil, "", fmt.Errorf("provider proxy must bind loopback")
		}
		profile += "(allow network-outbound (remote tcp " + strconv.Quote("localhost:"+port) + "))\n"
	}
	file := filepath.Join(scratch, "policy.sb")
	if err := os.WriteFile(file, []byte(profile), 0600); err != nil {
		return "", nil, "", err
	}
	// sandbox-exec loads the policy before the child starts. The child cannot
	// widen an already installed policy, even if it edits this scratch file.
	argv := append([]string{"-f", file, path}, args...)
	mode := "read-only"
	if !readOnly {
		mode = "isolated workspace-write"
	}
	return "/usr/bin/sandbox-exec", argv, "macOS Seatbelt (whole process; " + strings.TrimSpace(mode) + ")", nil
}

func gitMetadataRoots(cwd string) []string {
	p := filepath.Join(cwd, ".git")
	var roots []string
	if i, err := os.Stat(p); err == nil && i.IsDir() {
		return []string{p}
	}
	data, err := os.ReadFile(p)
	if err != nil || len(data) > 4096 {
		return nil
	}
	line := strings.TrimSpace(string(data))
	if !strings.HasPrefix(line, "gitdir: ") {
		return nil
	}
	dir := strings.TrimSpace(strings.TrimPrefix(line, "gitdir: "))
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(cwd, dir)
	}
	dir, err = filepath.EvalSymlinks(dir)
	if err != nil {
		return nil
	}
	roots = append(roots, dir)
	common, err := os.ReadFile(filepath.Join(dir, "commondir"))
	if err == nil && len(common) < 4096 {
		p = strings.TrimSpace(string(common))
		if !filepath.IsAbs(p) {
			p = filepath.Join(dir, p)
		}
		if p, err = filepath.EvalSymlinks(p); err == nil {
			roots = append(roots, p)
		}
	}
	return roots
}
