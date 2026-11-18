package implementation

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"developeragent/internal/workspace"
)

const (
	reviewDiffLimit   = 32 << 20
	diffFileByteLimit = 64 << 20
	diffFileLineLimit = 1_000_000
)

type diffFileKind int

const (
	diffText diffFileKind = iota
	diffBinary
	diffLarge
)

var errDiffLimit = errors.New("unified diff exceeds its evidence limit")

type diffEntry struct {
	path, before, after string
	metadata            bool
}

// sourceDiff separates review presentation from source identity. Each summary
// names the exact before/after state; the bundle retains the full source.
func sourceDiff(ctx context.Context, before, after workspace.Snapshot) (string, error) {
	a, err := workspace.SnapshotManifest(ctx, before)
	if err != nil {
		return "", err
	}
	b, err := workspace.SnapshotManifest(ctx, after)
	if err != nil {
		return "", err
	}
	var entries []diffEntry
	for name, old := range a {
		if old != b[name] {
			entries = append(entries, diffEntry{path: name, before: old, after: b[name]})
		}
	}
	for name, current := range b {
		if _, ok := a[name]; !ok {
			entries = append(entries, diffEntry{path: name, after: current})
		}
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].path < entries[j].path })
	if before.BaseSHA != after.BaseSHA {
		entries = append(entries, diffEntry{path: "@base_commit", before: before.BaseSHA, after: after.BaseSHA, metadata: true})
	}
	if !slices.Equal(before.Skipped, after.Skipped) {
		entries = append(entries, diffEntry{path: "@omitted_evidence", before: hash(before.Skipped), after: hash(after.Skipped), metadata: true})
	}
	if len(entries) == 0 {
		return "", nil
	}
	return renderSourceDiff(ctx, before, after, entries, reviewDiffLimit)
}

func renderSourceDiff(ctx context.Context, before, after workspace.Snapshot, entries []diffEntry, limit int) (string, error) {
	// BSD and GNU diff both support this invocation, without relying on Git
	// repository discovery, configuration, attributes, or external drivers.
	diff, err := exec.LookPath("diff")
	if err != nil {
		return summarizeSourceDiff(before, after, entries, "The host unified diff tool is unavailable.", limit), nil
	}
	a, err := os.OpenRoot(before.Path)
	if err != nil {
		return "", err
	}
	defer a.Close()
	b, err := os.OpenRoot(after.Path)
	if err != nil {
		return "", err
	}
	defer b.Close()
	patchCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	out := diffOutput{limit: limit}
	for _, e := range entries {
		if err = patchCtx.Err(); err == nil {
			err = writeFileDiff(patchCtx, &out, diff, a, b, e)
		}
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		switch {
		case out.full || errors.Is(err, errDiffLimit):
			return summarizeSourceDiff(before, after, entries, "The unified patch exceeded the diff size budget.", limit), nil
		case patchCtx.Err() != nil:
			return summarizeSourceDiff(before, after, entries, "The unified patch exceeded the diff generation time budget.", limit), nil
		case err != nil:
			return "", err
		}
	}
	return out.String(), nil
}

