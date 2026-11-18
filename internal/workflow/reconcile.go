package workflow

import "developeragent/internal/model"

// A new finding is never pre-verified. Unresolved findings cannot disappear or
// lose their material severity when the reviewer changes its wording/status.
func reconcileReview(out *model.Review, history []model.Review) {
	previous := map[string]model.Finding{}
	if len(history) > 0 {
		for _, f := range history[len(history)-1].Findings {
			previous[f.ID] = f
		}
	}
	present := map[string]bool{}
	rank := map[string]int{"suggestion": 1, "low": 2, "medium": 3, "high": 4, "critical": 5}
	for i := range out.Findings {
		f := &out.Findings[i]
		present[f.ID] = true
		old, exists := previous[f.ID]
		if !exists {
			f.Status = "open"
			continue
		}
		if old.Status != "verified" && rank[old.Severity] > rank[f.Severity] {
			f.Severity = old.Severity
		}
	}
	if len(history) > 0 {
		for _, f := range history[len(history)-1].Findings {
			if !present[f.ID] && f.Status != "verified" {
				f.Status = "open"
				f.Response = "Reviewer omitted this unresolved prior finding; it remains open"
				out.Findings = append(out.Findings, f)
			}
		}
	}
}
