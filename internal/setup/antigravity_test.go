package setup

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"developeragent/skills"
)

func TestInstallAntigravityForNativeAndWindows(t *testing.T) {
	o := fixture(t)
	o.WindowsHome, o.WSLDistribution, o.WSLUser = t.TempDir(), "My WSL", "user"
	// Users with an existing Codex-only installation should be able to add
	// Antigravity without reconfiguring Codex or losing old manifest entries.
	previous, err := Install(o)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(o.WindowsHome, ".gemini")); !os.IsNotExist(err) {
		t.Fatal("non-Antigravity installation modified an Antigravity profile")
	}
	codexConfig := read(t, previous.CodexConfig)
	winConfig := filepath.Join(o.WindowsHome, ".gemini", "config", "mcp_config.json")
	put(t, winConfig, nil) // agy itself can create a zero-byte config
	o.Antigravity = true
	result, err := Install(o)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.AntigravityConfigs) != 2 || len(result.AntigravitySkillDirs) != 2 || !bytes.Equal(read(t, previous.CodexConfig), codexConfig) {
		t.Fatalf("incorrect upgrade targets: %+v", result)
	}
	canonical, err := fs.Glob(skills.FS, "*/SKILL.md")
	if err != nil || len(canonical) != 12 {
		t.Fatalf("expected all twelve engineering skills, got %v: %v", canonical, err)
	}
	for i, profile := range []string{o.Home, o.WindowsHome} {
		dir := filepath.Join(profile, ".gemini", "config")
		if result.AntigravityConfigs[i] != filepath.Join(dir, "mcp_config.json") || result.AntigravitySkillDirs[i] != filepath.Join(dir, "skills") {
			t.Fatalf("wrong Antigravity targets %v %v", result.AntigravityConfigs, result.AntigravitySkillDirs)
		}
		var cfg struct {
			Servers map[string]struct {
				serverLaunch
				Disabled *bool `json:"disabled"`
			} `json:"mcpServers"`
		}
		if err := json.Unmarshal(read(t, result.AntigravityConfigs[i]), &cfg); err != nil {
			t.Fatal(err)
		}
		command := result.Executable
		args := []string{"mcp", "--data", result.DataDir, "--host", "antigravity", "--claude", o.ClaudePath}
		if i == 1 {
			command = "wsl.exe"
			args = append([]string{"--distribution", o.WSLDistribution, "--user", o.WSLUser, "--cd", "/", "--exec", result.Executable}, args...)
		}
		server := cfg.Servers[ServerName]
		if server.Command != command || !slices.Equal(server.Args, args) || server.Disabled == nil || *server.Disabled {
			t.Fatalf("wrong MCP launch: %+v", server)
		}
		for _, entry := range canonical {
			err := fs.WalkDir(skills.FS, strings.TrimSuffix(entry, "/SKILL.md"), func(path string, d fs.DirEntry, err error) error {
				if err != nil || d.IsDir() {
					return err
				}
				expected, err := skills.AntigravityFile(path)
				if err != nil {
					return err
				}
				installed := filepath.Join(result.AntigravitySkillDirs[i], filepath.FromSlash(path))
				if !bytes.Equal(read(t, installed), expected) || result.SkillHashes[installed] != hash(expected) {
					t.Fatalf("wrong skill or reference: %s", installed)
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	if again, err := Install(o); err != nil || len(again.Changed) != 0 {
		t.Fatalf("Antigravity reinstallation not idempotent: %v %v", again.Changed, err)
	}
	o.Antigravity = false
	if again, err := Install(o); err != nil || len(again.Changed) != 0 {
		t.Fatalf("Codex-only reinstallation lost Antigravity state: %v %v", again.Changed, err)
	}
}

func TestInstallAntigravityPreservesSettingsAndRejectsCustomLaunch(t *testing.T) {
	o := fixture(t)
	o.Antigravity = true
	config := filepath.Join(o.Home, ".gemini", "config", "mcp_config.json")
	put(t, config, []byte("{\r\n \"big\": 9007199254740993999, \"mcpServers\":{\"other\":{\"url\":\"https://example.test/foo\"}}\r\n}\r\n"))
	first, err := Install(o)
	if err != nil || len(first.AntigravityConfigs) != 1 {
		t.Fatalf("native installation failed: %v", err)
	}
	modified := bytes.Replace(read(t, config), []byte(`"disabled": false`), []byte(`"env": { "OPTION": "mine" }, "disabled": true`), 1)
	put(t, config, modified)
	if again, err := Install(o); err != nil || len(again.Changed) != 0 || !bytes.Equal(read(t, config), modified) {
		t.Fatalf("custom setting changed on reinstall: %v %v", again.Changed, err)
	}
	o.ClaudePath += "-new"
	if _, err = Install(o); err != nil {
		t.Fatal(err)
	}
	body := read(t, config)
	for _, value := range []string{`"big": 9007199254740993999`, `"url": "https://example.test/foo"`, `"OPTION": "mine"`, `"disabled": true`, o.ClaudePath, "\r\n"} {
		if !bytes.Contains(body, []byte(value)) {
			t.Fatalf("upgrade dropped %q", value)
		}
	}
	conflict := bytes.Replace(body, []byte(o.ClaudePath), []byte("/my-custom-launch"), 1)
	put(t, config, conflict)
	put(t, o.Executable, []byte("new binary"))
	if _, err := Install(o); err == nil || !bytes.Equal(read(t, config), conflict) || bytes.Equal(read(t, first.Executable), read(t, o.Executable)) {
		t.Fatalf("modified server did not block installation: %v", err)
	}
}

func TestInstallAntigravityChecksBothProfilesBeforeAnyWrite(t *testing.T) {
	for _, tc := range []struct {
		name string
		path string
		body string
	}{
		{"malformed", "mcp_config.json", "invalid"},
		{"invalid object", "mcp_config.json", `{"mcpServers":null}`},
		{"duplicate", "mcp_config.json", `{"mcpServers":{},"mcpServers":{}}`},
		{"unowned server", "mcp_config.json", `{"mcpServers":{"developeragent_requirements":{"command":"custom","args":[]}}}`},
		{"custom skill", "skills/engineering-workflow/SKILL.md", "my skill"},
		{"additional reference", "skills/plan-review/references/mine.md", "my notes"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o := fixture(t)
			o.Antigravity = true
			o.WindowsHome, o.WSLDistribution, o.WSLUser = t.TempDir(), "Ubuntu", "user"
			target := filepath.Join(o.WindowsHome, ".gemini", "config", filepath.FromSlash(tc.path))
			put(t, target, []byte(tc.body))
			_, err := Install(o)
			if err == nil || string(read(t, target)) != tc.body {
				t.Fatalf("custom Windows profile changed: %v", err)
			}
			for _, target := range []string{filepath.Join(o.Home, ".gemini"), filepath.Join(o.Home, ".local"), filepath.Join(o.WindowsHome, ".agents")} {
				if _, err := os.Stat(target); !os.IsNotExist(err) {
					t.Fatalf("preflight wrote %s: %v", target, err)
				}
			}
		})
	}
}