func writeFileDiff(ctx context.Context, out *diffOutput, diff string, before, after *os.Root, e diffEntry) error {
	if err := writeDiffIdentity(out, e); err != nil || e.metadata {
		return err
	}
	oldHash, _, _ := strings.Cut(e.before, ":")
	newHash, _, _ := strings.Cut(e.after, ":")
	if oldHash == newHash {
		_, err := io.WriteString(out, "Executable mode changed; file content is unchanged.\n")
		return err
	}
	oldPath, oldLabel := os.DevNull, "/dev/null"
	newPath, newLabel := os.DevNull, "/dev/null"
	for _, src := range []struct {
		root        *os.Root
		side, state string
		path, label *string
	}{
		{before, "baseline", e.before, &oldPath, &oldLabel},
		{after, "source", e.after, &newPath, &newLabel},
	} {
		if src.state == "" {
			continue
		}
		kind, err := inspectDiffFile(ctx, src.root, e.path)
		if err != nil {
			return err
		}
		switch kind {
		case diffBinary:
			_, err = io.WriteString(out, "Binary change: inspect captured files; hashes above are exact.\n")
			return err
		case diffLarge:
			_, err = io.WriteString(out, "File exceeds the unified diff input budget; inspect the exact captured files.\n")
			return err
		}
		*src.path, err = filepath.Abs(filepath.Join(src.root.Name(), filepath.FromSlash(e.path)))
		if err != nil {
			return err
		}
		*src.label = diffLabel(src.side + "/" + e.path)
	}
	cmd := exec.CommandContext(ctx, diff, "-u", "-L", oldLabel, "-L", newLabel, oldPath, newPath)
	cmd.Env = []string{"LC_ALL=C"}
	cmd.Stdout = out
	err := cmd.Run()
	var exit *exec.ExitError
	if err != nil && (!errors.As(err, &exit) || exit.ExitCode() != 1) {
		return fmt.Errorf("generate unified diff for %q: %w", e.path, err)
	}
	return nil
}

// Cap each input to the native diff, which indexes lines in memory. Large or
// highly line-dense files still have complete source evidence in the bundle.
func inspectDiffFile(ctx context.Context, root *os.Root, name string) (diffFileKind, error) {
	info, err := root.Lstat(name)
	if err != nil {
		return diffBinary, err
	}
	if !info.Mode().IsRegular() {
		return diffBinary, fmt.Errorf("diff source %q is not a regular file", name)
	}
	if info.Size() > diffFileByteLimit {
		return diffLarge, nil
	}
	f, err := root.Open(name)
	if err != nil {
		return diffBinary, err
	}
	defer f.Close()
	in := bufio.NewReaderSize(f, 32<<10)
	lines := 0
	for {
		if in.Buffered() < utf8.UTFMax {
			if err = ctx.Err(); err != nil {
				return diffBinary, err
			}
		}
		r, size, err := in.ReadRune()
		if err != nil {
			if errors.Is(err, io.EOF) {
				return diffText, nil
			}
			return diffBinary, err
		}
		if r == 0 || r == utf8.RuneError && size == 1 {
			return diffBinary, nil
		}
		if r == '\n' {
			lines++
			if lines >= diffFileLineLimit {
				return diffLarge, nil
			}
		}
	}
}

func diffLabel(name string) string {
	if strings.IndexFunc(name, func(r rune) bool {
		return unicode.IsControl(r) || unicode.IsSpace(r) || r == '"' || r == '\\'
	}) >= 0 {
		return strconv.Quote(name)
	}
	return name
}

func writeDiffIdentity(w io.Writer, d diffEntry) error {
	kind := "diff"
	if d.metadata {
		kind = "metadata"
	}
	before, after := d.before, d.after
	if before == "" {
		before = "absent"
	}
	if after == "" {
		after = "absent"
	}
	_, err := fmt.Fprintf(w, "%s -- %s\nbefore %s\nafter %s\n", kind, diffLabel(d.path), before, after)
	return err
}

func summarizeSourceDiff(before, after workspace.Snapshot, entries []diffEntry, reason string, limit int) string {
	out := diffOutput{limit: limit}
	_, _ = fmt.Fprintf(&out, "%s The exact captured files remain available in baseline/ and source/.\n\n", reason)
	for _, e := range entries {
		if err := writeDiffIdentity(&out, e); err != nil {
			return fmt.Sprintf("%s The path inventory also exceeds the diff size budget. Read coverage.json and compare the complete baseline/ and source/ trees.\nBaseline %s\nSource %s\nChanged paths and metadata entries: %d\n", reason, before.Hash, after.Hash, len(entries))
		}
	}
	return out.String()
}

type diffOutput struct {
	buf   bytes.Buffer
	limit int
	full  bool
}

func (o *diffOutput) Write(p []byte) (int, error) {
	if len(p) > o.limit-o.buf.Len() {
		o.full = true
		return 0, errDiffLimit
	}
	return o.buf.Write(p)
}

func (o *diffOutput) String() string { return o.buf.String() }
