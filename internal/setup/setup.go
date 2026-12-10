// Package setup installs the local Codex engineering workflow for the current user.
// It never edits projects or overwrites unrelated user customizations.
package setup

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"developeragent/skills"
	"github.com/pelletier/go-toml/v2"
)

const ServerName = "developeragent_requirements"
const beginMarker = "# BEGIN developeragent requirements integration (managed by engineer setup)"
const endMarker = "# END developeragent requirements integration"

type Options struct {
	Home        string
	CodexHome   string
	Executable  string
	ClaudePath  string
	Antigravity bool
	// WindowsHome is the mounted Windows profile when the Codex client runs
	// on Windows and the server and Claude run in the specified WSL distro.
	WindowsHome, WSLDistribution, WSLUser string
}

type Result struct {
	Executable                     string            `json:"executable"`
	DataDir                        string            `json:"data_dir"`
	CodexConfig                    string            `json:"codex_config"`
	CodexSkill                     string            `json:"codex_skill"`
	ClaudeSkill                    string            `json:"claude_skill"`
	CoordinatorSkill               string            `json:"coordinator_skill"`
	PlanCodexSkill                 string            `json:"plan_codex_skill"`
	PlanClaudeSkill                string            `json:"plan_claude_skill"`
	PlanCoordinatorSkill           string            `json:"plan_coordinator_skill"`
	CodeCodexSkill                 string            `json:"code_codex_skill"`
	CodeClaudeSkill                string            `json:"code_claude_skill"`
	ImplementationCoordinatorSkill string            `json:"implementation_coordinator_skill"`
	AskClaudeSkill                 string            `json:"ask_claude_skill"`
	WorkflowCoordinatorSkill       string            `json:"workflow_coordinator_skill"`
	AntigravityConfigs             []string          `json:"antigravity_configs,omitempty"`
	AntigravitySkillDirs           []string          `json:"antigravity_skill_dirs,omitempty"`
	SkillHashes                    map[string]string `json:"skill_hashes"`
	Changed                        []string          `json:"changed"`
	NextAction                     string            `json:"next_action"`
}

type manifest struct {
	Version            int               `json:"version"`
	Files              map[string]string `json:"files"`
	BlockHash          string            `json:"config_block_hash"`
	WindowsBlockHash   string            `json:"windows_config_block_hash,omitempty"`
	AntigravityServers map[string]string `json:"antigravity_server_hashes,omitempty"`
}

type installationFile struct {
	path string
	body []byte
	mode fs.FileMode
}

