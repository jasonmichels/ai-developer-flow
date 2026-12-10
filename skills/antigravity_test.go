package skills

import (
	"bytes"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestAntigravitySkillFiles(t *testing.T) {
	names := []string{"ask-claude", "code-review", "dual-agent-review", "engineering-implementation", "engineering-lead", "engineering-plan", "engineering-requirements", "engineering-verification", "engineering-workflow", "implementation-plan", "plan-review", "requirements-review"}
	var seen []string
	refPath := regexp.MustCompile(`references/[a-z0-9-]+\.md`)
	err := fs.WalkDir(FS, ".", func(file string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		b, err := AntigravityFile(file)
		if err != nil {
			return err
		}
		if len(b) == 0 {
			t.Errorf("empty %s", file)
		}
		if path.Base(file) != "SKILL.md" {
			return nil
		}
		dir := path.Dir(file)
		seen = append(seen, dir)
		text := string(b)
		if !strings.HasPrefix(text, "---\nname: "+dir+"\ndescription: ") || !strings.Contains(text, "\n---\n\n# ") {
			t.Errorf("%s lost its skill frontmatter or title", file)
		}
		for _, match := range refPath.FindAllString(text, -1) {
			ref, err := AntigravityFile(path.Join(dir, match))
			if err != nil || len(ref) == 0 {
				t.Errorf("%s references unavailable %s: %v", file, match, err)
			}
			bundle, err := ReadForHost(dir, "antigravity")
			if err != nil || !strings.Contains(bundle, string(ref)) {
				t.Errorf("server and installed %s use different references: %v", file, err)
			}
		}
		if strings.Contains(text, "Codex conversation") || strings.Contains(text, "native Codex tools") || strings.Contains(text, "Reconcile in Codex") || strings.Contains(text, "`engineer setup --user`") {
			t.Errorf("%s instructs Antigravity to operate as Codex or install the wrong client", file)
		}
		return nil
	})
	if err != nil || !slices.Equal(seen, names) {
		t.Fatalf("Antigravity skill catalog = %v, %v", seen, err)
	}
	for _, badPath := range []string{"", "/ask-claude/SKILL.md", "../ask-claude/SKILL.md", "fake/SKILL.md", "code-review/references/missing.md"} {
		if _, err := AntigravityFile(badPath); err == nil {
			t.Errorf("accepted unavailable skill path %q", badPath)
		}
	}
	if _, err := ReadForHost("ask-claude", "unknown"); err == nil {
		t.Error("unknown host accepted")
	}
}

func TestCrossHostStageRoutingAndRoles(t *testing.T) {
	for _, tc := range []struct {
		skill    string
		requires []string
	}{
		{"engineering-workflow", []string{"workflow_find", "assessment_host", "endorsed_by", "author"}},
		{"engineering-requirements", []string{"stage `requirements`", "legacy field `codex_assessment`", "assessment_host", "reconciled_by"}},
		{"engineering-plan", []string{"stage `plan`", "legacy field `codex_endorsed`", "endorsed_by", "author"}},
		{"engineering-implementation", []string{"stage `implementation`", "legacy fields `codex_findings` and `codex_endorsed`", "endorsed_by", "author"}},
	} {
		for _, host := range []string{"codex", "antigravity"} {
			t.Run(tc.skill+"/"+host, func(t *testing.T) {
				doc, err := ReadForHost(tc.skill, host)
				if err != nil {
					t.Fatal(err)
				}
				for _, required := range append(tc.requires, "developeragent_requirements", "Codex-led attempt asks Neon High", "Antigravity-led attempt asks Codex", "Claude performs the formal review", "older Codex installations exposing only `neon_status`", "Historical lead positions from before host attribution belong to `codex`") {
					if !strings.Contains(doc, required) {
						t.Errorf("missing %q", required)
					}
				}
				// The status tool and recorded provider are the same across hosts.
				for _, shared := range []string{"use `advisory_status`", "Label the advisory with the returned `provider`"} {
					if n := strings.Count(doc, shared); n != 1 {
						t.Errorf("got %d copies of %q", n, shared)
					}
				}
				if tc.skill == "engineering-implementation" && !strings.Contains(doc, "Set `author` to `"+host+"`") {
					t.Error("new findings missing current host attribution")
				}
				if tc.skill == "engineering-workflow" && host == "antigravity" && !strings.Contains(doc, "/engineering-workflow") {
					t.Error("missing Antigravity skill invocation")
				}
			})
		}
	}
}

func TestAntigravityRubricsAndConsultation(t *testing.T) {
	for _, name := range []string{"code-review", "plan-review"} {
		doc, err := ReadForHost(name, "antigravity")
		if err != nil || !strings.Contains(doc, "Gemini's") || !strings.Contains(doc, "formal Claude runner") || strings.Contains(doc, "Codex") || !strings.Contains(doc, "input_hash") {
			t.Errorf("%s lacks direct or formal reviewer attribution: %v", name, err)
		}
	}
	for _, name := range []string{"dual-agent-review", "engineering-lead", "engineering-verification", "implementation-plan"} {
		// This repository exposes these four canonical rubrics through .agents/skills.
		// Their task ownership must be unambiguous even when a local skill wins.
		raw, _ := FS.ReadFile(name + "/SKILL.md")
		b, err := AntigravityFile(name + "/SKILL.md")
		if err != nil || !bytes.Equal(raw, b) || !bytes.Contains(b, []byte("separate `engineer` application")) {
			t.Errorf("ambiguous platform assignment in %s: %v", name, err)
		}
	}
	consult, err := ReadForHost("ask-claude", "antigravity")
	if err != nil || !strings.Contains(consult, "/ask-claude") || !strings.Contains(consult, "consult_start") || !strings.Contains(consult, "separate from requirements gates") || strings.Contains(consult, "advisory_status") {
		t.Error("standalone consultation incorrectly routed", err)
	}
	canonical, _ := Read("requirements-review")
	shared, err := ReadForHost("requirements-review", "antigravity")
	if err != nil || shared != canonical {
		t.Error("hash-pinned requirements rubric must remain identical for both hosts", err)
	}
}
