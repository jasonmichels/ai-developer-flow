package runner

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestCodexNpmExecutable(t *testing.T) {
	arch, triple := "x64", "x86_64-unknown-linux-musl"
	if runtime.GOARCH == "arm64" {
		arch, triple = "arm64", "aarch64-unknown-linux-musl"
	} else if runtime.GOARCH != "amd64" {
		t.Skip("npm package supports amd64 and arm64")
	}
	for _, layout := range []string{"nested", "hoisted", "bundled"} {
		t.Run(layout, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("PATH", "")
			modules := filepath.Join(home, ".local", "lib", "node_modules")
			root := filepath.Join(modules, "@openai", "codex")
			launcher := filepath.Join(root, "bin", "codex.js")
			if err := os.MkdirAll(filepath.Dir(launcher), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(launcher, []byte("#!/usr/bin/env node\n"), 0700); err != nil {
				t.Fatal(err)
			}
			link := filepath.Join(home, ".local", "bin", "codex")
			makeCodexLink(t, launcher, link)
			_, err := ResolvePath("codex", link)
			if err == nil || !strings.Contains(err.Error(), "optional dependencies") {
				t.Fatalf("expected missing native package diagnostic: %v", err)
			}
			base, bin := root, "bin"
			switch layout {
			case "nested":
				base = filepath.Join(root, "node_modules", "@openai", "codex-linux-"+arch)
			case "hoisted":
				base = filepath.Join(modules, "@openai", "codex-linux-"+arch)
			case "bundled":
				bin = "codex"
			}
			payload := filepath.Join(base, "vendor", triple, bin, "codex")
			exe, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			makeCodexLink(t, exe, payload)
			for _, configured := range []string{link, launcher, "codex", ""} {
				if got, err := ResolvePath("codex", configured); err != nil || got != payload {
					t.Fatalf("ResolvePath(%q) = %q, %v; want %q", configured, got, err, payload)
				}
			}
			t.Setenv("PATH", filepath.Dir(link))
			if got, err := ResolvePath("codex", "codex"); err != nil || got != payload {
				t.Fatalf("PATH lookup = %q, %v; want npm payload", got, err)
			}
		})
	}
}

func TestWSLDesktopCodexWithMissingOrIncompatiblePATH(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", "")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	desktop := filepath.Join(home, ".local", "share", "codex", "desktop-cli", "public", "current", "codex")
	makeCodexLink(t, exe, desktop)
	if got, err := ResolvePath("codex", ""); err != nil || got != desktop {
		t.Fatalf("stripped PATH: got %q, %v", got, err)
	}
	shim := filepath.Join(home, "codex")
	if err := os.WriteFile(shim, []byte("#!/usr/bin/env node\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", home)
	if got, err := ResolvePath("codex", "codex"); err != nil || got != desktop {
		t.Fatalf("unrelated launcher on PATH: got %q, %v", got, err)
	}
	if _, err := ResolvePath("codex", shim); err == nil {
		t.Fatal("an explicitly configured unsupported shim must report an error")
	}
}

func makeCodexLink(t *testing.T, src, dst string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(dst), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(src, dst); err != nil {
		t.Fatal(err)
	}
}
