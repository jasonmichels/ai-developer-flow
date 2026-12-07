package implementation

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"strings"

	"developeragent/internal/runner"
)

const checkInputByteLimit = 64 << 20

// InputScope is an explicit applicability assertion, not a guess inferred from
// arbitrary command text. Unsupported external state cannot establish a pass.
func validateCheckInputs(spec CheckSpec) error {
	switch spec.InputScope {
	case "source", "unavailable":
		if len(spec.InputFiles) != 0 {
			return invalid("source/unavailable input scope cannot include external fingerprint files")
		}
	case "files":
		if len(spec.InputFiles) == 0 || len(spec.InputFiles) > 128 {
			return invalid("files input scope requires 1 to 128 explicit nonsecret input files")
		}
		seen := map[string]bool{}
		for _, path := range spec.InputFiles {
			if len(path) == 0 || len(path) > 4096 || strings.ContainsAny(path, "\x00\r\n\\") || filepath.Clean(path) != path || path == "." || path == ".." || strings.HasPrefix(path, ".."+string(filepath.Separator)) {
				return invalid("check input paths must be explicit clean paths; use an absolute path for inputs outside the project")
			}
			if seen[path] || sensitiveCheckInput(path) {
				return invalid("duplicate or credential-bearing check input path is not allowed")
			}
			seen[path] = true
		}
	default:
		return invalid("check input_scope must explicitly be source, files or unavailable")
	}
	return nil
}

// Fingerprints never retain source bytes or credential payloads. Reject known
// credential locations before opening, including paths reached through a
// directory alias, and reject recognized secrets in otherwise ordinary files.
func sensitiveCheckInput(path string) bool {
	for _, component := range strings.Split(filepath.ToSlash(path), "/") {
		name := strings.ToLower(component)
		switch name {
		case ".aws", ".ssh", ".gnupg", ".kube", ".npmrc", ".pypirc", ".netrc", "credentials", "credentials.json", ".credentials.json", "tokens.json", "token", "secrets", "secrets.json", "secrets.yaml", "secrets.yml", "id_rsa", "id_ed25519", "keychains":
			return true
		}
		if name == ".env" || strings.HasPrefix(name, ".env.") || strings.HasSuffix(name, ".pem") || strings.HasSuffix(name, ".key") || strings.HasSuffix(name, ".keychain") || strings.HasSuffix(name, ".keychain-db") {
			return true
		}
	}
	return strings.Contains(strings.ToLower(filepath.ToSlash(path)), "/.config/gcloud/") || runner.Redact(path) != path
}

func fingerprintCheckInputs(ctx context.Context, repository string, spec CheckSpec) (map[string]string, error) {
	if err := validateCheckInputs(spec); err != nil {
		return nil, err
	}
	if spec.InputScope == "unavailable" {
		return nil, invalid("check depends on unsupported or unavailable external state; report unavailable instead of claiming an applicable pass")
	}
	if spec.InputScope == "source" {
		return map[string]string{}, ctx.Err()
	}
	// Two complete captures detect changes between individual files as well as
	// changes while reading each file. This is observational, not a global lock.
	first, err := fingerprintCheckInputPass(ctx, repository, spec.InputFiles)
	if err != nil {
		return nil, err
	}
	second, err := fingerprintCheckInputPass(ctx, repository, spec.InputFiles)
	if err != nil {
		return nil, err
	}
	if !maps.Equal(first, second) {
		return nil, invalid("non-source inputs changed while capturing their fingerprints")
	}
	return first, nil
}

func fingerprintCheckInputPass(ctx context.Context, repository string, paths []string) (map[string]string, error) {
	result := map[string]string{}
	var total int64
	for _, path := range paths {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !filepath.IsAbs(path) {
			path = filepath.Join(repository, path)
		}
		parent, err := filepath.EvalSymlinks(filepath.Dir(path))
		if err != nil {
			return nil, invalid("non-source check input parent is unavailable")
		}
		canonical := filepath.Join(parent, filepath.Base(path))
		if sensitiveCheckInput(canonical) {
			return nil, invalid("non-source input resolves into a credential location")
		}
		if _, exists := result[canonical]; exists {
			return nil, invalid("multiple input paths identify the same non-source file")
		}
		fingerprint, size, err := fingerprintCheckFile(ctx, canonical, checkInputByteLimit-total)
		if err != nil {
			return nil, err
		}
		total += size
		result[canonical] = fingerprint
	}
	return result, nil
}

func fingerprintCheckFile(ctx context.Context, path string, remaining int64) (string, int64, error) {
	if err := ctx.Err(); err != nil {
		return "", 0, err
	}
	before, err := os.Lstat(path)
	if err != nil {
		return "", 0, invalid("non-source check input is unavailable")
	}
	if !before.Mode().IsRegular() {
		return "", 0, invalid("non-source check inputs must be regular files; symlinks and special files are not followed")
	}
	if before.Size() > remaining {
		return "", 0, invalid("non-source check inputs exceed the combined 64 MiB fingerprint limit")
	}
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return "", 0, err
	}
	defer root.Close()
	f, err := root.Open(filepath.Base(path))
	if err != nil {
		return "", 0, invalid("non-source check input could not be opened safely")
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !opened.Mode().IsRegular() || !os.SameFile(before, opened) {
		return "", 0, invalid("non-source check input changed before reading")
	}
	b, err := io.ReadAll(io.LimitReader(f, remaining+1))
	if err != nil {
		return "", 0, err
	}
	if int64(len(b)) > remaining {
		return "", 0, invalid("non-source check inputs exceed the combined 64 MiB fingerprint limit")
	}
	if err = ctx.Err(); err != nil {
		return "", 0, err
	}
	after, err := os.Lstat(path)
	if err != nil || !after.Mode().IsRegular() || !os.SameFile(before, after) || before.Size() != after.Size() || before.ModTime() != after.ModTime() || before.Mode() != after.Mode() || int64(len(b)) != after.Size() {
		return "", 0, invalid("non-source check input changed while reading")
	}
	if runner.Redact(string(b)) != string(b) {
		return "", 0, invalid("non-source input contains recognized credentials; no fingerprint payload was retained")
	}
	return fmt.Sprintf("%x:%o", sha256.Sum256(b), after.Mode().Perm()), int64(len(b)), nil
}

// checkInputBlocker is called for every reuse/readiness decision, even if the
// captured source hash has not changed. The operation must prove identical
// inputs before and after execution, and those inputs must still be current.
func checkInputBlocker(ctx context.Context, repository string, spec CheckSpec, operation Operation) error {
	if operation.InputError != "" {
		return invalid("non-source verification inputs were unavailable: " + bounded(runner.Redact(operation.InputError), 4096))
	}
	if !maps.Equal(operation.InputBefore, operation.InputAfter) {
		return invalid("non-source inputs changed during verification")
	}
	current, err := fingerprintCheckInputs(ctx, repository, spec)
	if err != nil {
		return err
	}
	if !maps.Equal(current, operation.InputBefore) {
		return invalid("non-source verification input fingerprints are missing or stale")
	}
	return nil
}