// Install performs a complete conflict preflight before changing files. Existing
// identical content is accepted; only unchanged previously managed files may be
// upgraded. All file replacements are atomic and private to the user.
func Install(options Options) (Result, error) {
	var result Result
	home, err := resolveHome(options.Home)
	if err != nil {
		return result, err
	}
	codexHome := options.CodexHome
	clientHome := home
	if options.WindowsHome != "" {
		if !filepath.IsAbs(options.WindowsHome) || options.WSLDistribution == "" || options.WSLUser == "" {
			return result, errors.New("Windows setup requires an absolute mounted profile path, WSL distribution and Linux user")
		}
		clientHome, err = resolveHome(options.WindowsHome)
		if err != nil {
			return result, fmt.Errorf("Windows profile: %w", err)
		}
	}
	if codexHome == "" && options.Home == "" && options.WindowsHome == "" {
		codexHome = os.Getenv("CODEX_HOME")
	}
	if codexHome == "" {
		codexHome = filepath.Join(clientHome, ".codex")
	}
	codexHome, err = filepath.Abs(codexHome)
	if err != nil {
		return result, err
	}
	if evaluated, e := filepath.EvalSymlinks(codexHome); e == nil {
		codexHome = evaluated
	} else if !os.IsNotExist(e) {
		return result, e
	}
	base := filepath.Join(home, ".local", "share", "developeragent")
	result.Executable = filepath.Join(base, "bin", "engineer")
	result.DataDir = filepath.Join(base, "requirements")
	result.CodexConfig = filepath.Join(codexHome, "config.toml")
	result.CodexSkill = filepath.Join(clientHome, ".agents", "skills", "requirements-review")
	result.ClaudeSkill = filepath.Join(home, ".claude", "skills", "requirements-review")
	result.CoordinatorSkill = filepath.Join(clientHome, ".agents", "skills", "engineering-requirements")
	result.PlanCodexSkill = filepath.Join(clientHome, ".agents", "skills", "plan-review")
	result.PlanClaudeSkill = filepath.Join(home, ".claude", "skills", "plan-review")
	result.PlanCoordinatorSkill = filepath.Join(clientHome, ".agents", "skills", "engineering-plan")
	result.CodeCodexSkill = filepath.Join(clientHome, ".agents", "skills", "code-review")
	result.CodeClaudeSkill = filepath.Join(home, ".claude", "skills", "code-review")
	result.ImplementationCoordinatorSkill = filepath.Join(clientHome, ".agents", "skills", "engineering-implementation")
	result.AskClaudeSkill = filepath.Join(clientHome, ".agents", "skills", "ask-claude")
	result.WorkflowCoordinatorSkill = filepath.Join(clientHome, ".agents", "skills", "engineering-workflow")
	result.SkillHashes = map[string]string{}
	result.Changed = []string{}
	result.NextAction = "Use $engineering-workflow in Codex with a pasted ticket or a request to resume saved work. Use $ask-claude for a separate second opinion. If the MCP tools are not visible, reopen the Codex conversation or app. The individual stage skills remain available."
	executable := options.Executable
	if executable == "" {
		executable, err = os.Executable()
		if err != nil {
			return result, err
		}
	}
	binary, err := os.ReadFile(executable)
	if err != nil {
		return result, fmt.Errorf("read engineer executable: %w", err)
	}
	if len(binary) == 0 {
		return result, errors.New("engineer executable is empty")
	}
	files := []installationFile{{result.Executable, binary, 0700}}
	addSkill := func(name, destination string, readFile func(string) ([]byte, error)) error {
		contents, err := skillFiles(name, destination, readFile)
		if err != nil {
			return err
		}
		if err = checkSkillDirectory(destination, contents); err != nil {
			return err
		}
		for _, file := range contents {
			files = append(files, file)
			result.SkillHashes[file.path] = hash(file.body)
		}
		return nil
	}
	for _, item := range []struct{ source, destination string }{
		{"requirements-review", result.CodexSkill},
		{"requirements-review", result.ClaudeSkill},
		{"engineering-requirements", result.CoordinatorSkill},
		{"plan-review", result.PlanCodexSkill},
		{"plan-review", result.PlanClaudeSkill},
		{"engineering-plan", result.PlanCoordinatorSkill},
		{"code-review", result.CodeCodexSkill},
		{"code-review", result.CodeClaudeSkill},
		{"engineering-implementation", result.ImplementationCoordinatorSkill},
		{"ask-claude", result.AskClaudeSkill},
		{"engineering-workflow", result.WorkflowCoordinatorSkill},
	} {
		if err := addSkill(item.source, item.destination, skills.FS.ReadFile); err != nil {
			return result, err
		}
	}
	if options.Antigravity {
		profiles := []string{home}
		if clientHome != home {
			profiles = append(profiles, clientHome)
		}
		entries, err := fs.Glob(skills.FS, "*/SKILL.md")
		if err != nil {
			return result, err
		}
		for _, profile := range profiles {
			root := filepath.Join(profile, ".gemini", "config")
			result.AntigravityConfigs = append(result.AntigravityConfigs, filepath.Join(root, "mcp_config.json"))
			dir := filepath.Join(root, "skills")
			result.AntigravitySkillDirs = append(result.AntigravitySkillDirs, dir)
			for _, entry := range entries {
				name := strings.TrimSuffix(entry, "/SKILL.md")
				if err := addSkill(name, filepath.Join(dir, name), skills.AntigravityFile); err != nil {
					return result, err
				}
			}
		}
		result.NextAction += " Open a new Antigravity session and use /engineering-workflow to start or resume work."
	}
	manifestPath := filepath.Join(base, "installation.json")
	paths := append([]string{manifestPath, result.CodexConfig}, result.AntigravityConfigs...)
	for _, path := range appendPaths(files, paths...) {
		boundary := home
		if path == result.CodexConfig {
			boundary = codexHome
		} else if strings.HasPrefix(path, clientHome+string(filepath.Separator)) {
			boundary = clientHome
		}
		if err = noSymlinkBelow(boundary, path); err != nil {
			return result, err
		}
	}
	previous := manifest{Files: map[string]string{}}
	if body, e := os.ReadFile(manifestPath); e == nil {
		if len(body) > 1<<20 || json.Unmarshal(body, &previous) != nil || previous.Version != 1 {
			return result, errors.New("installation manifest is invalid; existing installation was not changed")
		}
	} else if !os.IsNotExist(e) {
		return result, e
	}
	for _, file := range files {
		if err = checkManagedFile(file, previous.Files[file.path]); err != nil {
			return result, err
		}
	}
	config, err := readOptional(result.CodexConfig)
	if err != nil {
		return result, err
	}
	block := configBlock(result, options)
	oldHash := previous.BlockHash
	if options.WindowsHome != "" {
		oldHash = previous.WindowsBlockHash
	}
	updatedConfig, err := mergeConfig(config, block, oldHash)
	if err != nil {
		return result, err
	}
	next := previous
	next.Version = 1
	if next.Files == nil {
		next.Files = map[string]string{}
	}
	if options.WindowsHome != "" {
		next.WindowsBlockHash = hash(block)
	} else {
		next.BlockHash = hash(block)
	}
	for _, file := range files {
		next.Files[file.path] = hash(file.body)
	}
	for i, path := range result.AntigravityConfigs {
		// The first profile is always native. A second profile runs the same
		// executable and opens the same records through the Windows WSL bridge.
		command, args := launchCommand(result, options, i != 0, "antigravity")
		body, serverHash, err := antigravityConfig(path, command, args, previous.AntigravityServers[path])
		if err != nil {
			return result, fmt.Errorf("Antigravity configuration %s: %w", path, err)
		}
		if next.AntigravityServers == nil {
			next.AntigravityServers = map[string]string{}
		}
		next.AntigravityServers[path] = serverHash
		files = append(files, installationFile{path, body, 0600})
	}
	manifestBody, err := json.MarshalIndent(next, "", "  ")
	if err != nil {
		return result, err
	}
	manifestBody = append(manifestBody, '\n')
	files = append(files, installationFile{result.CodexConfig, updatedConfig, 0600}, installationFile{manifestPath, manifestBody, 0600})
	for _, file := range files {
		windowsFile := options.WindowsHome != "" && strings.HasPrefix(file.path, clientHome+string(filepath.Separator))
		changed, e := writeIfChanged(file, windowsFile)
		if e != nil {
			return result, fmt.Errorf("install %s: %w", file.path, e)
		}
		if changed {
			result.Changed = append(result.Changed, file.path)
		}
	}
	return result, nil
}

