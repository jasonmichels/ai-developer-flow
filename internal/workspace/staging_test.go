package workspace

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestStagePublishesCapturedDeltaAndLateWritesStayIsolated(t *testing.T) {
	ctx := context.Background()
	source := fixture(t)
	m := New(t.TempDir())
	s, err := m.PrepareStage(ctx, source)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err = os.Stat(filepath.Join(s.Path, ".git")); !os.IsNotExist(err) {
		t.Fatal("stage exposes git metadata")
	}
	if err = os.WriteFile(filepath.Join(s.Path, "hello.txt"), []byte("approved\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(s.Path, "new.txt"), []byte("new\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = s.Publish(ctx); err != nil {
		t.Fatal(err)
	}
	if info, er := os.Stat(filepath.Join(source, "hello.txt")); er != nil || info.Mode().Perm() != 0644 {
		t.Fatal("publication changed existing source permission bits")
	}
	// This models a detached writer that wakes after the provider returned.
	if err = os.WriteFile(filepath.Join(s.Path, "hello.txt"), []byte("late corruption\n"), 0600); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(source, "hello.txt"))
	if string(b) != "approved\n" {
		t.Fatal("late stage write reached published candidate")
	}
	b, _ = os.ReadFile(filepath.Join(source, "new.txt"))
	if string(b) != "new\n" {
		t.Fatal("candidate addition missing")
	}
}
func TestStageRefusesOriginalDriftSymlinksAndSensitivePaths(t *testing.T) {
	for _, scenario := range []string{"source-drift", "symlink", "sensitive", "runtime"} {
		t.Run(scenario, func(t *testing.T) {
			ctx := context.Background()
			source := fixture(t)
			s, err := New(t.TempDir()).PrepareStage(ctx, source)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			_ = os.WriteFile(filepath.Join(s.Path, "hello.txt"), []byte("candidate"), 0600)
			switch scenario {
			case "source-drift":
				_ = os.WriteFile(filepath.Join(source, "hello.txt"), []byte("human edit"), 0600)
			case "symlink":
				_ = os.Symlink(source, filepath.Join(s.Path, "escape"))
			case "sensitive":
				_ = os.WriteFile(filepath.Join(s.Path, ".env"), []byte("secret"), 0600)
			case "runtime":
				_ = os.Mkdir(filepath.Join(s.Path, ".git"), 0700)
			}
			if err = s.Publish(ctx); err == nil {
				t.Fatal("unsafe publication accepted")
			}
			b, _ := os.ReadFile(filepath.Join(source, "hello.txt"))
			want := "before\n"
			if scenario == "source-drift" {
				want = "human edit"
			}
			if string(b) != want {
				t.Fatal("failed publication changed original")
			}
		})
	}
}
func TestCheckStageCannotPublishSourceMutations(t *testing.T) {
	ctx := context.Background()
	source := fixture(t)
	s, err := New(t.TempDir()).PrepareStage(ctx, source)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err = s.Unchanged(ctx); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(s.Path, "hello.txt"), []byte("test mutation"), 0600)
	if err = s.Unchanged(ctx); err == nil {
		t.Fatal("source-modifying check accepted")
	}
	b, _ := os.ReadFile(filepath.Join(source, "hello.txt"))
	if string(b) != "before\n" {
		t.Fatal("test modified canonical source")
	}
}
func TestStagePreservesExcludedSourceAndSupportsDeletion(t *testing.T) {
	ctx := context.Background()
	source := fixture(t)
	_ = os.WriteFile(filepath.Join(source, ".env"), []byte("do-not-copy"), 0600)
	fixtureGit(t, source, "add", ".env")
	fixtureGit(t, source, "commit", "-m", "synthetic secret")
	s, err := New(t.TempDir()).PrepareStage(ctx, source)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err = os.Stat(filepath.Join(s.Path, ".env")); !os.IsNotExist(err) {
		t.Fatal("secret copied")
	}
	_ = os.Remove(filepath.Join(s.Path, "hello.txt"))
	if err = s.Publish(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(filepath.Join(source, "hello.txt")); !os.IsNotExist(err) {
		t.Fatal("deletion not published")
	}
	b, _ := os.ReadFile(filepath.Join(source, ".env"))
	if string(b) != "do-not-copy" {
		t.Fatal("excluded file changed")
	}
}

func TestReplacedStageRootCannotPublishOrTouchOutside(t *testing.T) {
	ctx := context.Background()
	source := fixture(t)
	manager := New(t.TempDir())
	stage, err := manager.PrepareStage(ctx, source)
	if err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	sentinel := filepath.Join(outside, "sentinel.txt")
	if err = os.WriteFile(sentinel, []byte("outside must remain private"), 0400); err != nil {
		t.Fatal(err)
	}
	moved := stage.Path + "-moved"
	if err = os.Rename(stage.Path, moved); err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(moved)
	if err = os.Symlink(outside, stage.Path); err != nil {
		t.Fatal(err)
	}
	if err = stage.Publish(ctx); err == nil {
		t.Fatal("replaced stage root was published")
	}
	if err = stage.Unchanged(ctx); err == nil {
		t.Fatal("replaced stage root passed check validation")
	}
	if err = stage.Close(); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(source, "hello.txt"))
	if string(b) != "before\n" {
		t.Fatal("root substitution deleted or changed canonical source")
	}
	b, err = os.ReadFile(sentinel)
	if err != nil || string(b) != "outside must remain private" {
		t.Fatal("outside root was modified")
	}
	info, _ := os.Stat(sentinel)
	if info.Mode().Perm() != 0400 {
		t.Fatal("cleanup changed outside file permissions")
	}
}

func TestReplacedCanonicalRootRefusesPublication(t *testing.T) {
	ctx := context.Background()
	source := fixture(t)
	stage, err := New(t.TempDir()).PrepareStage(ctx, source)
	if err != nil {
		t.Fatal(err)
	}
	defer stage.Close()
	outside := t.TempDir()
	moved := source + "-moved"
	if err = os.Rename(source, moved); err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(moved)
	if err = os.Symlink(outside, source); err != nil {
		t.Fatal(err)
	}
	if err = stage.Publish(ctx); err == nil {
		t.Fatal("replacement canonical root accepted")
	}
	entries, _ := os.ReadDir(outside)
	if len(entries) != 0 {
		t.Fatal("outside files written")
	}
}
