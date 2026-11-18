package workflow

import (
	"developeragent/internal/model"
	"fmt"
	"strings"
)

func handoffDraft(t model.Task) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n\nDraft only. Review the exact diff before committing, pushing, or creating a merge request.\n\n## Approved outcome\n", t.Title)
	for _, r := range t.Scope.Requirements {
		fmt.Fprintf(&b, "- %s: %s\n", r.ID, r.Text)
	}
	fmt.Fprintf(&b, "\n## Change\n%s\n\nBranch: `%s`\nBase: `%s`\nReviewed snapshot: `%s`\n\n## Executed validation\n", t.Plan.Summary, t.Branch, t.BaseSHA, t.SnapshotHash)
	for _, c := range t.Checks {
		fmt.Fprintf(&b, "- %s: exit %d, %d ms. Arguments: %q\n", c.Name, c.ExitCode, c.DurationMS, c.Argv)
	}
	fmt.Fprintf(&b, "\n## Independent review\n%s implemented; %s reviewed across %d rounds.\n\n## Acceptance evidence\n", t.Implementer, t.Reviewer, len(t.Reviews))
	for _, c := range t.Verification.Criteria {
		fmt.Fprintf(&b, "- %s — %s: %s\n", c.RequirementID, c.Status, c.Evidence)
	}
	b.WriteString("\n## Remaining risks\n")
	for _, r := range t.Verification.Risks {
		fmt.Fprintf(&b, "- %s\n", r)
	}
	if len(t.Reviews) > 0 {
		for _, f := range t.Reviews[len(t.Reviews)-1].Findings {
			if f.Status != "verified" {
				fmt.Fprintf(&b, "- %s (%s, %s): %s\n", f.ID, f.Severity, f.Status, f.Title)
			}
		}
	}
	if t.Simulated {
		b.WriteString("\nSIMULATED AGENTS: role labels exercise routing; no provider was called. Tests and Git worktree operations were real.\n")
	}
	return b.String()
}
