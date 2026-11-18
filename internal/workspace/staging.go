package workspace

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Stage is a per-invocation copy. Provider descendants never receive a write
// grant for the published task worktree. The caller holds its task writer lock.
// Detached processes therefore cannot alter a published candidate after a run.
type Stage struct {
	Path           string
	source         string
	baseline       map[string]stageFile
	root           *os.Root
	sourceRoot     *os.Root
	identity       fs.FileInfo
	sourceIdentity fs.FileInfo
}
type stageFile struct {
	Data         []byte
	Mode         fs.FileMode
	OriginalMode fs.FileMode
	Hash         [32]byte
}

const stageLimit = 64 << 20

func (m *Manager) PrepareStage(ctx context.Context, source string) (*Stage, error) {
	source, err := filepath.EvalSymlinks(source)
	if err != nil {
		return nil, err
	}
	sourceRoot, err := os.OpenRoot(source)
	if err != nil {
		return nil, err
	}
	sourceIdentity, err := sourceRoot.Stat(".")
	if err != nil {
		sourceRoot.Close()
		return nil, err
	}
	keepSource := false
	defer func() {
		if !keepSource {
			sourceRoot.Close()
		}
	}()
	baseline, err := readTrackedStage(ctx, source, sourceRoot)
	if err != nil {
		return nil, err
	}
	root, err := filepath.Abs(filepath.Join(m.Root, "staging"))
	if err != nil {
		return nil, err
	}
	if err = os.MkdirAll(root, 0700); err != nil {
		return nil, err
	}
	path, err := os.MkdirTemp(root, "run-")
	if err != nil {
		return nil, err
	}
	handle, err := os.OpenRoot(path)
	if err != nil {
		os.Remove(path)
		return nil, err
	}
	identity, err := handle.Stat(".")
	if err != nil {
		handle.Close()
		os.Remove(path)
		return nil, err
	}
	stage := &Stage{Path: path, source: source, baseline: baseline, root: handle, sourceRoot: sourceRoot, identity: identity, sourceIdentity: sourceIdentity}
	keepSource = true
	for name, f := range baseline {
		p := filepath.Join(path, name)
		if err = os.MkdirAll(filepath.Dir(p), 0700); err == nil {
			err = os.WriteFile(p, f.Data, f.Mode)
		}
		if err != nil {
			stage.Close()
			return nil, err
		}
	}
	return stage, nil
}
func (s *Stage) Close() error {
	if s.root == nil {
		return nil
	}
	root := s.root
	s.root = nil
	_ = root.Chmod(".", 0700)
	walkErr := fs.WalkDir(root.FS(), ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return root.Chmod(name, 0700)
		}
		return nil
	})
	entries, readErr := fs.ReadDir(root.FS(), ".")
	var removeErr error
	for _, entry := range entries {
		removeErr = errors.Join(removeErr, root.RemoveAll(entry.Name()))
	}
	closeErr := root.Close()
	if s.sourceRoot != nil {
		closeErr = errors.Join(closeErr, s.sourceRoot.Close())
		s.sourceRoot = nil
	}
	if info, err := os.Lstat(s.Path); err == nil && (info.Mode()&os.ModeSymlink != 0 || os.SameFile(info, s.identity)) {
		removeErr = errors.Join(removeErr, os.Remove(s.Path))
	}
	return errors.Join(walkErr, readErr, removeErr, closeErr)
}
func rootIdentity(path string, identity fs.FileInfo) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || !os.SameFile(info, identity) {
		return errors.New("staging or task root was replaced; refusing publication")
	}
	return nil
}
func (s *Stage) intact() error {
	if s.root == nil || s.sourceRoot == nil {
		return errors.New("stage is closed")
	}
	if err := rootIdentity(s.Path, s.identity); err != nil {
		return err
	}
	return rootIdentity(s.source, s.sourceIdentity)
}

