//go:build linux

package runner

import (
	"context"
	"debug/elf"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

const linuxBwrap = "/usr/bin/bwrap"
const guestClaude = "/run/developeragent/claude"
const linuxCABundle = "/etc/ssl/certs/ca-certificates.crt"

// The dashboard also requires writable roles and trusted checks. On Linux
// only the native Codex workflow's read-only Claude reviewer is implemented.
func SandboxAvailable() bool { return false }

func linuxIsolationArgs() []string {
	return []string{"--unshare-user", "--disable-userns", "--assert-userns-disabled",
		"--unshare-net", "--unshare-pid", "--unshare-ipc", "--unshare-uts", "--unshare-cgroup",
		"--new-session", "--die-with-parent", "--cap-drop", "ALL"}
}

func providerSandboxAvailable(provider, path string) bool {
	if provider != "claude" || (runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64") {
		return false
	}
	// A binary on PATH does not establish that the kernel allows the required
	// namespaces. Exercise the namespace setup without any credentials or network.
	if _, err := os.Stat(linuxCABundle); err != nil {
		return false
	}
	args, err := linuxRuntime(linuxIsolationArgs(), map[string]bool{}, path, "/probe")
	if err != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	// Exercise the selected executable: wrappers that require the user's npm
	// tree are deliberately unsupported by the minimal runtime.
	args = append(args, "--proc", "/proc", "--dev", "/dev", "--tmpfs", "/tmp", "--remount-ro", "/", "--", "/probe", "--version")
	cmd := exec.CommandContext(ctx, linuxBwrap, args...)
	cmd.Env = []string{"PATH=/usr/bin"}
	return cmd.Run() == nil
}

// linuxRuntime mounts a single native ELF executable and its system library
// dependencies. Never run ldd against the selected executable and never bind
// a user's CLI installation directory or all of the host's /usr or /etc.
func linuxRuntime(args []string, mounted map[string]bool, source, target string) ([]string, error) {
	if mounted[target] {
		return args, nil
	}
	mounted[target] = true
	source, err := filepath.EvalSymlinks(source)
	if err != nil {
		return nil, err
	}
	file, err := elf.Open(source)
	if err != nil {
		return nil, fmt.Errorf("read ELF runtime %s: %w", source, err)
	}
	defer file.Close()
	args = append(args, "--ro-bind", source, target)
	libs, err := file.ImportedLibraries()
	if err != nil {
		return nil, err
	}
	dirs := []string{"/lib64", "/usr/lib64", "/lib", "/usr/lib"}
	switch runtime.GOARCH {
	case "amd64":
		dirs = append([]string{"/lib/x86_64-linux-gnu", "/usr/lib/x86_64-linux-gnu"}, dirs...)
	case "arm64":
		dirs = append([]string{"/lib/aarch64-linux-gnu", "/usr/lib/aarch64-linux-gnu"}, dirs...)
	default:
		return nil, errors.New("read-only Linux reviewer requires amd64 or arm64")
	}
	for _, prog := range file.Progs {
		if prog.Type != elf.PT_INTERP {
			continue
		}
		value, e := io.ReadAll(io.LimitReader(prog.Open(), 4096))
		if e != nil {
			return nil, e
		}
		loader := strings.TrimSuffix(string(value), "\x00")
		if !isStandardLoader(loader) {
			return nil, errors.New("review executable uses an unsupported ELF interpreter")
		}
		args, err = linuxRuntime(args, mounted, loader, loader)
		if err != nil {
			return nil, err
		}
	}
	for _, lib := range libs {
		if lib == "" || filepath.Base(lib) != lib || lib == "." || lib == ".." {
			return nil, errors.New("review executable uses a non-system library path")
		}
		found := false
		for _, dir := range dirs {
			p := filepath.Join(dir, lib)
			if st, e := os.Stat(p); e == nil && st.Mode().IsRegular() {
				args, err = linuxRuntime(args, mounted, p, p)
				if err != nil {
					return nil, err
				}
				found = true
				break
			}
		}
		if !found {
			return nil, fmt.Errorf("review runtime requires unavailable system library %s", lib)
		}
	}
	return args, nil
}

func isStandardLoader(path string) bool {
	switch path {
	case "/lib64/ld-linux-x86-64.so.2", "/lib/ld-linux-aarch64.so.1",
		"/lib/ld-musl-x86_64.so.1", "/lib/ld-musl-aarch64.so.1":
		return true
	}
	return false
}

func sandboxCommand(path string, args []string, cwd, scratch string, readOnly bool, provider string, proxyAddress ...string) (string, []string, string, error) {
	if !readOnly || provider != "claude" {
		return "", nil, "", errors.New("Linux isolation supports only read-only Claude reviews")
	}
	if len(proxyAddress) != 2 || proxyAddress[0] != guestProxyAddress || !filepath.IsAbs(proxyAddress[1]) {
		return "", nil, "", errors.New("Linux review requires its private provider proxy socket")
	}
	sock, err := os.Lstat(proxyAddress[1])
	if err != nil || sock.Mode()&os.ModeSocket == 0 {
		return "", nil, "", errors.New("private provider proxy socket is unavailable")
	}
	cwd, err = validatedDir(cwd)
	if err != nil {
		return "", nil, "", err
	}
	self, err := os.Executable()
	if err != nil {
		return "", nil, "", err
	}
	b := linuxIsolationArgs()
	mounted := map[string]bool{}
	for _, pair := range [][2]string{{self, guestBridgeExecutable}, {path, guestClaude}, {"/bin/sh", "/bin/sh"}} {
		b, err = linuxRuntime(b, mounted, pair[0], pair[1])
		if err != nil {
			return "", nil, "", err
		}
	}
	if _, e := os.Stat("/usr/bin/rg"); e == nil {
		b, err = linuxRuntime(b, mounted, "/usr/bin/rg", "/usr/bin/rg")
		if err != nil {
			return "", nil, "", err
		}
	}
	b = append(b, "--proc", "/proc", "--dev", "/dev",
		"--size", "536870912", "--tmpfs", "/tmp", "--dir", "/tmp/home", "--dir", "/tmp/config",
		"--ro-bind", linuxCABundle, linuxCABundle,
		"--ro-bind", proxyAddress[1], guestProxySocket,
		"--ro-bind", cwd, "/evidence")
	// Hide any real repo metadata or agent configuration that exists at the
	// snapshot root. Do not let a reserved symlink redirect a masking mount.
	for _, name := range []string{".git", ".codex", ".claude", ".agents", ".mcp.json"} {
		st, e := os.Lstat(filepath.Join(cwd, name))
		if os.IsNotExist(e) {
			continue
		}
		if e != nil || (!st.IsDir() && !st.Mode().IsRegular()) {
			return "", nil, "", fmt.Errorf("unsafe review metadata path %s", name)
		}
		target := "/evidence/" + name
		if st.IsDir() {
			b = append(b, "--tmpfs", target, "--remount-ro", target)
		} else {
			b = append(b, "--ro-bind", "/dev/null", target)
		}
	}
	b = append(b, "--remount-ro", "/", "--chdir", "/evidence",
		"--setenv", "HOME", "/tmp/home", "--setenv", "PATH", "/usr/bin:/bin",
		"--setenv", "PWD", "/evidence", "--setenv", "SHELL", "/bin/sh",
		"--setenv", "CLAUDE_CONFIG_DIR", "/tmp/config", "--setenv", "TMPDIR", "/tmp",
		"--setenv", "CLAUDE_CODE_TMPDIR", "/tmp", "--setenv", "XDG_CACHE_HOME", "/tmp/cache",
		"--setenv", "CLAUDE_CODE_DEBUG_LOGS_DIR", "/tmp", "--unsetenv", "GOCACHE",
		"--unsetenv", "SSL_CERT_DIR", "--setenv", "SSL_CERT_FILE", linuxCABundle,
		"--", guestBridgeExecutable, "sandbox-proxy-exec", guestClaude)
	return linuxBwrap, append(b, args...), "Linux Bubblewrap (read-only evidence, isolated namespaces, provider proxy only)", nil
}

// Network namespaces do not isolate every Linux socket family (notably
// hypervisor sockets on WSL). Restrict the trusted relay and every descendant
// to guest IP and Unix sockets. io_uring must not open sockets through a
// separate kernel interface. Refuse alternate syscall ABIs as well.
func restrictLinuxReviewSockets() error {
	var arch uint32
	switch runtime.GOARCH {
	case "amd64":
		arch = unix.AUDIT_ARCH_X86_64
	case "arm64":
		arch = unix.AUDIT_ARCH_AARCH64
	default:
		return errors.New("unsupported Linux seccomp architecture")
	}
	load := func(offset uint32) unix.SockFilter {
		return unix.SockFilter{Code: unix.BPF_LD | unix.BPF_W | unix.BPF_ABS, K: offset}
	}
	jump := func(code uint16, k uint32, yes, no uint8) unix.SockFilter {
		return unix.SockFilter{Code: unix.BPF_JMP | code | unix.BPF_K, K: k, Jt: yes, Jf: no}
	}
	ret := func(k uint32) unix.SockFilter { return unix.SockFilter{Code: unix.BPF_RET | unix.BPF_K, K: k} }
	deny := ret(unix.SECCOMP_RET_ERRNO | uint32(unix.EPERM))
	filter := []unix.SockFilter{
		load(4), jump(unix.BPF_JEQ, arch, 1, 0), ret(unix.SECCOMP_RET_KILL_PROCESS),
		load(0), jump(unix.BPF_JGE, 0x40000000, 0, 1), deny,
	}
	// Keyrings are not covered by the IPC namespace. Reviews have no need
	// for the caller's keyring and get only the selected provider credential.
	for _, nr := range []uint32{unix.SYS_IO_URING_SETUP, unix.SYS_IO_URING_ENTER, unix.SYS_IO_URING_REGISTER, unix.SYS_KEYCTL, unix.SYS_ADD_KEY, unix.SYS_REQUEST_KEY} {
		filter = append(filter, jump(unix.BPF_JEQ, nr, 0, 1), deny)
	}
	filter = append(filter, jump(unix.BPF_JEQ, unix.SYS_SOCKET, 1, 0),
		jump(unix.BPF_JEQ, unix.SYS_SOCKETPAIR, 0, 5), load(16),
		jump(unix.BPF_JEQ, unix.AF_UNIX, 3, 0), jump(unix.BPF_JEQ, unix.AF_INET, 2, 0),
		jump(unix.BPF_JEQ, unix.AF_INET6, 1, 0), deny, ret(unix.SECCOMP_RET_ALLOW))
	prog := unix.SockFprog{Len: uint16(len(filter)), Filter: &filter[0]}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		return err
	}
	r, _, errno := unix.Syscall6(unix.SYS_SECCOMP, unix.SECCOMP_SET_MODE_FILTER, unix.SECCOMP_FILTER_FLAG_TSYNC, uintptr(unsafe.Pointer(&prog)), 0, 0, 0)
	runtime.KeepAlive(filter)
	if errno != 0 {
		return errno
	}
	if r != 0 {
		return errors.New("could not apply the review socket filter to every thread")
	}
	return nil
}
