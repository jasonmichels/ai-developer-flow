package evidence

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestArtifactIdentityReplayAndTampering(t *testing.T) {
	root := t.TempDir()
	body := "# Preserved evidence\nUnicode: café\n"
	path, err := WriteArtifact(root, "record", "review", body)
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(root, "artifacts", "record", fmt.Sprintf("review-%x.md", sha256.Sum256([]byte(body))))
	if path != want {
		t.Fatalf("durable path changed: %s != %s", path, want)
	}
	for p, mode := range map[string]os.FileMode{path: 0600, filepath.Dir(path): 0700} {
		st, e := os.Stat(p)
		if e != nil || st.Mode().Perm() != mode {
			t.Fatalf("private mode for %s: %v %v", p, st, e)
		}
	}
	if again, e := WriteArtifact(root, "record", "review", body); e != nil || again != path {
		t.Fatalf("duplicate artifact not retained: %s %v", again, e)
	}
	if err = os.WriteFile(path, []byte("tampered"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, e := WriteArtifact(root, "record", "review", body); !errors.Is(e, ErrChanged) {
		t.Fatalf("tampered artifact accepted: %v", e)
	}
	if b, _ := os.ReadFile(path); string(b) != "tampered" {
		t.Fatal("tampered evidence was silently overwritten")
	}
}

func TestArtifactRejectsInvalidTargetsAndWriteFailure(t *testing.T) {
	root := t.TempDir()
	for _, part := range []string{"", ".", "..", "../escape", "a/b", "a\\b", "line\nbreak"} {
		if _, err := WriteArtifact(root, part, "review", "text"); err == nil {
			t.Fatalf("accepted invalid identity %q", part)
		}
	}
	badRoot := filepath.Join(root, "file")
	if err := os.WriteFile(badRoot, []byte("retain"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := WriteArtifact(badRoot, "record", "review", "body"); err == nil {
		t.Fatal("artifact write succeeded below a regular file")
	}
	path, err := WriteArtifact(root, "record", "review", "body")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(badRoot, path); err != nil {
		t.Fatal(err)
	}
	if _, err = WriteArtifact(root, "record", "review", "body"); !errors.Is(err, ErrChanged) {
		t.Fatalf("existing symlink accepted: %v", err)
	}
}
