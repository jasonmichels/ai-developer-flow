// Package workspace owns isolated task worktrees and immutable review copies.
package workspace

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

const maxGitOutput = 16 << 20

var safeID = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,79}$`)
var commitID = regexp.MustCompile(`^[a-fA-F0-9]{40,64}$`)

type Manager struct{ Root string }

type Identity struct {
	Path    string `json:"path"`
	Base    string `json:"base"`
	BaseSHA string `json:"base_sha"`
	HeadSHA string `json:"head_sha"`
	Clean   bool   `json:"clean"`
}

type Worktree struct {
	Path       string `json:"path"`
	Branch     string `json:"branch"`
	BaseSHA    string `json:"base_sha"`
	Repository string `json:"repository"`
}

type Snapshot struct {
	Path         string   `json:"path"`
	Diff         string   `json:"diff"`
	Files        []string `json:"files"`
	ChangedFiles []string `json:"changed_files"`
	Hash         string   `json:"hash"`
	BaseSHA      string   `json:"base_sha"`
	Skipped      []string `json:"skipped,omitempty"`
}

func New(root string) *Manager { return &Manager{Root: root} }

// Inspect never stashes, resets, or changes the user's checkout.
func (m *Manager) Inspect(ctx context.Context, repo, base string) (Identity, error) {
	var id Identity
	p, err := filepath.Abs(repo)
	if err != nil {
		return id, err
	}
	p, err = filepath.EvalSymlinks(p)
	if err != nil {
		return id, err
	}
	root, err := git(ctx, p, "rev-parse", "--show-toplevel")
	if err != nil {
		return id, fmt.Errorf("repository: %w", err)
	}
	id.Path = strings.TrimSpace(root)
	if base == "" {
		base = "HEAD"
	}
	if strings.HasPrefix(base, "-") || strings.ContainsAny(base, "\x00\r\n") {
		return id, errors.New("invalid base reference")
	}
	id.Base = base
	out, err := git(ctx, id.Path, "rev-parse", "--verify", "--end-of-options", base+"^{commit}")
	if err != nil {
		return id, fmt.Errorf("base reference: %w", err)
	}
	id.BaseSHA = strings.TrimSpace(out)
	out, err = git(ctx, id.Path, "rev-parse", "HEAD")
	if err != nil {
		return id, err
	}
	id.HeadSHA = strings.TrimSpace(out)
	out, err = git(ctx, id.Path, "status", "--porcelain=v1", "-z", "--untracked-files=all")
	if err != nil {
		return id, err
	}
	id.Clean = out == ""
	return id, nil
}

// Create refuses a dirty original checkout and creates one branch per task.
func (m *Manager) Create(ctx context.Context, repo, base, taskID string) (Worktree, error) {
	var wt Worktree
	if !safeID.MatchString(taskID) {
		return wt, errors.New("invalid task identifier")
	}
	release, err := m.Acquire(ctx, repo)
	if err != nil {
		return wt, err
	}
	defer release()
	id, err := m.Inspect(ctx, repo, base)
	if err != nil {
		return wt, err
	}
	if !id.Clean {
		return wt, errors.New("repository has uncommitted or untracked work; leave it intact and commit it before creating a task worktree")
	}
	root, err := filepath.Abs(filepath.Join(m.Root, "worktrees"))
	if err != nil {
		return wt, err
	}
	if err = os.MkdirAll(root, 0700); err != nil {
		return wt, err
	}
	wt = Worktree{Path: filepath.Join(root, taskID), Branch: "engineering/" + taskID, BaseSHA: id.BaseSHA, Repository: id.Path}
	if _, err = os.Lstat(wt.Path); err == nil {
		return Worktree{}, errors.New("task worktree already exists")
	} else if !os.IsNotExist(err) {
		return Worktree{}, err
	}
	_, err = git(ctx, id.Path, "worktree", "add", "-b", wt.Branch, wt.Path, wt.BaseSHA)
	if err != nil {
		return Worktree{}, fmt.Errorf("create worktree: %w", err)
	}
	return wt, nil
}

func (m *Manager) CheckStale(ctx context.Context, repo, base, expectedSHA string) (bool, error) {
	id, err := m.Inspect(ctx, repo, base)
	if err != nil {
		return false, err
	}
	return id.BaseSHA != expectedSHA, nil
}

// Diff includes tracked changes since base and untracked, non-ignored files.
// Git's external diff/textconv drivers and hooks are disabled.
func (m *Manager) Diff(ctx context.Context, path, baseSHA string) (string, error) {
	if !commitID.MatchString(baseSHA) {
		return "", errors.New("a captured base commit SHA is required")
	}
	changed, err := changedFiles(ctx, path, baseSHA)
	if err != nil {
		return "", err
	}
	for _, f := range changed {
		if sensitivePath(f) || runtimeConfig(f) {
			return "", fmt.Errorf("changed sensitive or agent-configuration path %q requires human handling; content was not captured", f)
		}
	}
	diff, err := git(ctx, path, "diff", "--binary", "--no-ext-diff", "--no-textconv", baseSHA, "--")
	if err != nil {
		return "", err
	}
	files, err := git(ctx, path, "ls-files", "-z", "--others", "--exclude-standard")
	if err != nil {
		return "", err
	}
	for _, f := range nulList(files) {
		p, err := safeFile(path, f)
		if err != nil {
			return "", err
		}
		_, err = os.Lstat(p)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return "", err
		}
		out, err := git(ctx, path, "diff", "--no-index", "--binary", "--no-ext-diff", "--no-textconv", "--", "/dev/null", f)
		var ee *exec.ExitError
		if err != nil && !(errors.As(err, &ee) && ee.ExitCode() == 1) {
			return "", err
		}
		diff += out
		if len(diff) > maxGitOutput {
			return "", errors.New("diff exceeds 16 MiB; narrow the task")
		}
	}
	return diff, nil
}

// Snapshot copies current tracked and untracked (non-ignored) regular files.
// It excludes agent runtime configuration and git metadata. Symlinks are
// rejected rather than followed; permissions are defense in depth, not the
// security boundary. The runner must also apply its OS sandbox.
func (m *Manager) Snapshot(ctx context.Context, path, baseSHA string) (Snapshot, error) {
	var s Snapshot
	root, err := filepath.Abs(path)
	if err != nil {
		return s, err
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return s, err
	}
	release, err := m.Acquire(ctx, root)
	if err != nil {
		return s, err
	}
	defer release()
	diff, err := m.Diff(ctx, root, baseSHA)
	if err != nil {
		return s, err
	}
	out, err := git(ctx, root, "ls-files", "-z", "--cached", "--others", "--exclude-standard")
	if err != nil {
		return s, err
	}
	parent, err := filepath.Abs(filepath.Join(m.Root, "snapshots"))
	if err != nil {
		return s, err
	}
	if err = os.MkdirAll(parent, 0700); err != nil {
		return s, err
	}
	dest, err := os.MkdirTemp(parent, "review-")
	if err != nil {
		return s, err
	}
	complete := false
	defer func() {
		if !complete {
			_ = removeSnapshot(dest)
		}
	}()
	s = Snapshot{Path: dest, Diff: diff, BaseSHA: baseSHA}
	s.ChangedFiles, err = changedFiles(ctx, root, baseSHA)
	if err != nil {
		return Snapshot{}, err
	}
	h := sha256.New()
	rootHandle, err := os.OpenRoot(root)
	if err != nil {
		return Snapshot{}, err
	}
	defer rootHandle.Close()
	files := nulList(out)
	sort.Strings(files)
	seen := map[string]bool{}
	var total int64
	for _, f := range files {
		if err := ctx.Err(); err != nil {
			return Snapshot{}, err
		}
		if seen[f] {
			continue
		}
		seen[f] = true
		if runtimeConfig(f) || sensitivePath(f) {
			s.Skipped = append(s.Skipped, f)
			continue
		}
		p, err := safeFile(root, f)
		if err != nil {
			return Snapshot{}, err
		}
		info, err := os.Lstat(p)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return Snapshot{}, err
		}
		if !info.Mode().IsRegular() {
			return Snapshot{}, fmt.Errorf("snapshot rejects non-regular file %q", f)
		}
		total += info.Size()
		if total > 256<<20 {
			return Snapshot{}, errors.New("snapshot exceeds 256 MiB; narrow the repository")
		}
		data, err := readSnapshotFile(rootHandle, f, info)
		if err != nil {
			return Snapshot{}, err
		}
		to := filepath.Join(dest, filepath.FromSlash(f))
		if err = os.MkdirAll(filepath.Dir(to), 0700); err != nil {
			return Snapshot{}, err
		}
		mode := os.FileMode(0444)
		if info.Mode()&0111 != 0 {
			mode = 0555
		}
		if err = os.WriteFile(to, data, mode); err != nil {
			return Snapshot{}, err
		}
		fh := sha256.Sum256(data)
		fmt.Fprintf(h, "%s\x00%s\x00%o\n", f, hex.EncodeToString(fh[:]), mode)
		s.Files = append(s.Files, f)
	}
	// Detect concurrent writers instead of publishing inconsistent evidence.
	again, err := m.Diff(ctx, root, baseSHA)
	if err != nil {
		return Snapshot{}, err
	}
	if again != diff {
		return Snapshot{}, errors.New("repository changed while capturing snapshot; retry when idle")
	}
	fmt.Fprintf(h, "base:%s\ndiff:%s", baseSHA, diff)
	s.Hash = hex.EncodeToString(h.Sum(nil))
	err = filepath.WalkDir(dest, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return os.Chmod(p, 0555)
		}
		return nil
	})
	if err != nil {
		return Snapshot{}, err
	}
	complete = true
	return s, nil
}

func readSnapshotFile(root *os.Root, name string, before os.FileInfo) ([]byte, error) {
	f, err := openSnapshotFile(root, name, before)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, before.Size()+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) != before.Size() {
		return nil, fmt.Errorf("file %q changed size while capturing snapshot", name)
	}
	return data, nil
}

func openSnapshotFile(root *os.Root, name string, before os.FileInfo) (*os.File, error) {
	f, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	after, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	if !after.Mode().IsRegular() || !os.SameFile(before, after) {
		_ = f.Close()
		return nil, fmt.Errorf("file %q changed while capturing snapshot", name)
	}
	return f, nil
}

func runtimeConfig(path string) bool {
	for _, part := range strings.Split(filepath.ToSlash(path), "/") {
		if part == ".git" || part == ".codex" || part == ".claude" || part == ".agents" || part == ".mcp.json" {
			return true
		}
	}
	return false
}

func sensitivePath(path string) bool {
	name := strings.ToLower(filepath.Base(path))
	return name == ".env" || strings.HasPrefix(name, ".env.") || name == ".npmrc" || name == ".pypirc" || name == ".netrc" || name == "credentials" || name == "credentials.json" || name == "secrets.json" || name == "secrets.yaml" || name == "secrets.yml" || name == "id_rsa" || name == "id_ed25519" || strings.HasSuffix(name, ".pem") || strings.HasSuffix(name, ".key")
}

func changedFiles(ctx context.Context, path, baseSHA string) ([]string, error) {
	out, err := git(ctx, path, "diff", "--no-ext-diff", "--no-textconv", "--no-renames", "--name-only", "-z", baseSHA, "--")
	if err != nil {
		return nil, err
	}
	untracked, err := git(ctx, path, "ls-files", "-z", "--others", "--exclude-standard")
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var result []string
	for _, name := range append(nulList(out), nulList(untracked)...) {
		if !seen[name] {
			seen[name] = true
			result = append(result, name)
		}
	}
	sort.Strings(result)
	return result, nil
}

func safeFile(root, name string) (string, error) {
	if name == "" || filepath.IsAbs(name) || filepath.Clean(name) != name || name == ".." || strings.HasPrefix(name, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("unsafe repository path %q", name)
	}
	p := root
	for _, part := range strings.Split(filepath.FromSlash(name), string(filepath.Separator)) {
		p = filepath.Join(p, part)
		i, err := os.Lstat(p)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return "", err
		}
		if i.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("snapshot rejects symlink %q", name)
		}
	}
	return p, nil
}

func nulList(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(s, "\x00"), "\x00")
}

type boundedBuffer struct {
	data     []byte
	exceeded bool
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	n := len(p)
	left := maxGitOutput - len(b.data)
	if len(p) > left {
		p = p[:left]
		b.exceeded = true
	}
	b.data = append(b.data, p...)
	return n, nil
}

func git(ctx context.Context, cwd string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	argv := append([]string{"-c", "core.hooksPath=/dev/null", "-c", "core.fsmonitor=false", "-c", "credential.helper=", "-c", "protocol.ext.allow=never"}, args...)
	cmd := exec.CommandContext(ctx, "git", argv...)
	cmd.Dir = cwd
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + os.Getenv("HOME"), "LANG=C", "GIT_TERMINAL_PROMPT=0", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_OPTIONAL_LOCKS=0"}
	var stdout, stderr boundedBuffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if stdout.exceeded || stderr.exceeded {
		return "", errors.New("git output exceeds 16 MiB")
	}
	if err != nil {
		return string(stdout.data), fmt.Errorf("git %s: %s: %w", strings.Join(args, " "), strings.TrimSpace(string(stderr.data)), err)
	}
	return string(stdout.data), nil
}

// RemoveSnapshot removes only a snapshot beneath this manager's snapshot root.
func (m *Manager) RemoveSnapshot(path string) error {
	root, err := filepath.Abs(filepath.Join(m.Root, "snapshots"))
	if err != nil {
		return err
	}
	p, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	rel, err := filepath.Rel(root, p)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
		return errors.New("not an owned snapshot")
	}
	return removeSnapshot(p)
}
func removeSnapshot(path string) error {
	_ = filepath.WalkDir(path, func(p string, d os.DirEntry, e error) error {
		if e == nil && d.IsDir() {
			return os.Chmod(p, 0700)
		}
		return e
	})
	return os.RemoveAll(path)
}

// RemoveSnapshot cleans up a package-created review directory. Prefer the
// manager method when a data root is available; it additionally checks ownership.
func RemoveSnapshot(path string) error {
	p, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	if filepath.Base(filepath.Dir(p)) != "snapshots" || !strings.HasPrefix(filepath.Base(p), "review-") {
		return errors.New("not a review snapshot path")
	}
	i, err := os.Lstat(p)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if !i.IsDir() || i.Mode()&os.ModeSymlink != 0 {
		return errors.New("snapshot path is not a regular directory")
	}
	return removeSnapshot(p)
}

var _ io.Writer = (*boundedBuffer)(nil)