func resolveHome(path string) (string, error) {
	if path == "" {
		var err error
		path, err = os.UserHomeDir()
		if err != nil {
			return "", err
		}
	}
	path, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(path)
}

func skillFiles(name, destination string, readFile func(string) ([]byte, error)) ([]installationFile, error) {
	var files []installationFile
	err := fs.WalkDir(skills.FS, name, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		body, err := readFile(path)
		if err != nil {
			return err
		}
		rel := strings.TrimPrefix(path, name+"/")
		files = append(files, installationFile{filepath.Join(destination, filepath.FromSlash(rel)), body, 0600})
		return nil
	})
	return files, err
}

func checkSkillDirectory(path string, files []installationFile) error {
	allowed := map[string]bool{}
	for _, file := range files {
		allowed[file.path] = true
	}
	err := filepath.WalkDir(path, func(p string, entry fs.DirEntry, err error) error {
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return err
		}
		if entry.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("skill conflict at %s: existing symlink was not replaced", p)
		}
		if !entry.IsDir() && !allowed[p] {
			return fmt.Errorf("skill conflict at %s: unrecognized existing file was not replaced", p)
		}
		return nil
	})
	return err
}

func noSymlinkBelow(root, path string) error {
	rel, err := filepath.Rel(root, path)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return fmt.Errorf("installation path escapes its root: %s", path)
	}
	current := root
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		current = filepath.Join(current, part)
		info, e := os.Lstat(current)
		if os.IsNotExist(e) {
			continue
		}
		if e != nil {
			return e
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("installation conflict at %s: symlink was not followed", current)
		}
		if current != path && !info.IsDir() {
			return fmt.Errorf("installation conflict at %s: expected a directory", current)
		}
	}
	return nil
}

func checkManagedFile(file installationFile, previousHash string) error {
	info, err := os.Lstat(file.path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("installation conflict at %s: existing path is not a regular file", file.path)
	}
	body, err := os.ReadFile(file.path)
	if err != nil {
		return err
	}
	if bytes.Equal(body, file.body) || previousHash != "" && hash(body) == previousHash {
		return nil
	}
	return fmt.Errorf("installation conflict at %s: existing content differs and was not overwritten", file.path)
}

func launchCommand(result Result, options Options, windows bool, host string) (string, []string) {
	args := []string{"mcp", "--data", result.DataDir}
	if host != "" {
		args = append(args, "--host", host)
	}
	if options.ClaudePath != "" {
		args = append(args, "--claude", options.ClaudePath)
	}
	command := result.Executable
	if windows {
		args = append([]string{"--distribution", options.WSLDistribution, "--user", options.WSLUser, "--cd", "/", "--exec", result.Executable}, args...)
		command = "wsl.exe"
	}
	return command, args
}

