package workspace

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func fixture(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "repository")
	if err := os.Mkdir(p, 0700); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init", "--initial-branch=main"}, {"config", "user.name", "Fixture"}, {"config", "user.email", "fixture@example.test"}} {
		fixtureGit(t, p, args...)
	}
	if err := os.WriteFile(filepath.Join(p, "hello.txt"), []byte("before\n"), 0644); err != nil {
		t.Fatal(err)
	}
	fixtureGit(t, p, "add", "hello.txt")
	fixtureGit(t, p, "commit", "-m", "initial")
	return p
}
func fixtureGit(t *testing.T, p string, args ...string) string {
	t.Helper()
	c := exec.Command("git", args...)
	c.Dir = p
	c.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null")
	out, err := c.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func TestWorktreeAndSnapshotPreserveOriginal(t *testing.T) {
	ctx := context.Background()
	repo := fixture(t)
	_ = os.Mkdir(filepath.Join(repo, ".codex"), 0700)
	_ = os.WriteFile(filepath.Join(repo, ".codex", "config.toml"), []byte("untrusted=true"), 0600)
	fixtureGit(t, repo, "add", ".codex/config.toml")
	fixtureGit(t, repo, "commit", "-m", "config fixture")
	m := New(t.TempDir())
	id, err := m.Inspect(ctx, repo, "main")
	if err != nil {
		t.Fatal(err)
	}
	if !id.Clean {
		t.Fatal("fixture dirty")
	}
	w, err := m.Create(ctx, repo, "main", "task_1")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(w.Path, "hello.txt"), []byte("after\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(w.Path, "new.txt"), []byte("new content\n"), 0644); err != nil {
		t.Fatal(err)
	}
	s, err := m.Snapshot(ctx, w.Path, w.BaseSHA)
	if err != nil {
		t.Fatal(err)
	}
	defer m.RemoveSnapshot(s.Path)
	if !strings.Contains(s.Diff, "+after") || !strings.Contains(s.Diff, "+new content") {
		t.Fatalf("missing changes: %s", s.Diff)
	}
	if len(s.Files) != 2 || s.Hash == "" {
		t.Fatalf("bad snapshot: %#v", s)
	}
	if strings.Join(s.ChangedFiles, ",") != "hello.txt,new.txt" {
		t.Fatalf("wrong changed files: %v", s.ChangedFiles)
	}
	if _, err = os.Stat(filepath.Join(s.Path, ".git")); !os.IsNotExist(err) {
		t.Fatal("snapshot contains git metadata")
	}
	if _, err = os.Stat(filepath.Join(s.Path, ".codex")); !os.IsNotExist(err) {
		t.Fatal("snapshot contains runtime configuration")
	}
	if data, _ := os.ReadFile(filepath.Join(repo, "hello.txt")); string(data) != "before\n" {
		t.Fatal("original checkout changed")
	}
	if status := fixtureGit(t, repo, "status", "--porcelain"); status != "" {
		t.Fatalf("original checkout dirtied: %s", status)
	}
	i, _ := os.Stat(filepath.Join(s.Path, "hello.txt"))
	if i.Mode().Perm()&0222 != 0 {
		t.Fatal("snapshot not read only")
	}
	stale, err := m.CheckStale(ctx, repo, "main", w.BaseSHA)
	if err != nil || stale {
		t.Fatalf("unexpected stale: %t %v", stale, err)
	}
	_ = os.WriteFile(filepath.Join(repo, "hello.txt"), []byte("new main\n"), 0644)
	fixtureGit(t, repo, "add", "hello.txt")
	fixtureGit(t, repo, "commit", "-m", "advance")
	stale, err = m.CheckStale(ctx, repo, "main", w.BaseSHA)
	if err != nil || !stale {
		t.Fatalf("missed base advance: %t %v", stale, err)
	}
}

func TestSensitiveChangedFilesNeverEnterDiff(t *testing.T) {
	repo := fixture(t)
	m := New(t.TempDir())
	ctx := context.Background()
	id, err := m.Inspect(ctx, repo, "main")
	if err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(repo, ".env"), []byte("API_KEY=never-capture-this"), 0600)
	if diff, err := m.Diff(ctx, repo, id.BaseSHA); err == nil || diff != "" || strings.Contains(err.Error(), "never-capture-this") {
		t.Fatalf("sensitive diff not refused: %q %v", diff, err)
	}
}

func TestSnapshotReportsDeletionAndOmitsIgnoredFiles(t *testing.T) {
	repo := fixture(t)
	_ = os.WriteFile(filepath.Join(repo, ".gitignore"), []byte("ignored.txt\n"), 0600)
	fixtureGit(t, repo, "add", ".gitignore")
	fixtureGit(t, repo, "commit", "-m", "ignore fixture")
	m := New(t.TempDir())
	ctx := context.Background()
	id, err := m.Inspect(ctx, repo, "main")
	if err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(filepath.Join(repo, "hello.txt"))
	_ = os.WriteFile(filepath.Join(repo, "ignored.txt"), []byte("not context"), 0600)
	s, err := m.Snapshot(ctx, repo, id.BaseSHA)
	if err != nil {
		t.Fatal(err)
	}
	defer m.RemoveSnapshot(s.Path)
	if strings.Join(s.ChangedFiles, ",") != "hello.txt" {
		t.Fatalf("changed files wrong: %v", s.ChangedFiles)
	}
	if !strings.Contains(s.Diff, "deleted file mode") {
		t.Fatalf("deletion diff missing: %s", s.Diff)
	}
	for _, f := range s.Files {
		if f == "ignored.txt" {
			t.Fatal("ignored file copied")
		}
	}
}

func TestDirtyCheckoutAndUnsafePathsAreRejected(t *testing.T) {
	repo := fixture(t)
	m := New(t.TempDir())
	ctx := context.Background()
	_ = os.WriteFile(filepath.Join(repo, "personal.txt"), []byte("keep me"), 0600)
	if _, err := m.Create(ctx, repo, "main", "task"); err == nil {
		t.Fatal("dirty checkout accepted")
	}
	if b, _ := os.ReadFile(filepath.Join(repo, "personal.txt")); string(b) != "keep me" {
		t.Fatal("user work touched")
	}
	if _, err := m.Create(ctx, repo, "main", "../escape"); err == nil {
		t.Fatal("unsafe task ID accepted")
	}
	if _, err := m.Inspect(ctx, repo, "--help"); err == nil {
		t.Fatal("option accepted as base")
	}
	if _, err := safeFile(repo, "../outside"); err == nil {
		t.Fatal("path traversal accepted")
	}
}

func TestSnapshotRejectsSymlinks(t *testing.T) {
	repo := fixture(t)
	m := New(t.TempDir())
	ctx := context.Background()
	id, err := m.Inspect(ctx, repo, "main")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink("/etc/passwd", filepath.Join(repo, "external")); err != nil {
		t.Fatal(err)
	}
	if _, err = m.Snapshot(ctx, repo, id.BaseSHA); err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Fatalf("symlink not rejected: %v", err)
	}
}

func TestLockCancellationAndRelease(t *testing.T) {
	m := New(t.TempDir())
	p := t.TempDir()
	release, err := m.Acquire(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 70*time.Millisecond)
	defer cancel()
	if _, err = m.Acquire(ctx, p); err == nil {
		t.Fatal("second writer acquired lock")
	}
	release()
	release()
	release, err = m.Acquire(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	release()
}
