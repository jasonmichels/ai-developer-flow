//go:build linux

package runner

import (
	"errors"
	"fmt"
	"go/version"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"golang.org/x/sys/unix"
)

// RunSandboxCheckExec is invoked by Bubblewrap in a fresh network and PID
// namespace. Apply the same inherited socket-family restrictions as providers,
// then replace this process so the check's exact argv and exit status survive.
func RunSandboxCheckExec(args []string) (int, error) {
	if len(args) == 0 || !filepath.IsAbs(args[0]) {
		return 1, errors.New("expected an absolute check executable")
	}
	if err := restrictLinuxReviewSockets(); err != nil {
		return 1, err
	}
	return 1, unix.Exec(args[0], args, os.Environ())
}

func linuxCheckCommand(path string, args []string, cwd, scratch string) (string, []string, string, error) {
	cwd, err := validatedDir(cwd)
	if err != nil {
		return "", nil, "", err
	}
	scratch, err = validatedDir(scratch)
	if err != nil {
		return "", nil, "", err
	}
	self, err := os.Executable()
	if err != nil {
		return "", nil, "", err
	}
	// Checks use the host-prepared disposable stage, which already excludes
	// Git and agent configuration. Reject a direct call with a live checkout.
	for _, name := range []string{".git", ".agents", ".claude", ".codex", ".mcp.json"} {
		if _, err := os.Lstat(filepath.Join(cwd, name)); !os.IsNotExist(err) {
			return "", nil, "", fmt.Errorf("verification requires a disposable stage without %s", name)
		}
	}

	b := append(linuxIsolationArgs(), "--clearenv")
	// Distro-managed runtimes, compilers, headers, and linker configuration.
	// Do not mount the host home, /etc, /run, /sys, or WSL Windows mounts.
	for _, dir := range []string{"/usr/bin", "/usr/lib", "/usr/lib64", "/usr/libexec", "/usr/share", "/usr/include", "/bin", "/lib", "/lib64", "/etc/alternatives", "/etc/ld.so.cache", "/usr/local/go"} {
		b = append(b, "--ro-bind-try", dir, dir)
	}

	home, err := os.UserHomeDir()
	if err != nil {
		return "", nil, "", err
	}
	b, goBin := linuxGoRuntime(b, home, path)
	b, nvmBin := linuxNodeRuntime(b, home)
	const privateBin = "/run/developeragent/check/bin"
	searchPath := "/opt/go-versions:" + privateBin + ":/usr/local/go/bin:/usr/bin:/bin"
	if goBin != "" {
		searchPath = goBin + ":" + searchPath
	}
	if nvmBin != "" {
		searchPath = "/opt/node/bin:" + searchPath
	}

	// A script can load sibling files relative to argv[0]. Preserve that
	// layout for distro packages and supported user-installed toolchains.
	checkPath := path
	switch {
	case filepath.Base(path) == "go" && goBin != "":
		checkPath = filepath.Join(goBin, "go")
	case nvmBin != "" && filepath.Dir(path) == nvmBin:
		checkPath = filepath.Join("/opt/node/bin", filepath.Base(path))
	case strings.HasPrefix(path, "/usr/bin/"), strings.HasPrefix(path, "/bin/"), strings.HasPrefix(path, "/usr/local/go/bin/"):
	default:
		checkPath = filepath.Join(privateBin, filepath.Base(path))
		b = append(b, "--ro-bind", path, checkPath)
	}
	b = append(b,
		"--proc", "/proc", "--dev", "/dev",
		"--bind", scratch, "/tmp", "--dir", "/tmp/home",
		"--bind", cwd, "/workspace", "--chdir", "/workspace",
		"--ro-bind", self, guestBridgeExecutable, "--remount-ro", "/",
		"--setenv", "PATH", searchPath, "--setenv", "HOME", "/tmp/home",
		"--setenv", "PWD", "/workspace", "--setenv", "TMPDIR", "/tmp",
		"--setenv", "LANG", "C.UTF-8", "--setenv", "CI", "1",
		"--setenv", "GOPATH", "/tmp/go", "--setenv", "GOCACHE", "/tmp/go-cache",
		"--setenv", "GOTELEMETRY", "off",
		"--", guestBridgeExecutable, "sandbox-check-exec", checkPath)
	return linuxBwrap, append(b, args...), "Linux Bubblewrap (disposable workspace, offline verification)", nil
}

