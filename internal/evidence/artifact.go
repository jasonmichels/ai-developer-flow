// Package evidence provides the shared immutable artifact writer. Stage policy
// and durable record identities remain owned by their respective services.
package evidence

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// ErrChanged means an existing content-addressed artifact no longer contains
// the bytes named by its hash. It must never be silently repaired or replaced.
var ErrChanged = errors.New("immutable artifact has changed")

// WriteArtifact preserves the established artifacts/<id>/<kind>-<sha256>.md
// layout, owner-private modes and exclusive-create semantics used by both
// requirements and planning. A duplicate write verifies the existing bytes.
func WriteArtifact(data, id, kind, body string) (string, error) {
	for _, part := range []string{id, kind} {
		if part == "" || part == "." || part == ".." || strings.ContainsAny(part, "/\\\x00\r\n") {
			return "", errors.New("invalid artifact identity")
		}
	}
	dir := filepath.Join(data, "artifacts", id)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(body))
	path := filepath.Join(dir, kind+"-"+hex.EncodeToString(sum[:])+".md")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if errors.Is(err, os.ErrExist) {
		st, statErr := os.Lstat(path)
		if statErr != nil || !st.Mode().IsRegular() {
			return "", ErrChanged
		}
		existing, readErr := os.ReadFile(path)
		if readErr != nil || string(existing) != body {
			return "", ErrChanged
		}
		return path, nil
	}
	if err != nil {
		return "", err
	}
	_, writeErr := f.WriteString(body)
	syncErr := f.Sync()
	closeErr := f.Close()
	if err = errors.Join(writeErr, syncErr, closeErr); err != nil {
		return "", err
	}
	return path, nil
}
