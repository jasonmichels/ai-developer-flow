package implementation

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"developeragent/internal/runner"
)

// Reconciliation cannot sneak a rebuttal or withdrawn objection into an
// already-reviewed input. Changed responses require update and another review.
func sameReviewResponses(a, b []Response) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func reviewValidateResponses(findings []Finding, responses, previous []Response) error {
	known := map[string]bool{}
	for _, f := range findings {
		known[f.ID] = true
	}
	seen := map[string]bool{}
	for _, response := range responses {
		if !known[response.FindingID] || seen[response.FindingID] {
			return invalid("responses require unique known finding IDs")
		}
		seen[response.FindingID] = true
		if response.Disposition != "fixed" && response.Disposition != "rejected" && response.Disposition != "unresolved" {
			return invalid("disposition must be fixed, rejected or unresolved")
		}
		if strings.TrimSpace(response.Rationale) == "" || len(response.Rationale) > 64<<10 {
			return invalid("each response needs a bounded evidence rationale")
		}
	}
	for _, prior := range previous {
		if prior.Material && prior.Disposition == "unresolved" && !seen[prior.FindingID] {
			return invalid("an unresolved material coordinator response cannot be omitted")
		}
	}
	return nil
}

func (s *Service) verifyReviewArtifact(id string, a Attempt) error {
	if a.Review == nil || len(a.Review.Report) > 2<<20 {
		return invalid("missing or oversized review report")
	}
	path := filepath.Join(s.data, "artifacts", id, "claude-review-"+digest(a.Review.Report)+".md")
	if a.Artifact != path {
		return invalid("completed review artifact identity changed")
	}
	st, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() || st.Size() > 2<<20 {
		return invalid("review artifact is not a bounded regular file")
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if string(b) != a.Review.Report {
		return invalid("completed review artifact changed")
	}
	return nil
}

func (s *Service) Reconcile(ctx context.Context, in ReconcileInput) (Record, error) {
	return s.edit(ctx, in.ID, func(r *Record) error {
		if yes, e := replay(*r, "reconcile", in.RequestID, in); yes {
			return errReplay
		} else if e != nil {
			return e
		}
		if err := expected(*r, in.ExpectedRevision); err != nil {
			return err
		}
		p := current(*r)
		if p == nil || p.InputHash != in.InputHash {
			return invalid("endorsement must name the exact latest input_hash")
		}
		if r.Control == "running" {
			return invalid("wait for or cancel the active review before final handoff")
		}
		if err := reviewValidateResponses(r.Findings, in.Responses, r.Responses); err != nil {
			return err
		}
		if strings.TrimSpace(in.Summary) == "" || len(in.Summary) > 2<<20 {
			return invalid("a bounded final summary is required")
		}
		if in.UserOverride != "" && (strings.TrimSpace(in.UserOverride) == "" || len(in.UserOverride) > 64<<10) {
			return invalid("user override must be a bounded explicit instruction")
		}
		r.Blockers = s.checkBlockers(ctx, *r)
		if r.Control != "active" {
			r.Blockers = append(r.Blockers, "implementation control is "+r.Control+"; explicit continuation is required")
		}
		if err := s.fresh(ctx, *r); err != nil {
			r.Blockers = append(r.Blockers, "current source or contract is not verified: "+bounded(runner.Redact(err.Error()), 4096))
		}
		if _, err := s.prompt(*r); err != nil {
			r.Blockers = append(r.Blockers, "captured review rubric is not verified: "+bounded(runner.Redact(err.Error()), 4096))
		}
		var a Attempt
		if len(r.Attempts) > 0 {
			a = r.Attempts[len(r.Attempts)-1]
		}
		exactReview := a.Review != nil && a.Status == "reviewed" && a.InputHash == p.InputHash && a.Review.InputHash == p.InputHash
		if exactReview {
			if err := s.verifyReviewArtifact(r.ID, a); err != nil {
				exactReview = false
				r.Blockers = append(r.Blockers, "review evidence is not verified: "+bounded(runner.Redact(err.Error()), 4096))
			}
		}
		if !exactReview || !a.Review.Endorsed {
			r.Blockers = append(r.Blockers, "Claude has not endorsed this exact input")
		}
		if exactReview {
			// Inspect the immutable completed assessment too. This preserves the
			// gate for older records whose late findings missed the live ledger,
			// and for a contradictory endorsement with an open material issue.
			for _, finding := range a.Review.Findings {
				if finding.Material && finding.Status != "resolved" {
					r.Blockers = append(r.Blockers, "exact review retains unresolved material finding "+finding.ID)
				}
			}
		}
		exactResponses := sameReviewResponses(in.Responses, p.Responses)
		if !exactResponses {
			r.Blockers = append(r.Blockers, "responses differ from the reviewed candidate; update and review before ready")
		}
		if !in.CodexEndorsed {
			r.Blockers = append(r.Blockers, "The coordinator has not endorsed this exact input")
		}
		for _, f := range r.Findings {
			if f.Material && f.Status != "resolved" {
				r.Blockers = append(r.Blockers, "unresolved material finding "+f.ID)
			}
		}
		for _, response := range in.Responses {
			if response.Material && response.Disposition == "unresolved" {
				r.Blockers = append(r.Blockers, "unresolved material coordinator response "+response.FindingID)
			}
		}
		r.Responses = append([]Response(nil), in.Responses...)
		for i := range r.Responses {
			r.Responses[i].Rationale = runner.Redact(r.Responses[i].Rationale)
		}
		r.Summary = runner.Redact(in.Summary)
		r.EndorsedBy = ""
		r.CodexEndorsed, r.Error = "", ""
		if in.CodexEndorsed && exactResponses {
			r.EndorsedBy = s.Lead()
			r.CodexEndorsed = p.InputHash
		}
		switch {
		case in.UserOverride != "":
			r.Status = "overridden"
			r.Summary += "\n\nUser override (incomplete; not agent agreement): " + runner.Redact(in.UserOverride)
		case len(r.Blockers) != 0:
			r.Status = "unresolved"
		default:
			r.Status = "ready"
		}
		// Keep the complete evidence pointers and waived conditions reviewable.
		evidence, err := json.MarshalIndent(struct {
			Candidate *Candidate `json:"candidate"`
			Attempt   Attempt    `json:"review"`
			Findings  []Finding  `json:"findings"`
			Responses []Response `json:"responses"`
			Blockers  []string   `json:"blockers"`
		}{p, a, r.Findings, r.Responses, r.Blockers}, "", "  ")
		if err != nil {
			return err
		}
		body := fmt.Sprintf("# Implementation result\n\nOutcome: %s\nControl: %s\nInput: %s\nCandidate: %d\n\n%s\n\n## Evidence\n\n```json\n%s\n```\n", r.Status, r.Control, p.InputHash, p.Number, r.Summary, runner.Redact(string(evidence)))
		r.FinalArtifact, err = s.artifact(r.ID, "result", body)
		if err != nil {
			return err
		}
		remember(r, "reconcile", in.RequestID, in)
		return nil
	})
}
