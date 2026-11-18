package workspace

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
)

// ReviewPathAllowed applies the same capture policy to prospective new files.
func ReviewPathAllowed(name string, ordinaryFolder bool) bool {
	return fs.ValidPath(name) && !requirementsExcluded(name, ordinaryFolder)
}

// SnapshotManifest compares captured source without changing its durable hash
// encoding. A value includes both content and whether a file is executable.
func SnapshotManifest(ctx context.Context, snap Snapshot) (map[string]string, error) {
	manifest := make(map[string]string, len(snap.Files))
	if err := verifyRequirementsSnapshot(ctx, snap, manifest); err != nil {
		return nil, err
	}
	return manifest, nil
}

// ChangedPaths returns a deterministic complete comparison, including metadata
// which can affect applicability even when all captured file bytes match.
func ChangedPaths(ctx context.Context, a, b Snapshot) ([]string, error) {
	x, err := SnapshotManifest(ctx, a)
	if err != nil {
		return nil, err
	}
	y, err := SnapshotManifest(ctx, b)
	if err != nil {
		return nil, err
	}
	return ChangedManifestPaths(a, b, x, y), nil
}

// ChangedManifestPaths compares two snapshots using their verified manifests.
func ChangedManifestPaths(a, b Snapshot, x, y map[string]string) []string {
	set := map[string]bool{}
	for p, h := range x {
		if y[p] != h {
			set[p] = true
		}
	}
	for p, h := range y {
		if x[p] != h {
			set[p] = true
		}
	}
	if a.BaseSHA != b.BaseSHA {
		set["@base_commit"] = true
	}
	if !slices.Equal(a.Skipped, b.Skipped) {
		set["@omitted_evidence"] = true
	}
	var result []string
	for p := range set {
		result = append(result, p)
	}
	sort.Strings(result)
	return result
}

const reviewMetadataLimit = 64 << 20

func reviewSourcePrefix(prefix string) bool {
	return prefix == "source" || prefix == "baseline" || prefix == "contract-source"
}

// ComposeReviewBundle creates an immutable review directory directly below
// parent. Use a snapshots directory as parent to support RemoveSnapshot. Source
// snapshots are already filtered; copying must never apply a second exclusion
// policy. Each source tree has its own source snapshot limit, and generated
// documents share a separate metadata allowance.
func ComposeReviewBundle(ctx context.Context, parent string, sources map[string]Snapshot, documents map[string][]byte) (Snapshot, error) {
	var result Snapshot
	var metadataBytes int64
	for name, body := range documents {
		if !fs.ValidPath(name) || name == "." || strings.Contains(name, "\\") || reviewSourcePrefix(strings.Split(name, "/")[0]) {
			return result, errors.New("invalid review document path")
		}
		if int64(len(body)) > reviewMetadataLimit-metadataBytes {
			return result, fmt.Errorf("review metadata exceeds %d MiB", reviewMetadataLimit>>20)
		}
		metadataBytes += int64(len(body))
	}
	resolvedParent, err := resolvedFuturePath(parent)
	if err != nil {
		return result, err
	}
	for prefix, snapshot := range sources {
		if !reviewSourcePrefix(prefix) {
			return result, errors.New("invalid review source prefix")
		}
		if err = VerifyRequirementsSnapshot(ctx, snapshot); err != nil {
			return result, err
		}
		sourcePath, err := filepath.EvalSymlinks(snapshot.Path)
		if err != nil {
			return result, err
		}
		if pathContains(sourcePath, resolvedParent) {
			return result, errors.New("review bundle output cannot be inside source evidence")
		}
	}
	if err = os.MkdirAll(parent, 0700); err != nil {
		return result, err
	}
	dest, err := os.MkdirTemp(parent, "review-")
	if err != nil {
		return result, err
	}
	complete := false
	defer func() {
		if !complete {
			_ = removeSnapshot(dest)
		}
	}()
	result.Path = dest
	hashes := map[string]string{}
	buffer := make([]byte, snapshotBufferSize)
	for prefix, snapshot := range sources {
		if err := os.MkdirAll(filepath.Join(dest, prefix), 0700); err != nil {
			return Snapshot{}, err
		}
		handle, err := os.OpenRoot(snapshot.Path)
		if err != nil {
			return Snapshot{}, err
		}
		var total int64
		for _, name := range snapshot.Files {
			bundleName := prefix + "/" + filepath.ToSlash(name)
			target := filepath.Join(dest, filepath.FromSlash(bundleName))
			identity, err := captureRequirementsFile(ctx, handle, snapshot.Path, name, target, &total, buffer)
			if err != nil {
				handle.Close()
				return Snapshot{}, err
			}
			hashes[bundleName] = identity.hash()
		}
		if err = handle.Close(); err != nil {
			return Snapshot{}, err
		}
		sourceHash := sha256.New()
		for _, name := range snapshot.Files {
			fmt.Fprintf(sourceHash, "%s\x00%s\n", name, hashes[prefix+"/"+filepath.ToSlash(name)])
		}
		fmt.Fprintf(sourceHash, "base:%s\nskipped:%q", snapshot.BaseSHA, snapshot.Skipped)
		if hex.EncodeToString(sourceHash.Sum(nil)) != snapshot.Hash {
			return Snapshot{}, errors.New("source changed while composing review bundle")
		}
		// Detect any source tampering during the copy instead of publishing mixed
		// evidence under the earlier source identity.
		if err = VerifyRequirementsSnapshot(ctx, snapshot); err != nil {
			return Snapshot{}, err
		}
	}
	for name, body := range documents {
		if err = ctx.Err(); err != nil {
			return Snapshot{}, err
		}
		const mode = 0444
		target := filepath.Join(dest, filepath.FromSlash(name))
		if err = os.MkdirAll(filepath.Dir(target), 0700); err != nil {
			return Snapshot{}, err
		}
		if err = os.WriteFile(target, body, mode); err != nil {
			return Snapshot{}, err
		}
		hashes[name] = capturedFileIdentity{sum: sha256.Sum256(body), mode: mode}.hash()
	}
	for name := range hashes {
		result.Files = append(result.Files, name)
	}
	sort.Strings(result.Files)
	h := sha256.New()
	for _, name := range result.Files {
		fmt.Fprintf(h, "%s\x00%s\n", name, hashes[name])
	}
	fmt.Fprintf(h, "base:%s\nskipped:%q", result.BaseSHA, result.Skipped)
	result.Hash = hex.EncodeToString(h.Sum(nil))
	if err = filepath.WalkDir(dest, func(path string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			return os.Chmod(path, 0555)
		}
		return err
	}); err != nil {
		return Snapshot{}, err
	}
	if err = VerifyReviewBundle(ctx, result); err != nil {
		return Snapshot{}, err
	}
	complete = true
	return result, nil
}

