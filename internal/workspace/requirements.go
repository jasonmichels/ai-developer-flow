package workspace

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
)

const requirementsSnapshotLimit = 256 << 20
const snapshotBufferSize = 64 << 10

// RequirementsSnapshot captures the present source without requiring a clean
// checkout, a commit, or even Git. Unlike implementation snapshots, it needs no
// diff: excluded configuration changes must not prevent requirements review.
// The caller must keep its data directory outside the source directory.
func (m *Manager) RequirementsSnapshot(ctx context.Context, path string) (Snapshot, error) {
	var result Snapshot
	root, err := filepath.Abs(path)
	if err != nil {
		return result, err
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return result, err
	}
	info, err := os.Stat(root)
	if err != nil || !info.IsDir() {
		return result, fmt.Errorf("snapshot source must be an existing directory")
	}
	parent, err := filepath.Abs(filepath.Join(m.Root, "snapshots"))
	if err != nil {
		return result, err
	}
	// Check the existing ancestor as well, so symlinked data roots cannot place
	// snapshot output back inside the source tree being captured.
	dataRoot, err := resolvedFuturePath(m.Root)
	if err != nil {
		return result, err
	}
	if pathContains(root, dataRoot) || pathContains(dataRoot, root) {
		return result, errors.New("snapshot data and source directories must not overlap")
	}
	release, err := m.Acquire(ctx, root)
	if err != nil {
		return result, err
	}
	defer release()
	files, skipped, base, err := requirementsFiles(ctx, root)
	if err != nil {
		return result, err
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
	handle, err := os.OpenRoot(root)
	if err != nil {
		return result, err
	}
	defer handle.Close()
	result = Snapshot{Path: dest, Files: files, Skipped: skipped, BaseSHA: base}
	hashes := make(map[string]string, len(files))
	buffer := make([]byte, snapshotBufferSize)
	var total int64
	for _, name := range files {
		identity, err := captureRequirementsFile(ctx, handle, root, name, filepath.Join(dest, name), &total, buffer)
		if err != nil {
			return Snapshot{}, err
		}
		hashes[name] = identity.hash()
	}
	// Compare content, not only timestamps. In particular, a file modified after
	// it was copied must not leave the two reviewers with mixed evidence.
	total = 0
	for _, name := range files {
		identity, err := captureRequirementsFile(ctx, handle, root, name, "", &total, buffer)
		if err != nil {
			return Snapshot{}, err
		}
		if hashes[name] != identity.hash() {
			return Snapshot{}, errors.New("source changed while capturing snapshot; retry when idle")
		}
	}
	again, omitted, newBase, err := requirementsFiles(ctx, root)
	if err != nil {
		return Snapshot{}, err
	}
	if !slices.Equal(files, again) || !slices.Equal(skipped, omitted) || base != newBase {
		return Snapshot{}, errors.New("source changed while capturing snapshot; retry when idle")
	}
	h := sha256.New()
	for _, name := range files {
		fmt.Fprintf(h, "%s\x00%s\n", name, hashes[name])
	}
	fmt.Fprintf(h, "base:%s\nskipped:%q", base, skipped)
	result.Hash = hex.EncodeToString(h.Sum(nil))
	if err = filepath.WalkDir(dest, func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			return os.Chmod(p, 0555)
		}
		return err
	}); err != nil {
		return Snapshot{}, err
	}
	complete = true
	return result, nil
}

