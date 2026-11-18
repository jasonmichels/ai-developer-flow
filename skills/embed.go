// Package skills embeds the canonical workflow instructions in the local binary.
package skills

import (
	"embed"
	"fmt"
	"io/fs"
	"sort"
	"strings"
)

// FS contains the same skill documents referenced by Codex and Claude Code.
//
//go:embed */SKILL.md requirements-review/references/*.md plan-review/references/*.md engineering-plan/references/*.md engineering-implementation/references/*.md code-review/references/*.md
var FS embed.FS

// Read returns a skill and its bundled references, preserving their text.
func Read(name string) (string, error) {
	if name == "" || strings.ContainsAny(name, `/\\.`) {
		return "", fmt.Errorf("invalid skill name %q", name)
	}
	b, err := FS.ReadFile(name + "/SKILL.md")
	if err != nil {
		return "", fmt.Errorf("read skill %s: %w", name, err)
	}
	result := string(b)
	refs, err := fs.Glob(FS, name+"/references/*.md")
	if err != nil {
		return "", err
	}
	sort.Strings(refs)
	for _, path := range refs {
		reference, err := FS.ReadFile(path)
		if err != nil {
			return "", err
		}
		result += "\n\n--- Reference: " + path + " ---\n\n" + string(reference)
	}
	return result, nil
}
