package skills

import (
	"crypto/sha256"
	"fmt"
	"strings"
	"testing"
)

func TestCanonicalRequirementsSkillPreserved(t *testing.T) {
	// These are the supplied handoff ZIP's exact bytes, not regenerated content.
	want := map[string]string{
		"requirements-review/SKILL.md":                      "ba60667a33d4881ce65584b06e1e227f9ec5a7d84e8919505a2dc242e4c6b170",
		"requirements-review/references/review-template.md": "5a45cf76aa8d5d6b4b2d9d55d2816e5b751cca94b36ae42b588cc0b248e19999",
	}
	for path, expected := range want {
		body, err := FS.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if actual := fmt.Sprintf("%x", sha256.Sum256(body)); actual != expected {
			t.Errorf("canonical handoff file %s changed: got %s, want %s", path, actual, expected)
		}
	}
}

func TestReadIncludesCanonicalOutputTemplate(t *testing.T) {
	text, err := Read("requirements-review")
	if err != nil {
		t.Fatal(err)
	}
	template, err := FS.ReadFile("requirements-review/references/review-template.md")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text, string(template)) {
		t.Fatal("provider prompt is missing the canonical output template")
	}
	for _, name := range []string{"", "../requirements-review", "/requirements-review", "unknown"} {
		if _, err := Read(name); err == nil {
			t.Errorf("accepted nonexistent or invalid skill %q", name)
		}
	}
}

func TestWorkflowSkillsIncludeTheirReferences(t *testing.T) {
	for _, tc := range []struct{ name, reference string }{
		{"plan-review", "review-template.md"},
		{"engineering-plan", "plan-template.md"},
		{"code-review", "review-template.md"},
		{"engineering-implementation", "handoff-template.md"},
	} {
		text, err := Read(tc.name)
		if err != nil {
			t.Fatal(err)
		}
		template, err := FS.ReadFile(tc.name + "/references/" + tc.reference)
		if err != nil || !strings.Contains(text, string(template)) {
			t.Fatal("workflow skill is missing its bundled template", tc.name, err)
		}
	}
}
