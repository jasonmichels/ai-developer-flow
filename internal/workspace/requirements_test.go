package workspace

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func requirementsWrite(t *testing.T, root, name, content string) {
	t.Helper()
	path := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestRequirementsSnapshotDirtyGit(t *testing.T) {
	root := fixture(t)
	requirementsWrite(t, root, "hello.txt", "uncommitted edit")
	requirementsWrite(t, root, "new.txt", "untracked content")
	requirementsWrite(t, root, ".env", "never copy")
	requirementsWrite(t, root, ".agents/private.md", "never copy")
	requirementsWrite(t, root, ".gitignore", "ignored/\n")
	requirementsWrite(t, root, "ignored/large", "ignored content")
	before := fixtureGit(t, root, "status", "--porcelain=v1", "--untracked-files=all")
	m := New(t.TempDir())
	s, err := m.RequirementsSnapshot(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	defer m.RemoveSnapshot(s.Path)
	if !slices.Equal(s.Files, []string{".gitignore", "hello.txt", "new.txt"}) {
		t.Fatalf("wrong source files: %v", s.Files)
	}
	for _, name := range []string{".agents/private.md", ".env", ".git/", "ignored/"} {
		if !slices.Contains(s.Skipped, name) {
			t.Errorf("missing excluded evidence %q in %v", name, s.Skipped)
		}
	}
	if s.BaseSHA == "" || s.Hash == "" {
		t.Fatal("missing captured provenance")
	}
	if b, _ := os.ReadFile(filepath.Join(s.Path, "hello.txt")); string(b) != "uncommitted edit" {
		t.Fatal("snapshot missed dirty content")
	}
	if before != fixtureGit(t, root, "status", "--porcelain=v1", "--untracked-files=all") {
		t.Fatal("snapshot changed working tree or index")
	}
	if b, _ := os.ReadFile(filepath.Join(root, ".env")); string(b) != "never copy" {
		t.Fatal("snapshot changed excluded original")
	}
	for _, name := range []string{"", "hello.txt"} {
		i, err := os.Stat(filepath.Join(s.Path, name))
		if err != nil || i.Mode().Perm()&0222 != 0 {
			t.Errorf("snapshot is writable: %q %v", name, err)
		}
	}
}

func TestRequirementsSnapshotOrdinaryFolder(t *testing.T) {
	root := t.TempDir()
	requirementsWrite(t, root, "src/main.go", "package main")
	requirementsWrite(t, root, "README.md", "Project instructions")
	for _, name := range []string{"node_modules/pkg/code.js", "build/generated.js", ".venv/site-packages/pkg.py", ".aws/config", ".local/reports.json", ".env.local", ".claude/settings.json"} {
		requirementsWrite(t, root, name, "excluded")
	}
	m := New(t.TempDir())
	s, err := m.RequirementsSnapshot(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	defer m.RemoveSnapshot(s.Path)
	if !slices.Equal(s.Files, []string{"README.md", "src/main.go"}) || len(s.Skipped) != 7 || s.BaseSHA != "" {
		t.Fatalf("unexpected ordinary folder snapshot: %+v", s)
	}
	again, err := m.RequirementsSnapshot(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	defer m.RemoveSnapshot(again.Path)
	if again.Hash != s.Hash {
		t.Fatal("same evidence produced different hashes")
	}
	requirementsWrite(t, root, "src/main.go", "package changed")
	changed, err := m.RequirementsSnapshot(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	defer m.RemoveSnapshot(changed.Path)
	if changed.Hash == s.Hash {
		t.Fatal("changed evidence retained old hash")
	}
}

func TestRequirementsSnapshotUnbornGitAndDeletedFiles(t *testing.T) {
	root := t.TempDir()
	fixtureGit(t, root, "init")
	requirementsWrite(t, root, "new.go", "package fresh")
	m := New(t.TempDir())
	s, err := m.RequirementsSnapshot(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	defer m.RemoveSnapshot(s.Path)
	if !slices.Equal(s.Files, []string{"new.go"}) || s.BaseSHA != "" {
		t.Fatalf("unborn repository requires commit: %+v", s)
	}
	root = fixture(t)
	if err := os.Remove(filepath.Join(root, "hello.txt")); err != nil {
		t.Fatal(err)
	}
	s, err = m.RequirementsSnapshot(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	defer m.RemoveSnapshot(s.Path)
	if len(s.Files) != 0 {
		t.Fatal("deleted tracked source was restored into snapshot")
	}
}

func TestRequirementsSnapshotRejectsUnsafeOrOversizedSources(t *testing.T) {
	t.Run("symlink", func(t *testing.T) {
		root := t.TempDir()
		if err := os.Symlink("/etc/passwd", filepath.Join(root, "outside")); err != nil {
			t.Fatal(err)
		}
		m := New(t.TempDir())
		if _, err := m.RequirementsSnapshot(context.Background(), root); err == nil || !strings.Contains(err.Error(), "symlink") {
			t.Fatalf("accepted symlink: %v", err)
		}
		entries, _ := os.ReadDir(filepath.Join(m.Root, "snapshots"))
		if len(entries) != 0 {
			t.Fatal("failed capture left partial snapshot")
		}
	})
	t.Run("size", func(t *testing.T) {
		root := t.TempDir()
		f, err := os.Create(filepath.Join(root, "large"))
		if err != nil {
			t.Fatal(err)
		}
		err = f.Truncate(requirementsSnapshotLimit + 1)
		f.Close()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := New(t.TempDir()).RequirementsSnapshot(context.Background(), root); err == nil || !strings.Contains(err.Error(), "256 MiB") {
			t.Fatalf("accepted oversized source: %v", err)
		}
	})
	t.Run("overlap", func(t *testing.T) {
		root := t.TempDir()
		m := New(filepath.Join(root, "data"))
		if _, err := m.RequirementsSnapshot(context.Background(), root); err == nil || !strings.Contains(err.Error(), "overlap") {
			t.Fatalf("accepted nested data directory: %v", err)
		}
		if _, err := os.Stat(m.Root); !os.IsNotExist(err) {
			t.Fatal("overlap check mutated source directory")
		}
	})
	t.Run("canceled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := New(t.TempDir()).RequirementsSnapshot(ctx, t.TempDir()); err == nil {
			t.Fatal("canceled capture succeeded")
		}
	})
}

func TestVerifyRequirementsSnapshotDetectsTampering(t *testing.T) {
	for _, mutation := range []string{"content", "extra", "missing", "symlink"} {
		t.Run(mutation, func(t *testing.T) {
			root := t.TempDir()
			requirementsWrite(t, root, "source.txt", "original")
			m := New(t.TempDir())
			s, err := m.RequirementsSnapshot(context.Background(), root)
			if err != nil {
				t.Fatal(err)
			}
			defer m.RemoveSnapshot(s.Path)
			if err = VerifyRequirementsSnapshot(context.Background(), s); err != nil {
				t.Fatalf("valid snapshot failed: %v", err)
			}
			// Changes to the live workspace do not stale immutable captured evidence.
			requirementsWrite(t, root, "source.txt", "live user edit")
			if err = VerifyRequirementsSnapshot(context.Background(), s); err != nil {
				t.Fatalf("live workspace mutation invalidated snapshot: %v", err)
			}
			if err = os.Chmod(s.Path, 0700); err != nil {
				t.Fatal(err)
			}
			p := filepath.Join(s.Path, "source.txt")
			switch mutation {
			case "content":
				_ = os.Chmod(p, 0600)
				err = os.WriteFile(p, []byte("tampered"), 0600)
			case "extra":
				err = os.WriteFile(filepath.Join(s.Path, "injected.txt"), []byte("extra"), 0600)
			case "missing":
				err = os.Remove(p)
			case "symlink":
				if err = os.Remove(p); err == nil {
					err = os.Symlink(filepath.Join(root, "source.txt"), p)
				}
			}
			if err != nil {
				t.Fatal(err)
			}
			if err = VerifyRequirementsSnapshot(context.Background(), s); err == nil {
				t.Fatal("accepted changed snapshot")
			}
		})
	}
}
