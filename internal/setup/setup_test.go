package setup

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"developeragent/skills"
	"github.com/pelletier/go-toml/v2"
)

func fixture(t *testing.T) Options {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	executable := filepath.Join(t.TempDir(), "engineer")
	if err = os.WriteFile(executable, []byte("test executable v1"), 0700); err != nil {
		t.Fatal(err)
	}
	return Options{Home: home, Executable: executable, ClaudePath: "/test path/claude"}
}

func put(t *testing.T, path string, body []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, body, 0600); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestInstallSkillsAndMCPPreservesUserConfig(t *testing.T) {
	options := fixture(t)
	configPath := filepath.Join(options.Home, ".codex", "config.toml")
	original := []byte("# Personal preference\nmodel = \"my-model\"\n\n[mcp_servers.other]\ncommand = \"other-tool\"\nargs = [\"--existing\"]\n")
	put(t, configPath, original)
	result, err := Install(options)
	if err != nil {
		t.Fatal(err)
	}
	config := read(t, configPath)
	if !bytes.HasPrefix(config, original) {
		t.Fatal("existing configuration was changed")
	}
	var decoded map[string]any
	if err = toml.Unmarshal(config, &decoded); err != nil {
		t.Fatal(err)
	}
	server := decoded["mcp_servers"].(map[string]any)[ServerName].(map[string]any)
	if server["command"] != result.Executable {
		t.Fatalf("bad MCP command: %v", server)
	}
	if !strings.Contains(string(config), options.ClaudePath) || !strings.Contains(string(config), result.DataDir) {
		t.Fatal("MCP config omits explicit installed paths")
	}
	for _, source := range []string{"SKILL.md", "references/review-template.md"} {
		expected, err := skills.FS.ReadFile("requirements-review/" + source)
		if err != nil {
			t.Fatal(err)
		}
		for _, dir := range []string{result.CodexSkill, result.ClaudeSkill} {
			if !bytes.Equal(read(t, filepath.Join(dir, source)), expected) {
				t.Fatalf("installed skill differs from canonical: %s", dir)
			}
		}
	}
	if len(read(t, filepath.Join(result.CoordinatorSkill, "SKILL.md"))) == 0 {
		t.Fatal("coordinator skill not installed")
	}
	for _, dir := range []string{result.PlanCodexSkill, result.PlanClaudeSkill} {
		for _, source := range []string{"SKILL.md", "references/review-template.md"} {
			expected, err := skills.FS.ReadFile("plan-review/" + source)
			if err != nil || !bytes.Equal(read(t, filepath.Join(dir, source)), expected) {
				t.Fatalf("installed plan rubric differs from canonical: %s/%s: %v", dir, source, err)
			}
		}
	}
	if len(read(t, filepath.Join(result.PlanCoordinatorSkill, "references", "plan-template.md"))) == 0 {
		t.Fatal("planning coordinator template not installed")
	}
	for _, dir := range []string{result.CodeCodexSkill, result.CodeClaudeSkill} {
		for _, source := range []string{"SKILL.md", "references/review-template.md"} {
			expected, err := skills.FS.ReadFile("code-review/" + source)
			if err != nil || !bytes.Equal(read(t, filepath.Join(dir, source)), expected) {
				t.Fatalf("installed code rubric differs from canonical: %s/%s: %v", dir, source, err)
			}
		}
	}
	if len(read(t, filepath.Join(result.ImplementationCoordinatorSkill, "references", "handoff-template.md"))) == 0 {
		t.Fatal("implementation coordinator template not installed")
	}
	for name, dir := range map[string]string{
		"ask-claude":           result.AskClaudeSkill,
		"engineering-workflow": result.WorkflowCoordinatorSkill,
	} {
		expected, err := skills.FS.ReadFile(name + "/SKILL.md")
		installed := filepath.Join(dir, "SKILL.md")
		if err != nil || dir != filepath.Join(options.Home, ".agents", "skills", name) ||
			!bytes.Equal(read(t, installed), expected) || result.SkillHashes[installed] != hash(expected) {
			t.Fatalf("installed skill differs from canonical: %s: %v", name, err)
		}
	}
	info, err := os.Stat(result.Executable)
	if err != nil || info.Mode().Perm() != 0700 {
		t.Fatal("installed executable permissions", info, err)
	}
	again, err := Install(options)
	if err != nil || len(again.Changed) != 0 || !bytes.Equal(config, read(t, configPath)) {
		t.Fatalf("setup was not idempotent: %+v %v", again, err)
	}
}