func pathContains(parent, child string) bool {
	rel, err := filepath.Rel(parent, child)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func resolvedFuturePath(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	parent := abs
	for {
		if resolved, err := filepath.EvalSymlinks(parent); err == nil {
			rel, err := filepath.Rel(parent, abs)
			return filepath.Join(resolved, rel), err
		} else if !os.IsNotExist(err) {
			return "", err
		}
		if filepath.Dir(parent) == parent {
			return "", errors.New("cannot resolve snapshot data directory")
		}
		parent = filepath.Dir(parent)
	}
}

type capturedFileIdentity struct {
	sum  [sha256.Size]byte
	mode os.FileMode
}

func (file capturedFileIdentity) hash() string {
	return fmt.Sprintf("%x:%o", file.sum, file.mode)
}

// VerifyRequirementsSnapshot checks the captured evidence, not the user's live
// workspace. A user may continue working while a requirements review runs.
func VerifyRequirementsSnapshot(ctx context.Context, snapshot Snapshot) error {
	return verifyRequirementsSnapshot(ctx, snapshot, nil)
}

func verifyRequirementsSnapshot(ctx context.Context, snapshot Snapshot, manifest map[string]string) error {
	root, err := filepath.Abs(snapshot.Path)
	if err != nil {
		return err
	}
	info, err := os.Lstat(root)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errors.New("snapshot is not a regular directory")
	}
	var found []string
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if !d.IsDir() {
			name, err := filepath.Rel(root, p)
			if err != nil {
				return err
			}
			found = append(found, name)
		}
		return nil
	})
	if err != nil {
		return err
	}
	sort.Strings(found)
	if !slices.Equal(found, snapshot.Files) {
		return errors.New("captured snapshot file list changed")
	}
	handle, err := os.OpenRoot(root)
	if err != nil {
		return err
	}
	defer handle.Close()
	h := sha256.New()
	buffer := make([]byte, snapshotBufferSize)
	var total int64
	for _, name := range found {
		identity, err := captureRequirementsFile(ctx, handle, root, name, "", &total, buffer)
		if err != nil {
			return err
		}
		fmt.Fprintf(h, "%s\x00%s\n", name, identity.hash())
		if manifest != nil {
			manifest[name] = fmt.Sprintf("%x:%t", identity.sum, identity.mode&0111 != 0)
		}
	}
	fmt.Fprintf(h, "base:%s\nskipped:%q", snapshot.BaseSHA, snapshot.Skipped)
	if snapshot.Hash != hex.EncodeToString(h.Sum(nil)) {
		return errors.New("captured snapshot content changed")
	}
	return nil
}

func captureRequirementsFile(ctx context.Context, handle *os.Root, root, name, destination string, total *int64, buffer []byte) (capturedFileIdentity, error) {
	var identity capturedFileIdentity
	if err := ctx.Err(); err != nil {
		return identity, err
	}
	p, err := safeFile(root, name)
	if err != nil {
		return identity, err
	}
	info, err := os.Lstat(p)
	if err != nil {
		return identity, fmt.Errorf("source changed or unavailable while capturing %q: %w", name, err)
	}
	if !info.Mode().IsRegular() {
		return identity, fmt.Errorf("snapshot rejects non-regular file %q", name)
	}
	if info.Size() > requirementsSnapshotLimit-*total {
		return identity, fmt.Errorf("requirements snapshot exceeds %d MiB; choose a narrower project directory", requirementsSnapshotLimit>>20)
	}
	*total += info.Size()
	identity.mode = 0444
	if info.Mode()&0111 != 0 {
		identity.mode = 0555
	}
	if destination == "" {
		identity.sum, err = hashSnapshotFile(ctx, handle, name, info, nil, buffer)
		return identity, err
	}
	if err := os.MkdirAll(filepath.Dir(destination), 0700); err != nil {
		return identity, err
	}
	file, err := os.OpenFile(destination, os.O_WRONLY|os.O_CREATE|os.O_EXCL, identity.mode)
	if err != nil {
		return identity, err
	}
	identity.sum, err = hashSnapshotFile(ctx, handle, name, info, file, buffer)
	return identity, errors.Join(err, file.Close())
}