func readTrackedStage(ctx context.Context, source string, root *os.Root) (map[string]stageFile, error) {
	list, err := git(ctx, source, "ls-files", "-z", "--cached", "--others", "--exclude-standard")
	if err != nil {
		return nil, err
	}
	names := []string{}
	for _, name := range nulList(list) {
		if runtimeConfig(name) || sensitivePath(name) {
			continue
		}
		names = append(names, name)
	}
	return readStageFiles(ctx, root, names, true)
}
func readCandidateStage(ctx context.Context, root *os.Root) (map[string]stageFile, error) {
	names := []string{}
	err := fs.WalkDir(root.FS(), ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err = ctx.Err(); err != nil {
			return err
		}
		if name == "." {
			return nil
		}
		if runtimeConfig(name) || sensitivePath(name) {
			return fmt.Errorf("candidate changed a sensitive/runtime path %q", name)
		}
		if d.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("candidate contains symlink %q", name)
		}
		if !d.IsDir() {
			if !d.Type().IsRegular() {
				return fmt.Errorf("candidate contains non-regular file %q", name)
			}
			names = append(names, name)
		}
		if len(names) > 100000 {
			return errors.New("candidate has too many files")
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return readStageFiles(ctx, root, names, false)
}
func readStageFiles(ctx context.Context, root *os.Root, names []string, allowMissing bool) (map[string]stageFile, error) {
	var err error
	files := map[string]stageFile{}
	var total int64
	for _, name := range names {
		if err = ctx.Err(); err != nil {
			return nil, err
		}
		if _, ok := files[name]; ok {
			continue
		}
		if err = safeRootFile(root, name); err != nil {
			return nil, err
		}
		info, er := root.Lstat(name)
		if allowMissing && os.IsNotExist(er) {
			continue
		}
		if er != nil {
			return nil, er
		}
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("non-regular source path %q", name)
		}
		if info.Size() > stageLimit-total {
			return nil, errors.New("per-run source copy exceeds 64 MiB; narrow the repository")
		}
		f, er := root.Open(name)
		if er != nil {
			return nil, er
		}
		actual, er := f.Stat()
		if er != nil || !actual.Mode().IsRegular() {
			f.Close()
			return nil, fmt.Errorf("source file changed type while reading %q", name)
		}
		data, er := io.ReadAll(io.LimitReader(f, stageLimit-total+1))
		f.Close()
		if er != nil {
			return nil, er
		}
		total += int64(len(data))
		if total > stageLimit {
			return nil, errors.New("per-run source copy exceeds 64 MiB")
		}
		mode := fs.FileMode(0600)
		if actual.Mode()&0111 != 0 {
			mode = 0700
		}
		files[name] = stageFile{Data: data, Mode: mode, OriginalMode: actual.Mode().Perm(), Hash: sha256.Sum256(data)}
	}
	return files, nil
}
func sameStage(a, b map[string]stageFile) bool {
	if len(a) != len(b) {
		return false
	}
	for name, old := range a {
		v, ok := b[name]
		if !ok || old.Hash != v.Hash || old.Mode != v.Mode || old.OriginalMode != v.OriginalMode {
			return false
		}
	}
	return true
}

// Unchanged validates checks against the source they were given. Check output
// files must be explicitly outside source or git-ignored; generated files are
// discarded, and source mutations are reported as failed verification.
func (s *Stage) Unchanged(ctx context.Context) error {
	if err := s.intact(); err != nil {
		return err
	}
	current, err := readCandidateStage(ctx, s.root)
	if err != nil {
		return err
	}
	// Build outputs are not copied back. Existing source files must be identical;
	// test tools may create ordinary new output files in their disposable stage.
	for name, old := range s.baseline {
		v, ok := current[name]
		if !ok || v.Hash != old.Hash || v.Mode != old.Mode {
			return fmt.Errorf("verification command modified staged source %q; candidate was not changed", name)
		}
	}
	return nil
}

// Publish captures candidate bytes into host memory before touching the task
// worktree. Even if a detached child later writes its staging directory, it has
// no access to these captured bytes or the published worktree.
func (s *Stage) Publish(ctx context.Context) error {
	if err := s.intact(); err != nil {
		return err
	}
	candidate, err := readCandidateStage(ctx, s.root)
	if err != nil {
		return err
	}
	again, err := readCandidateStage(ctx, s.root)
	if err != nil {
		return err
	}
	if !sameStage(candidate, again) {
		return errors.New("candidate changed during capture; no source was published")
	}
	if err = s.intact(); err != nil {
		return err
	}
	current, err := readTrackedStage(ctx, s.source, s.sourceRoot)
	if err != nil {
		return err
	}
	if !sameStage(s.baseline, current) {
		return errors.New("task worktree changed during model execution; no source was published")
	}
	if err = s.intact(); err != nil {
		return err
	}
	root := s.sourceRoot
	names := make([]string, 0, len(candidate))
	for name := range candidate {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if err = ctx.Err(); err != nil {
			return err
		}
		v := candidate[name]
		if old, ok := s.baseline[name]; ok && old.Hash == v.Hash && old.Mode == v.Mode {
			continue
		}
		if err = safeRootFile(root, name); err != nil {
			return err
		}
		if err = root.MkdirAll(filepath.Dir(name), 0700); err != nil {
			return err
		}
		publishMode := v.Mode
		if old, exists := s.baseline[name]; exists {
			publishMode = old.OriginalMode
			if v.Mode&0111 != 0 {
				publishMode |= (old.OriginalMode & 0444) >> 2
			} else {
				publishMode &^= 0111
			}
		}
		f, er := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, publishMode)
		if er != nil {
			return er
		}
		_, er = f.Write(v.Data)
		if er == nil {
			er = f.Chmod(publishMode)
		}
		closeErr := f.Close()
		if er != nil {
			return er
		}
		if closeErr != nil {
			return closeErr
		}
	}
	for name := range s.baseline {
		if _, ok := candidate[name]; ok {
			continue
		}
		if err = ctx.Err(); err != nil {
			return err
		}
		if err = safeRootFile(root, name); err != nil {
			return err
		}
		if err = root.Remove(name); err != nil {
			return err
		}
	}
	return nil
}

func safeRootFile(root *os.Root, name string) error {
	if name == "" || name == "." || filepath.IsAbs(name) || filepath.Clean(name) != name || name == ".." || strings.HasPrefix(name, "../") || strings.Contains(name, "\\") {
		return fmt.Errorf("unsafe path %q", name)
	}
	prefix := ""
	for _, part := range strings.Split(name, "/") {
		prefix = filepath.Join(prefix, part)
		info, err := root.Lstat(prefix)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("symlink path %q", name)
		}
	}
	return nil
}
