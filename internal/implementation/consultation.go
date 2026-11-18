package implementation

import (
	"context"
	"encoding/json"
	"os"

	"developeragent/internal/planning"
	"developeragent/internal/workspace"
)

const (
	candidateDiffFile = "diff.md"
	inlineDiffLimit   = 256 << 10
)

// ConsultationRecord resolves the saved candidate and its own contract epoch.
// Reading historical evidence never recaptures live source or changes review
// state. The returned contract is context, not proof of current agreement.
func (s *Service) ConsultationRecord(ctx context.Context, id string) (Record, planning.Contract, error) {
	r, err := s.load(ctx, id)
	if err != nil {
		return r, planning.Contract{}, err
	}
	p := current(r)
	if p == nil {
		return r, r.Contract, workspace.VerifyRequirementsSnapshot(ctx, r.Baseline)
	}
	if err := s.verifyCandidate(r, *p); err != nil {
		return r, planning.Contract{}, err
	}
	if err := workspace.VerifyRequirementsSnapshot(ctx, p.Snapshot); err != nil {
		return r, planning.Contract{}, err
	}
	if hash(r.Contract) == p.ContractHash {
		return r, r.Contract, nil
	}
	for _, epoch := range r.Epochs {
		if hash(epoch.Contract) == p.ContractHash {
			return r, epoch.Contract, nil
		}
	}
	return r, planning.Contract{}, invalid("saved candidate contract epoch is unavailable")
}

// ConsultationCandidateDocuments reads the diff and the check evidence
// originally sealed for this candidate. Later operations may cover other source.
func ConsultationCandidateDocuments(ctx context.Context, candidate Candidate) (map[string][]byte, error) {
	if err := workspace.VerifyReviewBundle(ctx, candidate.Bundle); err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(candidate.Bundle.Path)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	raw, err := root.ReadFile("native-evidence.json")
	if err != nil {
		return nil, err
	}
	body, err := consultationChecksDocument(candidate, raw)
	if err != nil {
		return nil, err
	}
	docs := map[string][]byte{"candidate-checks.json": body}
	if candidate.DiffFile != "" {
		if candidate.DiffFile != candidateDiffFile {
			return nil, invalid("unexpected candidate diff file")
		}
		diff, err := root.ReadFile(candidateDiffFile)
		if err != nil {
			return nil, err
		}
		docs["changes.diff"] = diff
	} else if candidate.Diff != "" {
		docs["changes.diff"] = []byte(candidate.Diff)
	}
	return docs, workspace.VerifyReviewBundle(ctx, candidate.Bundle)
}

// Project sealed evidence onto the facts useful to a reviewer. Native owner
// tokens, request identities, and private snapshot paths stay in the journal.
func consultationChecksDocument(candidate Candidate, raw []byte) ([]byte, error) {
	type checkSpec struct {
		ID           string   `json:"id"`
		Required     bool     `json:"required"`
		Requirements []string `json:"requirements"`
	}
	type nativeResult struct {
		CheckID     string   `json:"check_id"`
		Status      string   `json:"status"`
		Before      string   `json:"source_before"`
		After       string   `json:"source_after"`
		Argv        []string `json:"argv,omitempty"`
		Method      string   `json:"method,omitempty"`
		Output      string   `json:"output,omitempty"`
		ExitCode    *int     `json:"exit_code,omitempty"`
		Assumptions string   `json:"assumptions,omitempty"`
	}
	doc := struct {
		Checks        []checkSpec       `json:"checks"`
		Applicability map[string]string `json:"applicability"`
		NativeResults []nativeResult    `json:"native_reported_results"`
	}{Applicability: candidate.CheckApplicability}
	for _, spec := range candidate.Checks {
		doc.Checks = append(doc.Checks, checkSpec{spec.ID, spec.Required, spec.Requirements})
	}
	var ops []Operation
	if err := json.Unmarshal(raw, &ops); err != nil {
		return nil, err
	}
	for _, op := range ops {
		if op.Kind != "check" {
			continue
		}
		r := nativeResult{CheckID: op.CheckID, Status: op.Status, Before: op.Before.Hash, After: op.After.Hash}
		if evidence := op.Evidence; evidence != nil {
			r.Argv, r.Method, r.Output = evidence.Argv, evidence.Method, evidence.Output
			r.ExitCode, r.Assumptions = evidence.ExitCode, evidence.Assumptions
		}
		doc.NativeResults = append(doc.NativeResults, r)
	}
	return json.Marshal(doc)
}