func configBlock(result Result, options Options) []byte {
	command, args := launchCommand(result, options, options.WindowsHome != "", "")
	quoted := make([]string, len(args))
	for i, arg := range args {
		quoted[i] = strconv.Quote(arg)
	}
	return []byte(beginMarker + "\n[mcp_servers." + ServerName + "]\ncommand = " + strconv.Quote(command) + "\nargs = [" + strings.Join(quoted, ", ") + "]\nstartup_timeout_sec = 20\ntool_timeout_sec = 90\n" + endMarker + "\n")
}

func mergeConfig(original, block []byte, previousHash string) ([]byte, error) {
	var parsed map[string]any
	if err := toml.Unmarshal(original, &parsed); err != nil {
		return nil, fmt.Errorf("existing Codex configuration is invalid; not changed: %w", err)
	}
	text := string(original)
	newline := "\n"
	renderedBlock := block
	if firstLine, _, found := strings.Cut(text, "\n"); found && strings.HasSuffix(firstLine, "\r") {
		newline = "\r\n"
		renderedBlock = bytes.ReplaceAll(block, []byte("\n"), []byte(newline))
	}
	begin, end := strings.Index(text, beginMarker), strings.Index(text, endMarker)
	if begin >= 0 || end >= 0 {
		if begin < 0 || end < begin || strings.Count(text, beginMarker) != 1 || strings.Count(text, endMarker) != 1 || begin > 0 && text[begin-1] != '\n' {
			return nil, errors.New("Codex MCP configuration has ambiguous managed markers; not changed")
		}
		end += len(endMarker)
		if strings.HasPrefix(text[end:], "\r\n") {
			end += 2
		} else if strings.HasPrefix(text[end:], "\n") {
			end++
		}
		// The manifest hashes the generated LF block regardless of the editor's line endings.
		current := bytes.ReplaceAll(original[begin:end], []byte("\r\n"), []byte("\n"))
		if bytes.Equal(current, block) {
			return original, nil
		}
		if previousHash == "" || hash(current) != previousHash {
			return nil, errors.New("Codex MCP configuration was customized; managed block was not overwritten")
		}
		out := append(append(append([]byte{}, original[:begin]...), renderedBlock...), original[end:]...)
		if err := validateConfig(out); err != nil {
			return nil, err
		}
		return out, nil
	}
	if servers, ok := parsed["mcp_servers"].(map[string]any); ok {
		if _, exists := servers[ServerName]; exists {
			return nil, fmt.Errorf("Codex MCP server %s already exists outside this installation; not changed", ServerName)
		}
	}
	out := append([]byte{}, original...)
	if len(out) > 0 && out[len(out)-1] != '\n' {
		out = append(out, newline...)
	}
	if len(out) > 0 {
		out = append(out, newline...)
	}
	out = append(out, renderedBlock...)
	return out, validateConfig(out)
}

func validateConfig(body []byte) error {
	var parsed map[string]any
	if err := toml.Unmarshal(body, &parsed); err != nil {
		return fmt.Errorf("generated Codex MCP configuration is invalid; not changed: %w", err)
	}
	return nil
}

func writeIfChanged(file installationFile, windowsACL bool) (bool, error) {
	if existing, err := os.ReadFile(file.path); err == nil && bytes.Equal(existing, file.body) {
		info, err := os.Stat(file.path)
		if err != nil {
			return false, err
		}
		if !windowsACL && info.Mode().Perm() != file.mode.Perm() {
			return true, os.Chmod(file.path, file.mode)
		}
		return false, nil
	}
	if err := os.MkdirAll(filepath.Dir(file.path), 0700); err != nil {
		return false, err
	}
	tmp, err := os.CreateTemp(filepath.Dir(file.path), ".engineer-install-*")
	if err != nil {
		return false, err
	}
	defer os.Remove(tmp.Name())
	if err = tmp.Chmod(file.mode); err == nil {
		_, err = tmp.Write(file.body)
	}
	if err == nil {
		err = tmp.Sync()
	}
	closeErr := tmp.Close()
	if err != nil {
		return false, err
	}
	if closeErr != nil {
		return false, closeErr
	}
	if err = os.Rename(tmp.Name(), file.path); err != nil {
		return false, err
	}
	return true, nil
}

func readOptional(path string) ([]byte, error) {
	body, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	return body, err
}

func appendPaths(files []installationFile, paths ...string) []string {
	for _, file := range files {
		paths = append(paths, file.path)
	}
	sort.Strings(paths)
	return paths
}

func hash(body []byte) string {
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])
}
