package skills

import (
	"fmt"
	"strings"
)

// AntigravityFile renders a canonical embedded path for installation in Antigravity.
// References and host-independent rubrics use the same bytes in both installations.
func AntigravityFile(path string) ([]byte, error) {
	raw, err := FS.ReadFile(path)
	if err != nil {
		return nil, err
	}
	doc := string(raw)
	switch path {
	case "engineering-workflow/SKILL.md", "engineering-requirements/SKILL.md", "engineering-plan/SKILL.md", "engineering-implementation/SKILL.md":
		lead, paired, ok := strings.Cut(doc, "\n## Paired project reviews\n")
		if !ok {
			return nil, fmt.Errorf("missing paired review instructions in %s", path)
		}
		lead = antigravityLead.Replace(lead)
		if path == "engineering-workflow/SKILL.md" {
			lead = afterTitle(lead, "Start with `/engineering-workflow` followed by the ticket or a request to resume saved work. Use `/ask-claude` for a standalone question.")
		}
		// Both clients report the provider saved with each attempt, including
		// attempts started by the other client. Keep that section identical.
		doc = lead + "\n## Paired project reviews\n" + paired
	case "ask-claude/SKILL.md":
		doc = afterTitle(antigravityLead.Replace(doc), "Use `/ask-claude` followed by your question to consult Claude from Antigravity.")
	case "code-review/SKILL.md", "plan-review/SKILL.md":
		// This rubric can be read by Claude as part of a formal review, or by
		// Gemini when a user asks for a standalone second opinion in Antigravity.
		doc = strings.NewReplacer(
			"The current Codex conversation", "The lead conversation",
			"Codex's behalf", "the lead's behalf",
			"Codex-origin", "lead-origin",
			"Codex rejections", "rejections from the lead",
			"Codex disagrees", "the lead disagrees",
			"Return only the caller's structured JSON object", "For a formal Claude review, return only the caller's structured JSON object",
		).Replace(doc)
		doc = afterTitle(doc, "For a direct review in Antigravity, apply the rubric to the supplied evidence and label your assessment as Gemini's. If this chat authored the work, disclose that. Only a review returned by the formal Claude runner can supply Claude's findings or endorsement. Use the formal response schema below when the caller requests that schema.")
	default:
		return raw, nil
	}
	return []byte(doc), nil
}

var antigravityLead = strings.NewReplacer(
	"Set `author` to `codex`", "Set `author` to `antigravity`",
	"a Codex", "an Antigravity",
	"Codex", "Antigravity",
	"engineer setup --user`", "engineer setup --user --antigravity`",
)

// Insert the host's instructions after the Markdown title, retaining frontmatter.
func afterTitle(doc, instructions string) string {
	front, titleAndBody, found := strings.Cut(doc, "\n# ")
	if !found {
		return doc
	}
	title, body, _ := strings.Cut(titleAndBody, "\n")
	return front + "\n# " + title + "\n\n" + instructions + "\n" + body
}
