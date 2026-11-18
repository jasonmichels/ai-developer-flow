package implementation

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"developeragent/internal/workspace"
)

func captureDiffFixture(t *testing.T, root string, store *workspace.Manager) workspace.Snapshot {
	t.Helper()
	s, err := store.RequirementsSnapshot(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.RemoveSnapshot(s.Path); err != nil {
			t.Error(err)
		}
	})
	return s
}

func writeDiffFixture(t *testing.T, root, name, body string, mode os.FileMode) {
	t.Helper()
	path := filepath.Join(root, name)
	if err := os.WriteFile(path, []byte(body), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

func TestSourceDiffIsCompactForSmallEditToLargeFile(t *testing.T) {
	if _, err := exec.LookPath("diff"); err != nil {
		t.Skip("native unified diff tool unavailable")
	}
	root := t.TempDir()
	store := workspace.New(t.TempDir())
	shared := strings.Repeat("unchanged line well outside the diff context\n", 30000)
	writeDiffFixture(t, root, "large.txt", shared+"old line\n"+shared, 0600)
	before := captureDiffFixture(t, root, store)
	writeDiffFixture(t, root, "large.txt", shared+"new line\n"+shared, 0600)
	after := captureDiffFixture(t, root, store)
	diff, err := sourceDiff(t.Context(), before, after)
	if err != nil {
		t.Fatal(err)
	}
	if len(diff) > 4096 || !strings.Contains(diff, "@@ -") || !strings.Contains(diff, "-old line\n+new line\n") {
		t.Fatalf("expected a compact verified hunk, got %d bytes", len(diff))
	}
}

func TestSourceDiffRepresentsSpecialPathsAndChanges(t *testing.T) {
	if _, err := exec.LookPath("diff"); err != nil {
		t.Skip("native unified diff tool unavailable")
	}
	root := t.TempDir()
	store := workspace.New(t.TempDir())
	writeDiffFixture(t, root, "deleted.txt", "removed\n", 0600)
	writeDiffFixture(t, root, "mode.sh", "echo same\n", 0600)
	writeDiffFixture(t, root, "binary.bin", "\x00before", 0600)
	before := captureDiffFixture(t, root, store)
	if err := os.Remove(filepath.Join(root, "deleted.txt")); err != nil {
		t.Fatal(err)
	}
	writeDiffFixture(t, root, "mode.sh", "echo same\n", 0700)
	writeDiffFixture(t, root, "binary.bin", "\x00after", 0600)
	writeDiffFixture(t, root, "@added file.txt", "new without newline", 0600)
	after := captureDiffFixture(t, root, store)
	diff, err := sourceDiff(t.Context(), before, after)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"diff -- \"@added file.txt\"",
		"--- /dev/null\n+++ \"source/@added file.txt\"\n@@",
		"+new without newline\n\\ No newline at end of file",
		"--- baseline/deleted.txt\n+++ /dev/null\n@@",
		"-removed\n",
		"Executable mode changed; file content is unchanged.",
		"Binary change: inspect captured files",
	} {
		if !strings.Contains(diff, want) {
			t.Errorf("diff missing %q\n%s", want, diff)
		}
	}
	if strings.Contains(diff, before.Path) || strings.Contains(diff, after.Path) {
		t.Fatal("private snapshot paths leaked into the review diff")
	}
}

func TestDiffBudgetFallsBackToExactChangedFileIdentities(t *testing.T) {
	root := t.TempDir()
	store := workspace.New(t.TempDir())
	before := captureDiffFixture(t, root, store)
	writeDiffFixture(t, root, "new.txt", strings.Repeat("new evidence line\n", 2048), 0600)
	after := captureDiffFixture(t, root, store)
	manifest, err := workspace.SnapshotManifest(t.Context(), after)
	if err != nil {
		t.Fatal(err)
	}
	entries := []diffEntry{{path: "new.txt", after: manifest["new.txt"]}}
	diff, err := renderSourceDiff(t.Context(), before, after, entries, 512)
	if err != nil {
		t.Fatal(err)
	}
	if len(diff) > 512 || !strings.Contains(diff, "exact captured files remain available") ||
		!strings.Contains(diff, "before absent\nafter "+manifest["new.txt"]) || strings.Contains(diff, "+new evidence line") {
		t.Fatalf("expected bounded, explicit source-backed summary: %s", diff)
	}
}