func TestWindowsCodexUsesWSLServerAndPreservesBothProfiles(t *testing.T) {
	options := fixture(t)
	options.WindowsHome = t.TempDir()
	options.WSLDistribution, options.WSLUser = "Ubuntu-24.04", "reviewer"
	config := filepath.Join(options.WindowsHome, ".codex", "config.toml")
	original := []byte("# desktop\r\nmodel = \"existing\"\r\n")
	put(t, config, original)
	result, err := Install(options)
	if err != nil {
		t.Fatal(err)
	}
	if result.CodexConfig != config || !bytes.HasPrefix(read(t, config), original) {
		t.Fatal("existing Windows configuration was not preserved")
	}
	var parsed struct {
		Servers map[string]struct {
			Command string
			Args    []string
		} `toml:"mcp_servers"`
	}
	if err := toml.Unmarshal(read(t, config), &parsed); err != nil {
		t.Fatal(err)
	}
	server := parsed.Servers[ServerName]
	want := []string{"--distribution", "Ubuntu-24.04", "--user", "reviewer", "--cd", "/", "--exec", result.Executable, "mcp", "--data", result.DataDir, "--claude", options.ClaudePath}
	if server.Command != "wsl.exe" || !slices.Equal(server.Args, want) {
		t.Fatalf("incorrect WSL launch: %+v", server)
	}
	for _, skill := range []string{"requirements-review", "engineering-requirements", "plan-review", "engineering-plan", "code-review", "engineering-implementation", "ask-claude", "engineering-workflow"} {
		if _, err := os.Stat(filepath.Join(options.WindowsHome, ".agents", "skills", skill, "SKILL.md")); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(filepath.Join(options.Home, ".claude", "skills", "code-review", "SKILL.md")); err != nil {
		t.Fatal(err)
	}
	native := options
	native.WindowsHome = ""
	if _, err := Install(native); err != nil {
		t.Fatal(err)
	}
	again, err := Install(options)
	if err != nil || len(again.Changed) != 0 {
		t.Fatalf("desktop reinstall changed files: %v, %v", again.Changed, err)
	}
}

func TestInstallRejectsAllConflictsBeforeWriting(t *testing.T) {
	for _, tc := range []struct {
		name    string
		prepare func(*testing.T, Options) string
	}{
		{"existing skill", func(t *testing.T, o Options) string {
			p := filepath.Join(o.Home, ".claude", "skills", "requirements-review", "SKILL.md")
			put(t, p, []byte("my custom skill"))
			return p
		}},
		{"additional skill file", func(t *testing.T, o Options) string {
			p := filepath.Join(o.Home, ".agents", "skills", "requirements-review", "custom.md")
			put(t, p, []byte("my reference"))
			return p
		}},
		{"custom plan reviewer", func(t *testing.T, o Options) string {
			p := filepath.Join(o.Home, ".claude", "skills", "plan-review", "SKILL.md")
			put(t, p, []byte("my custom plan reviewer"))
			return p
		}},
		{"additional planning coordinator file", func(t *testing.T, o Options) string {
			p := filepath.Join(o.Home, ".agents", "skills", "engineering-plan", "custom.md")
			put(t, p, []byte("my planning reference"))
			return p
		}},
		{"custom code reviewer", func(t *testing.T, o Options) string {
			p := filepath.Join(o.Home, ".claude", "skills", "code-review", "SKILL.md")
			put(t, p, []byte("my custom code reviewer"))
			return p
		}},
		{"custom implementation coordinator", func(t *testing.T, o Options) string {
			p := filepath.Join(o.Home, ".agents", "skills", "engineering-implementation", "SKILL.md")
			put(t, p, []byte("my custom implementation coordinator"))
			return p
		}},
		{"custom consultation coordinator", func(t *testing.T, o Options) string {
			p := filepath.Join(o.Home, ".agents", "skills", "ask-claude", "SKILL.md")
			put(t, p, []byte("my custom consultation coordinator"))
			return p
		}},
		{"custom workflow coordinator", func(t *testing.T, o Options) string {
			p := filepath.Join(o.Home, ".agents", "skills", "engineering-workflow", "SKILL.md")
			put(t, p, []byte("my custom workflow coordinator"))
			return p
		}},
		{"unowned binary", func(t *testing.T, o Options) string {
			p := filepath.Join(o.Home, ".local", "share", "developeragent", "bin", "engineer")
			put(t, p, []byte("different program"))
			return p
		}},
		{"existing server", func(t *testing.T, o Options) string {
			p := filepath.Join(o.Home, ".codex", "config.toml")
			put(t, p, []byte("[mcp_servers.\"developeragent_requirements\"]\ncommand='custom'\n"))
			return p
		}},
		{"invalid config", func(t *testing.T, o Options) string {
			p := filepath.Join(o.Home, ".codex", "config.toml")
			put(t, p, []byte("invalid = ["))
			return p
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			options := fixture(t)
			path := tc.prepare(t, options)
			original := read(t, path)
			_, err := Install(options)
			if err == nil {
				t.Fatal("conflicting setup succeeded")
			}
			if !bytes.Equal(read(t, path), original) {
				t.Fatal("conflicting content changed")
			}
			if _, err = os.Stat(filepath.Join(options.Home, ".agents", "skills", "engineering-requirements")); !os.IsNotExist(err) {
				t.Fatal("setup changed other destinations despite conflict")
			}
		})
	}
}

func TestUpgradeRequirementsOnlyInstallationAddsPlanningWithoutChangingEvidence(t *testing.T) {
	options := fixture(t)
	result, err := Install(options)
	if err != nil {
		t.Fatal(err)
	}
	// Reconstruct a version-one requirements-only manifest and destinations.
	// This is the existing deployed layout, not a new installation path.
	manifestPath := filepath.Join(options.Home, ".local", "share", "developeragent", "installation.json")
	var previous manifest
	if err = json.Unmarshal(read(t, manifestPath), &previous); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{result.PlanCodexSkill, result.PlanClaudeSkill, result.PlanCoordinatorSkill, result.CodeCodexSkill, result.CodeClaudeSkill, result.ImplementationCoordinatorSkill, result.AskClaudeSkill, result.WorkflowCoordinatorSkill} {
		for path := range previous.Files {
			if strings.HasPrefix(path, dir+string(filepath.Separator)) {
				delete(previous.Files, path)
			}
		}
		if err = os.RemoveAll(dir); err != nil {
			t.Fatal(err)
		}
	}
	body, err := json.Marshal(previous)
	if err != nil {
		t.Fatal(err)
	}
	put(t, manifestPath, body)
	config := read(t, result.CodexConfig)
	canonical := read(t, filepath.Join(result.CodexSkill, "SKILL.md"))
	evidencePath := filepath.Join(result.DataDir, "saved-evidence.md")
	put(t, evidencePath, []byte("existing requirements evidence"))
	upgraded, err := Install(options)
	if err != nil {
		t.Fatal(err)
	}
	if len(upgraded.Changed) == 0 || !bytes.Equal(config, read(t, result.CodexConfig)) || !bytes.Equal(canonical, read(t, filepath.Join(result.CodexSkill, "SKILL.md"))) || string(read(t, evidencePath)) != "existing requirements evidence" {
		t.Fatal("requirements-only upgrade changed an existing contract or evidence")
	}
	for _, dir := range []string{result.PlanCodexSkill, result.PlanClaudeSkill, result.PlanCoordinatorSkill} {
		if len(read(t, filepath.Join(dir, "SKILL.md"))) == 0 {
			t.Fatal("upgrade omitted planning skill", dir)
		}
	}
	if again, err := Install(options); err != nil || len(again.Changed) != 0 {
		t.Fatal("planning upgrade was not idempotent", again, err)
	}
}

func TestUpgradeRecentInstallationsPreservesSkillsAndEvidence(t *testing.T) {
	t.Run("planning", func(t *testing.T) { testUpgradeRecentInstallation(t, true) })
	t.Run("implementation", func(t *testing.T) { testUpgradeRecentInstallation(t, false) })
}

func testUpgradeRecentInstallation(t *testing.T, beforeImplementation bool) {
	t.Helper()
	options := fixture(t)
	result, err := Install(options)
	if err != nil {
		t.Fatal(err)
	}
	manifestPath := filepath.Join(options.Home, ".local", "share", "developeragent", "installation.json")
	var previous manifest
	if err = json.Unmarshal(read(t, manifestPath), &previous); err != nil {
		t.Fatal(err)
	}
	newDirs := []string{result.AskClaudeSkill, result.WorkflowCoordinatorSkill}
	if beforeImplementation {
		newDirs = append(newDirs, result.CodeCodexSkill, result.CodeClaudeSkill, result.ImplementationCoordinatorSkill)
	}
	for _, dir := range newDirs {
		for path := range previous.Files {
			if strings.HasPrefix(path, dir+string(filepath.Separator)) {
				delete(previous.Files, path)
			}
		}
		if err = os.RemoveAll(dir); err != nil {
			t.Fatal(err)
		}
	}
	body, err := json.Marshal(previous)
	if err != nil {
		t.Fatal(err)
	}
	put(t, manifestPath, body)
	preserved := map[string][]byte{}
	for path := range previous.Files {
		preserved[path] = read(t, path)
	}
	preserved[result.CodexConfig] = read(t, result.CodexConfig)
	savedPaths := []string{filepath.Join(result.DataDir, "requirements.db"), filepath.Join(result.DataDir, "planning", "planning.db"), filepath.Join(result.DataDir, "planning", "artifacts", "saved.md")}
	if !beforeImplementation {
		savedPaths = append(savedPaths, filepath.Join(result.DataDir, "implementation", "implementations.db"))
	}
	for _, path := range savedPaths {
		put(t, path, []byte("prior durable evidence"))
		preserved[path] = read(t, path)
	}
	upgraded, err := Install(options)
	if err != nil || len(upgraded.Changed) == 0 {
		t.Fatal("existing installation was not upgraded", upgraded, err)
	}
	for path, before := range preserved {
		if !bytes.Equal(before, read(t, path)) {
			t.Fatal("upgrade changed prior content", path)
		}
	}
	for _, dir := range newDirs {
		if len(read(t, filepath.Join(dir, "SKILL.md"))) == 0 {
			t.Fatal("upgrade omitted new skill", dir)
		}
	}
	if again, err := Install(options); err != nil || len(again.Changed) != 0 {
		t.Fatal("implementation upgrade was not idempotent", again, err)
	}
}

func TestInstallManagedUpgradeAndUserEdits(t *testing.T) {
	options := fixture(t)
	result, err := Install(options)
	if err != nil {
		t.Fatal(err)
	}
	put(t, options.Executable, []byte("test executable v2"))
	if _, err = Install(options); err != nil {
		t.Fatal(err)
	}
	if string(read(t, result.Executable)) != "test executable v2" {
		t.Fatal("managed executable was not upgraded")
	}
	put(t, result.Executable, []byte("locally customized executable"))
	if _, err = Install(options); err == nil {
		t.Fatal("modified managed binary was overwritten")
	}
	if string(read(t, result.Executable)) != "locally customized executable" {
		t.Fatal("user changes were lost")
	}
}

func TestInstallRepairsExecutablePermissions(t *testing.T) {
	options := fixture(t)
	result, err := Install(options)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(result.Executable, 0600); err != nil {
		t.Fatal(err)
	}
	repaired, err := Install(options)
	if err != nil {
		t.Fatal(err)
	}
	if len(repaired.Changed) != 1 || repaired.Changed[0] != result.Executable {
		t.Fatalf("unexpected permission repair: %v", repaired.Changed)
	}
	info, err := os.Stat(result.Executable)
	if err != nil || info.Mode().Perm() != 0700 {
		t.Fatal("installed binary is not executable after repair", info, err)
	}
	again, err := Install(options)
	if err != nil || len(again.Changed) != 0 {
		t.Fatal("permission repair was not idempotent", again, err)
	}
}

func TestInstallPreservesUnrelatedConfigEditsOnUpgrade(t *testing.T) {
	options := fixture(t)
	result, err := Install(options)
	if err != nil {
		t.Fatal(err)
	}
	before := read(t, result.CodexConfig)
	put(t, result.CodexConfig, append(before, []byte("\n[mcp_servers.new_server]\ncommand = 'new-command'\n")...))
	options.ClaudePath = "/new/claude"
	if _, err = Install(options); err != nil {
		t.Fatal(err)
	}
	after := string(read(t, result.CodexConfig))
	if !strings.Contains(after, "[mcp_servers.new_server]\ncommand = 'new-command'") || !strings.Contains(after, "/new/claude") {
		t.Fatal("configuration update lost unrelated content", after)
	}
	put(t, result.CodexConfig, []byte(strings.Replace(after, "startup_timeout_sec = 20", "startup_timeout_sec = 30", 1)))
	if _, err = Install(options); err == nil {
		t.Fatal("customized managed MCP block was overwritten")
	}
}

func TestWindowsConfigUpgradePreservesCRLF(t *testing.T) {
	options := fixture(t)
	options.WindowsHome = t.TempDir()
	options.WSLDistribution, options.WSLUser = "Ubuntu", "reviewer"
	result, err := Install(options)
	if err != nil {
		t.Fatal(err)
	}
	// A Windows editor saves the managed block and unrelated settings with CRLF.
	prefix := "# desktop preferences\r\nmodel = 'existing'\r\n\r\n"
	suffix := "\r\n[mcp_servers.other]\r\ncommand = 'other-tool'\r\n"
	current := prefix + strings.ReplaceAll(string(read(t, result.CodexConfig)), "\n", "\r\n") + suffix
	put(t, result.CodexConfig, []byte(current))
	again, err := Install(options)
	if err != nil || len(again.Changed) != 0 {
		t.Fatalf("CRLF-only edit caused a conflict or rewrite: %v, %v", again.Changed, err)
	}

	oldPath := options.ClaudePath
	options.ClaudePath = "/upgraded/claude"
	if _, err := Install(options); err != nil {
		t.Fatal(err)
	}
	want := strings.Replace(current, oldPath, options.ClaudePath, 1)
	if string(read(t, result.CodexConfig)) != want {
		t.Fatal("upgrade changed existing formatting or unrelated settings")
	}
	custom := strings.Replace(want, "startup_timeout_sec = 20", "startup_timeout_sec = 30", 1)
	put(t, result.CodexConfig, []byte(custom))
	if _, err := Install(options); err == nil || string(read(t, result.CodexConfig)) != custom {
		t.Fatal("setup failed to protect a customized CRLF block")
	}
}

func TestInstallRejectsSymlinkDestinations(t *testing.T) {
	options := fixture(t)
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(options.Home, ".agents")); err != nil {
		t.Fatal(err)
	}
	if _, err := Install(options); err == nil {
		t.Fatal("followed symlink outside the installation root")
	}
	entries, err := os.ReadDir(outside)
	if err != nil || len(entries) != 0 {
		t.Fatal("wrote through symlink", entries, err)
	}
}

func TestInstallCustomCodexHomeAndQuotedPaths(t *testing.T) {
	options := fixture(t)
	options.CodexHome = filepath.Join(options.Home, "custom codex 'profile'")
	options.ClaudePath = "/a path/with\"quotes/claude"
	result, err := Install(options)
	if err != nil {
		t.Fatal(err)
	}
	if result.CodexConfig != filepath.Join(options.CodexHome, "config.toml") {
		t.Fatal("ignored custom Codex home")
	}
	var parsed map[string]any
	if err = toml.Unmarshal(read(t, result.CodexConfig), &parsed); err != nil {
		t.Fatal(err)
	}
	args := parsed["mcp_servers"].(map[string]any)[ServerName].(map[string]any)["args"].([]any)
	if args[len(args)-1] != options.ClaudePath {
		t.Fatalf("path escaped incorrectly: %#v", args)
	}
}
