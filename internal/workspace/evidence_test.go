package workspace

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestSharedSnapshotComparisonPreservesEncodingAndCompleteDelta(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	m := New(t.TempDir())
	requirementsWrite(t, root, "unchanged.txt", "same")
	requirementsWrite(t, root, "changed.bin", "\x00before\xff")
	requirementsWrite(t, root, "deleted.txt", "remove")
	requirementsWrite(t, root, "mode.sh", "#!/bin/sh\nexit 0\n")
	before, err := m.RequirementsSnapshot(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer m.RemoveSnapshot(before.Path)
	manifest, err := SnapshotManifest(ctx, before)
	if err != nil {
		t.Fatal(err)
	}
	if manifest["mode.sh"] != fmt.Sprintf("%x:false", sha256.Sum256([]byte("#!/bin/sh\nexit 0\n"))) {
		t.Fatal("shared manifest changed existing planning encoding")
	}
	if err = os.Chmod(filepath.Join(root, "mode.sh"), 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(filepath.Join(root, "deleted.txt")); err != nil {
		t.Fatal(err)
	}
	requirementsWrite(t, root, "changed.bin", "\x00after\xfe")
	requirementsWrite(t, root, "added.txt", "new")
	requirementsWrite(t, root, ".env", "omitted secret")
	after, err := m.RequirementsSnapshot(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer m.RemoveSnapshot(after.Path)
	paths, err := ChangedPaths(ctx, before, after)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"@omitted_evidence", "added.txt", "changed.bin", "deleted.txt", "mode.sh"}
	if !slices.Equal(paths, want) {
		t.Fatalf("changed paths=%v want=%v", paths, want)
	}
	reverse, err := ChangedPaths(ctx, after, before)
	if err != nil || !slices.Equal(reverse, want) {
		t.Fatalf("reverse=%v err=%v", reverse, err)
	}
	manifest, err = SnapshotManifest(ctx, after)
	if err != nil {
		t.Fatal(err)
	}
	if manifest["mode.sh"] != fmt.Sprintf("%x:true", sha256.Sum256([]byte("#!/bin/sh\nexit 0\n"))) {
		t.Fatal("executable mode was lost")
	}
	if none, err := ChangedPaths(ctx, before, before); err != nil || len(none) != 0 {
		t.Fatalf("same snapshot=%v %v", none, err)
	}
	if err = os.Chmod(filepath.Join(after.Path, "added.txt"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(after.Path, "added.txt"), []byte("tampered"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = ChangedPaths(ctx, before, after); err == nil {
		t.Fatal("tampered snapshot accepted")
	}
}

func TestSharedSnapshotComparisonIncludesGitBase(t *testing.T) {
	root := fixture(t)
	ctx := context.Background()
	m := New(t.TempDir())
	before, err := m.RequirementsSnapshot(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer m.RemoveSnapshot(before.Path)
	fixtureGit(t, root, "commit", "--allow-empty", "-m", "metadata only")
	after, err := m.RequirementsSnapshot(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer m.RemoveSnapshot(after.Path)
	paths, err := ChangedPaths(ctx, before, after)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(paths, []string{"@base_commit"}) {
		t.Fatalf("base change omitted: %v", paths)
	}
}

func TestReviewPathAllowedUsesCapturePolicy(t *testing.T) {
	for _, tt := range []struct {
		path              string
		ordinary, allowed bool
	}{
		{"src/new.go", true, true}, {"docs/new.md", false, true}, {"../outside", true, false}, {"/absolute", false, false},
		{".env", true, false}, {".agents/skills/new.md", false, false}, {".ssh/key", true, false}, {".local/result.json", false, false},
		{"node_modules/pkg/index.js", true, false}, {"build/generated.go", true, false}, {"build/generated.go", false, true},
	} {
		if got := ReviewPathAllowed(tt.path, tt.ordinary); got != tt.allowed {
			t.Errorf("path=%s ordinary=%t got=%t", tt.path, tt.ordinary, got)
		}
	}
}

func TestReviewBundleCopiesAllSourceAndDetectsMetadataOrSourceTampering(t *testing.T) {
	ctx := context.Background()
	root := fixture(t)
	// This file is valid captured Git source, although ordinary-folder filtering
	// would omit its directory. Composition must not filter it for a second time.
	requirementsWrite(t, root, "build/required.go", "package required")
	requirementsWrite(t, root, "script.sh", "#!/bin/sh\nexit 0\n")
	if err := os.Chmod(filepath.Join(root, "script.sh"), 0700); err != nil {
		t.Fatal(err)
	}
	m := New(t.TempDir())
	source, err := m.RequirementsSnapshot(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer m.RemoveSnapshot(source.Path)
	parent := filepath.Join(t.TempDir(), "snapshots")
	bundle, err := ComposeReviewBundle(ctx, parent, map[string]Snapshot{"source": source, "baseline": source, "contract-source": source}, map[string][]byte{"contract/plan.md": []byte("exact plan"), "delta.diff": []byte("captured diff")})
	if err != nil {
		t.Fatal(err)
	}
	defer RemoveSnapshot(bundle.Path)
	if err = VerifyReviewBundle(ctx, bundle); err != nil {
		t.Fatal(err)
	}
	for _, prefix := range []string{"source", "baseline", "contract-source"} {
		b, e := os.ReadFile(filepath.Join(bundle.Path, prefix, "build/required.go"))
		if e != nil || string(b) != "package required" {
			t.Fatalf("captured source omitted: %q %v", b, e)
		}
		st, e := os.Stat(filepath.Join(bundle.Path, prefix, "script.sh"))
		if e != nil || st.Mode().Perm() != 0555 {
			t.Fatalf("executable mode changed: %v %v", st, e)
		}
	}
	st, err := os.Stat(filepath.Join(bundle.Path, "contract/plan.md"))
	if err != nil || st.Mode().Perm() != 0444 {
		t.Fatal("metadata was not read-only")
	}
	// A fresh bundle's durable encoding also matches the original verifier while
	// its aggregate size is within that verifier's smaller bound.
	if err = VerifyRequirementsSnapshot(ctx, bundle); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(bundle.Path, "contract/plan.md")
	if err = os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, []byte("forged plan"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = VerifyReviewBundle(ctx, bundle); err == nil {
		t.Fatal("tampered bundle metadata accepted")
	}
}

func TestReviewBundleCapturesLargerEvidenceAndEnforcesLimits(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	requirementsWrite(t, root, "large.bin", "")
	path := filepath.Join(root, "large.bin")
	if err := os.Truncate(path, (64<<20)+1); err != nil {
		t.Fatal(err)
	}
	m := New(t.TempDir())
	source, err := m.RequirementsSnapshot(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer m.RemoveSnapshot(source.Path)
	parent := filepath.Join(t.TempDir(), "snapshots")
	const metadataSize = (4 << 20) + 1
	bundle, err := ComposeReviewBundle(ctx, parent, map[string]Snapshot{"source": source}, map[string][]byte{"about.md": make([]byte, metadataSize)})
	if err != nil {
		t.Fatal(err)
	}
	defer RemoveSnapshot(bundle.Path)
	if err = VerifyReviewBundle(ctx, bundle); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadDir(parent)
	if err != nil {
		t.Fatal(err)
	}
	largeDocument := make([]byte, (reviewMetadataLimit/2)+1)
	if _, err = ComposeReviewBundle(ctx, parent, map[string]Snapshot{"source": source}, map[string][]byte{"one.md": largeDocument, "two.md": largeDocument}); err == nil || !strings.Contains(err.Error(), "review metadata exceeds 64 MiB") {
		t.Fatalf("review metadata cap: %v", err)
	}
	for _, documents := range []map[string][]byte{
		{"source/forged.go": []byte("forged source")},
		{"../escape": []byte("escape")},
	} {
		if _, err = ComposeReviewBundle(ctx, parent, map[string]Snapshot{"source": source}, documents); err == nil {
			t.Fatal("invalid metadata accepted")
		}
	}
	after, err := os.ReadDir(parent)
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != len(before) {
		t.Fatal("failed composition retained unpublished output")
	}
	if _, err = ComposeReviewBundle(ctx, parent, map[string]Snapshot{"unknown": source}, nil); err == nil {
		t.Fatal("unknown source prefix accepted")
	}
	path = filepath.Join(bundle.Path, "about.md")
	if err = os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.Truncate(path, reviewMetadataLimit+1); err != nil {
		t.Fatal(err)
	}
	if err = VerifyReviewBundle(ctx, bundle); err == nil || !strings.Contains(err.Error(), "review bundle metadata exceeds 64 MiB") {
		t.Fatalf("review bundle metadata cap: %v", err)
	}
	if err = os.Truncate(path, metadataSize); err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(path, 0444); err != nil {
		t.Fatal(err)
	}
	path = filepath.Join(bundle.Path, "source/large.bin")
	if err = os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.Truncate(path, requirementsSnapshotLimit+1); err != nil {
		t.Fatal(err)
	}
	if err = VerifyReviewBundle(ctx, bundle); err == nil || !strings.Contains(err.Error(), "review bundle source exceeds 256 MiB") {
		t.Fatalf("review bundle source cap: %v", err)
	}
}

func TestReviewBundleVerifiesSourceTreesIndependently(t *testing.T) {
	ctx := context.Background()
	snapshot := Snapshot{Path: t.TempDir(), Files: []string{"baseline/large.bin", "source/large.bin"}}
	const fileSize = requirementsSnapshotLimit/2 + 1
	zeros := make([]byte, 64<<10)
	fileHash := sha256.New()
	for remaining := fileSize; remaining > 0; remaining -= len(zeros) {
		fileHash.Write(zeros[:min(remaining, len(zeros))])
	}
	h := sha256.New()
	for _, name := range snapshot.Files {
		requirementsWrite(t, snapshot.Path, name, "")
		path := filepath.Join(snapshot.Path, name)
		if err := os.Truncate(path, fileSize); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, 0444); err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(h, "%s\x00%x:%o\n", name, fileHash.Sum(nil), os.FileMode(0444))
	}
	fmt.Fprintf(h, "base:%s\nskipped:%q", snapshot.BaseSHA, snapshot.Skipped)
	snapshot.Hash = fmt.Sprintf("%x", h.Sum(nil))
	if err := VerifyReviewBundle(ctx, snapshot); err != nil {
		t.Fatal(err)
	}
	if err := VerifyRequirementsSnapshot(ctx, snapshot); err == nil || !strings.Contains(err.Error(), "requirements snapshot exceeds 256 MiB") {
		t.Fatalf("single source snapshot cap: %v", err)
	}
}
