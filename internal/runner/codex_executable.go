package runner

import (
	"debug/elf"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

func providerExecutable(provider, path string) (string, error) {
	path, err := filepath.Abs(path)
	if err != nil || runtime.GOOS != "linux" || provider != "codex" {
		return path, err
	}
	if nativeELF(path) {
		return path, nil
	}
	// npm links its global bin/codex to the JS launcher. Resolve the Linux
	// payload directly, as that launcher does, without executing Node or
	// exposing the npm installation inside the provider sandbox.
	entry, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	if !strings.HasSuffix(entry, "/node_modules/@openai/codex/bin/codex.js") {
		return "", fmt.Errorf("%s is not a native Linux Codex executable or the @openai/codex npm launcher", path)
	}
	var arch, triple string
	switch runtime.GOARCH {
	case "amd64":
		arch, triple = "x64", "x86_64-unknown-linux-musl"
	case "arm64":
		arch, triple = "arm64", "aarch64-unknown-linux-musl"
	default:
		return "", fmt.Errorf("Codex npm does not provide a Linux binary for %s", runtime.GOARCH)
	}
	root := filepath.Dir(filepath.Dir(entry))
	platform := "codex-linux-" + arch
	// npm can nest the platform package under codex or hoist it next to
	// codex. Older releases also bundled the vendor directory in codex.
	for _, pkg := range []string{
		filepath.Join(root, "node_modules", "@openai", platform),
		filepath.Join(filepath.Dir(root), platform),
		root,
	} {
		for _, bin := range []string{"bin", "codex"} {
			candidate := filepath.Join(pkg, "vendor", triple, bin, "codex")
			if nativeELF(candidate) {
				return candidate, nil
			}
		}
	}
	return "", fmt.Errorf("%s has no executable Linux %s payload; reinstall @openai/codex with its optional dependencies or select a native Codex binary", path, arch)
}

func nativeELF(path string) bool {
	st, err := os.Stat(path)
	if err != nil || !st.Mode().IsRegular() || st.Mode()&0111 == 0 {
		return false
	}
	file, err := elf.Open(path)
	if err != nil {
		return false
	}
	defer file.Close()
	if file.Type != elf.ET_EXEC && file.Type != elf.ET_DYN {
		return false
	}
	switch runtime.GOARCH {
	case "amd64":
		return file.Machine == elf.EM_X86_64
	case "arm64":
		return file.Machine == elf.EM_AARCH64
	default:
		return false
	}
}
