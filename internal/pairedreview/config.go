// Package pairedreview manages independent advisory opinions alongside the native
// Claude reviews. Its private state is independent of formal stage documents.
package pairedreview

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func canonical(project string) (string, error) {
	if project == "" {
		return "", errors.New("a project directory is required")
	}
	p, err := filepath.Abs(project)
	if err != nil {
		return "", err
	}
	p, err = filepath.EvalSymlinks(p)
	if err != nil {
		return "", err
	}
	st, err := os.Stat(p)
	if err != nil {
		return "", err
	}
	if !st.IsDir() {
		return "", errors.New("project must be a directory")
	}
	return filepath.Clean(p), nil
}
func token() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}
func marker(data, project string) string {
	return filepath.Join(data, "paired-review", "projects", fmt.Sprintf("%x", sha256.Sum256([]byte(project))))
}
func generation(data, project string) (string, error) {
	path := marker(data, project)
	st, e := os.Lstat(path)
	if os.IsNotExist(e) {
		return "", nil
	}
	if e != nil {
		return "", e
	}
	if !st.Mode().IsRegular() || st.Mode().Perm()&0077 != 0 || st.Size() != 33 {
		return "", errors.New("invalid private paired review setting")
	}
	b, e := os.ReadFile(path)
	if e != nil {
		return "", e
	}
	s := strings.TrimSpace(string(b))
	if len(s) != 32 || strings.Trim(s, "0123456789abcdef") != "" {
		return "", errors.New("invalid paired review generation")
	}
	return s, nil
}

// Configure keeps the opt-in out of the repository. A new generation on
// re-enable prevents previously accepted work from becoming eligible again.
func Configure(dataRoot, project, action string) (bool, error) {
	project, e := canonical(project)
	if e != nil {
		return false, e
	}
	path := marker(dataRoot, project)
	switch action {
	case "status":
		g, e := generation(dataRoot, project)
		return g != "", e
	case "disable":
		e = os.Remove(path)
		if os.IsNotExist(e) {
			e = nil
		}
		return false, e
	case "enable":
	default:
		return false, errors.New("expected enable, disable or status")
	}
	if g, e := generation(dataRoot, project); e != nil || g != "" {
		return g != "", e
	}
	dir := filepath.Dir(path)
	if e = os.MkdirAll(dir, 0700); e != nil {
		return false, e
	}
	g, e := token()
	if e != nil {
		return false, e
	}
	tmp, e := os.CreateTemp(dir, ".enable-")
	if e != nil {
		return false, e
	}
	defer os.Remove(tmp.Name())
	_, e = fmt.Fprintln(tmp, g)
	ce := tmp.Close()
	if e != nil {
		return false, e
	}
	if ce != nil {
		return false, ce
	}
	if e = os.Link(tmp.Name(), path); e != nil && !os.IsExist(e) {
		return false, e
	}
	actual, e := generation(dataRoot, project)
	return actual != "", e
}