// Stream source files to avoid allocating an entire file for every capture or
// verification. The before-size bound still detects a file that grows mid-copy.
func hashSnapshotFile(ctx context.Context, root *os.Root, name string, before os.FileInfo, output io.Writer, buffer []byte) ([sha256.Size]byte, error) {
	var sum [sha256.Size]byte
	file, err := openSnapshotFile(root, name, before)
	if err != nil {
		return sum, err
	}
	defer file.Close()
	h := sha256.New()
	var dest io.Writer = h
	if output != nil {
		dest = io.MultiWriter(h, output)
	}
	reader := snapshotReader{ctx, io.LimitReader(file, before.Size()+1)}
	copied, err := io.CopyBuffer(dest, reader, buffer)
	if err != nil {
		return sum, err
	}
	after, err := file.Stat()
	if err != nil {
		return sum, err
	}
	if copied != before.Size() || after.Size() != before.Size() || after.Mode() != before.Mode() || !after.ModTime().Equal(before.ModTime()) {
		return sum, fmt.Errorf("file %q changed while capturing snapshot", name)
	}
	copy(sum[:], h.Sum(sum[:0]))
	return sum, nil
}

type snapshotReader struct {
	ctx context.Context
	io.Reader
}

func (r snapshotReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(p)
}

func requirementsFiles(ctx context.Context, root string) (files, skipped []string, base string, err error) {
	inside, gitErr := git(ctx, root, "rev-parse", "--is-inside-work-tree")
	if gitErr == nil && strings.TrimSpace(inside) == "true" {
		out, e := git(ctx, root, "ls-files", "-z", "--cached", "--others", "--exclude-standard")
		if e != nil {
			return nil, nil, "", e
		}
		for _, name := range nulList(out) {
			if requirementsExcluded(name, false) {
				skipped = append(skipped, name)
				continue
			}
			// Deleted tracked files are part of the current workspace's absence.
			if _, e = os.Lstat(filepath.Join(root, name)); os.IsNotExist(e) {
				continue
			} else if e != nil {
				return nil, nil, "", e
			}
			files = append(files, name)
		}
		ignored, e := git(ctx, root, "ls-files", "-z", "--others", "--ignored", "--exclude-standard", "--directory")
		if e != nil {
			return nil, nil, "", e
		}
		skipped = append(skipped, nulList(ignored)...)
		skipped = append(skipped, ".git/")
		if head, e := git(ctx, root, "rev-parse", "--verify", "HEAD"); e == nil {
			base = strings.TrimSpace(head)
		}
	} else {
		if ctx.Err() != nil {
			return nil, nil, "", ctx.Err()
		}
		if _, e := os.Lstat(filepath.Join(root, ".git")); e == nil {
			return nil, nil, "", fmt.Errorf("Git metadata exists but repository cannot be inspected: %w", gitErr)
		}
		var pathBytes int
		err = filepath.WalkDir(root, func(p string, d fs.DirEntry, e error) error {
			if e != nil {
				return e
			}
			if e = ctx.Err(); e != nil {
				return e
			}
			if p == root {
				return nil
			}
			name, e := filepath.Rel(root, p)
			if e != nil {
				return e
			}
			pathBytes += len(name)
			if pathBytes > maxGitOutput {
				return errors.New("source file list exceeds 16 MiB; choose a narrower project directory")
			}
			if requirementsExcluded(name, true) {
				if d.IsDir() {
					name += "/"
				}
				skipped = append(skipped, name)
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if !d.IsDir() {
				files = append(files, name)
			}
			return nil
		})
		if err != nil {
			return nil, nil, "", err
		}
	}
	sort.Strings(files)
	sort.Strings(skipped)
	return slices.Compact(files), slices.Compact(skipped), base, nil
}

func requirementsExcluded(name string, ordinaryFolder bool) bool {
	if runtimeConfig(name) || sensitivePath(name) {
		return true
	}
	for _, part := range strings.Split(filepath.ToSlash(name), "/") {
		// These directories may contain credentials or the service's own reports.
		switch part {
		case ".aws", ".ssh", ".gnupg", ".kube", ".local":
			return true
		}
		if ordinaryFolder {
			switch part {
			case "node_modules", ".venv", "venv", "__pycache__", ".cache", ".next", ".nuxt", ".turbo", "coverage", "dist", "build", "target", "bin", ".DS_Store":
				return true
			}
		}
	}
	return false
}