// VerifyReviewBundle validates every file, mode, file-list entry and durable
// hash using the separate source and metadata limits.
func VerifyReviewBundle(ctx context.Context, snapshot Snapshot) error {
	root, err := filepath.Abs(snapshot.Path)
	if err != nil {
		return err
	}
	info, err := os.Lstat(root)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errors.New("review bundle is not a regular directory")
	}
	var found []string
	if err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err = ctx.Err(); err != nil {
			return err
		}
		if !d.IsDir() {
			name, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			found = append(found, filepath.ToSlash(name))
		}
		return nil
	}); err != nil {
		return err
	}
	sort.Strings(found)
	if !slices.Equal(found, snapshot.Files) {
		return errors.New("review bundle file list changed")
	}
	handle, err := os.OpenRoot(root)
	if err != nil {
		return err
	}
	defer handle.Close()
	totals := map[string]int64{}
	h := sha256.New()
	buffer := make([]byte, snapshotBufferSize)
	for _, name := range found {
		if err = ctx.Err(); err != nil {
			return err
		}
		if !fs.ValidPath(name) || name == "." || strings.Contains(name, "\\") {
			return errors.New("invalid review bundle path")
		}
		path, err := safeFile(root, name)
		if err != nil {
			return err
		}
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return errors.New("review bundle contains a non-regular file")
		}
		prefix, _, nested := strings.Cut(name, "/")
		group := "metadata"
		limit := int64(reviewMetadataLimit)
		if reviewSourcePrefix(prefix) {
			if !nested {
				return errors.New("review source prefix must be a directory")
			}
			group = prefix
			limit = requirementsSnapshotLimit
		}
		if info.Size() > limit-totals[group] {
			return fmt.Errorf("review bundle %s exceeds %d MiB", group, limit>>20)
		}
		totals[group] += info.Size()
		sum, err := hashSnapshotFile(ctx, handle, name, info, nil, buffer)
		if err != nil {
			return err
		}
		identity := capturedFileIdentity{sum: sum, mode: info.Mode()}
		fmt.Fprintf(h, "%s\x00%s\n", name, identity.hash())
	}
	fmt.Fprintf(h, "base:%s\nskipped:%q", snapshot.BaseSHA, snapshot.Skipped)
	if snapshot.Hash != hex.EncodeToString(h.Sum(nil)) {
		return errors.New("review bundle content changed")
	}
	return nil
}