// Use the local Go download archive as an offline file proxy. The writable
// module cache is private scratch; the user's VCS clones, config and Go build
// cache are never mounted. Preserve Go's automatic toolchain selection with
// locally installed, versioned toolchains.
func linuxGoRuntime(b []string, home, command string) ([]string, string) {
	modules := filepath.Join(home, "go", "pkg", "mod")
	downloads := filepath.Join(modules, "cache", "download")
	if plainRuntimePath(downloads) {
		b = append(b, "--ro-bind", downloads, "/opt/go-downloads", "--setenv", "GOPROXY", "file:///opt/go-downloads")
	} else {
		b = append(b, "--setenv", "GOPROXY", "off")
	}
	goBin, _ := exec.LookPath("go")
	if filepath.Base(command) == "go" {
		goBin = command
	}
	real, _ := filepath.EvalSymlinks(goBin)
	selectedRoot := filepath.Dir(filepath.Dir(real))
	guestRoot := ""
	if selectedRoot == "/usr/local/go" || strings.HasPrefix(selectedRoot, "/usr/lib/") {
		guestRoot = selectedRoot
	}
	suffix := ".linux-" + runtime.GOARCH
	const prefix = "toolchain@v0.0.1-"
	toolchains, _ := filepath.Glob(filepath.Join(modules, "golang.org", prefix+"go*"+suffix))
	for _, dir := range toolchains {
		v := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(dir), prefix), suffix)
		if !version.IsValid(v) || !plainRuntimePath(dir) {
			continue
		}
		guest := "/opt/go-toolchains/" + v
		b = append(b, "--ro-bind", dir, guest, "--symlink", guest+"/bin/go", "/opt/go-versions/"+v)
		if selectedRoot == dir {
			guestRoot = guest
		}
	}
	if guestRoot != "" {
		b = append(b, "--setenv", "GOROOT", guestRoot)
		return b, guestRoot + "/bin"
	}
	return b, ""
}

// NVM package launchers resolve node via env(1) and load files next to their
// entry points. Include the known packages without mounting all global modules
// or user configuration. Distro packages already have their normal paths.
func linuxNodeRuntime(b []string, home string) ([]string, string) {
	node, err := exec.LookPath("node")
	if err != nil {
		return b, ""
	}
	root := filepath.Dir(filepath.Dir(node))
	if filepath.Dir(root) != filepath.Join(home, ".nvm", "versions", "node") || node != filepath.Join(root, "bin", "node") || !plainRuntimePath(node) {
		return b, ""
	}
	b = append(b, "--ro-bind", node, "/opt/node/bin/node")
	for _, pkg := range []string{"npm", "pnpm", "yarn", "corepack"} {
		dir := filepath.Join(root, "lib", "node_modules", pkg)
		if plainRuntimePath(dir) {
			b = append(b, "--ro-bind", dir, "/opt/node/lib/node_modules/"+pkg)
		}
	}
	for _, name := range []string{"npm", "npx", "pnpm", "yarn", "corepack"} {
		target, err := filepath.EvalSymlinks(filepath.Join(root, "bin", name))
		if err == nil && strings.HasPrefix(target, root+"/lib/node_modules/") {
			b = append(b, "--symlink", "/opt/node"+strings.TrimPrefix(target, root), "/opt/node/bin/"+name)
		}
	}
	return b, filepath.Dir(node)
}

// A user-level tool cache is optional. Passing through a symlink here could
// expose an unrelated directory in an otherwise private check.
func plainRuntimePath(path string) bool {
	real, err := filepath.EvalSymlinks(path)
	return err == nil && real == path
}
