package planning

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"developeragent/internal/requirements"
	"developeragent/internal/workspace"
)

func (s *Service) eligible(ctx context.Context, id string) (requirements.Record, RequirementRef, error) {
	r, err := s.requirements.Status(ctx, id)
	if err != nil {
		return r, RequirementRef{}, err
	}
	if r.ID != id || r.Status != "reconciled" || r.Gate != "READY TO PLAN" || r.SupersededBy != "" || strings.TrimSpace(r.FinalAssessment) == "" {
		return r, RequirementRef{}, errors.New("current reconciled READY TO PLAN requirements are required; return their questions to the user")
	}
	if r.ContextHash != digest(r.Context) {
		return r, RequirementRef{}, errors.New("requirements context identity changed")
	}
	if err = workspace.VerifyRequirementsSnapshot(ctx, r.Snapshot); err != nil {
		return r, RequirementRef{}, err
	}
	ref := RequirementRef{ID: r.ID, Revision: r.Revision, Report: r.FinalAssessment, Context: r.Context, SnapshotHash: r.Snapshot.Hash}
	ref.Hash = hash([]string{r.ID, r.ContextHash, r.FinalAssessment, r.Snapshot.Hash, r.SkillHash})
	return r, ref, nil
}
func (s *Service) lineage(ctx context.Context, r requirements.Record) (string, error) {
	seen := map[string]bool{}
	for i := 0; i < 100; i++ {
		if seen[r.ID] || !validID(r.ID) {
			return "", errors.New("invalid requirements lineage")
		}
		seen[r.ID] = true
		if r.PreviousID == "" {
			return r.ID, nil
		}
		var err error
		r, err = s.requirements.Status(ctx, r.PreviousID)
		if err != nil {
			return "", err
		}
	}
	return "", errors.New("requirements lineage exceeds 100 revisions")
}
func (s *Service) capture(ctx context.Context, path string) (workspace.Snapshot, error) {
	if path != "" {
		return s.work.RequirementsSnapshot(ctx, path)
	}
	temp, err := os.MkdirTemp("", "plan-context-only-")
	if err != nil {
		return workspace.Snapshot{}, err
	}
	defer os.Remove(temp)
	return s.work.RequirementsSnapshot(ctx, temp)
}
func unrelated(ctx context.Context, a, b workspace.Snapshot, reasons []ChangeReason) error {
	paths, err := workspace.ChangedPaths(ctx, a, b)
	if err != nil {
		return err
	}
	if len(paths) == 0 || len(paths) != len(reasons) {
		return errors.New("unrelated_changes must explain every changed path exactly once")
	}
	remaining := map[string]bool{}
	for _, p := range paths {
		remaining[p] = true
	}
	for _, r := range reasons {
		if !remaining[r.Path] || strings.TrimSpace(r.Rationale) == "" || len(r.Rationale) > 64<<10 {
			return errors.New("each changed path needs a unique bounded relevance rationale, including dependency/configuration effects")
		}
		delete(remaining, r.Path)
	}
	return nil
}

// freshnessError is private: the service computes the classification after
// inspecting requirements, immutable evidence and current source independently.
type freshnessError struct {
	Reason     string
	Paths      []string
	SourceHash string
	Cause      error
}

func (e *freshnessError) Error() string { return e.Cause.Error() }
func (e *freshnessError) Unwrap() error { return e.Cause }
func freshnessDetails(err error) (string, []string, string) {
	var e *freshnessError
	if errors.As(err, &e) {
		return e.Reason, append([]string(nil), e.Paths...), e.SourceHash
	}
	return "unknown", nil, ""
}
func freshness(reason string, err error) error { return &freshnessError{Reason: reason, Cause: err} }

// Freshness is an observation, not an exclusive lock against external editors.
// Keep the original review snapshot and check again at every consuming action.
func (s *Service) fresh(ctx context.Context, r Record) error {
	req, ref, err := s.eligible(ctx, r.Requirements.ID)
	if err != nil {
		return freshness("requirements_changed", fmt.Errorf("requirements are no longer eligible: %w", err))
	}
	if ref.Hash != r.Requirements.Hash {
		return freshness("requirements_changed", errors.New("requirements content changed; bind a new eligible revision"))
	}
	if req.RepositoryPath != r.RepositoryPath && !pathEqual(req.RepositoryPath, r.RepositoryPath) {
		return freshness("requirements_changed", errors.New("requirements target changed"))
	}
	if err = s.verifyPlanEvidence(ctx, r); err != nil {
		return freshness("corrupt_evidence", err)
	}
	snap, err := s.capture(ctx, r.RepositoryPath)
	if err != nil {
		return freshness("source_unavailable", err)
	}
	defer workspace.RemoveSnapshot(snap.Path)
	// A requirements change racing capture must never become source_drift.
	_, after, err := s.eligible(ctx, r.Requirements.ID)
	if err != nil || after.Hash != ref.Hash {
		return freshness("requirements_changed", errors.New("requirements changed during freshness check"))
	}
	if snap.Hash != r.Snapshot.Hash {
		paths, e := workspace.ChangedPaths(ctx, r.Snapshot, snap)
		if e != nil {
			return freshness("corrupt_evidence", e)
		}
		return &freshnessError{Reason: "source_drift", Paths: paths, SourceHash: snap.Hash, Cause: fmt.Errorf("source changed; inspect and update evidence: %s", bounded(strings.Join(paths, ", "), 2048))}
	}
	return nil
}
func pathEqual(a, b string) bool {
	if a == "" || b == "" {
		return a == b
	}
	x, e := filepath.EvalSymlinks(a)
	if e != nil {
		return false
	}
	y, e := filepath.EvalSymlinks(b)
	return e == nil && x == y
}

func (p PlanVersion) identity(skillHash string) string {
	parts := []string{p.Hash, p.Requirements.Hash, p.Snapshot.Hash, hash(p.Responses), hash(p.Findings), skillHash}
	if p.Author != "" {
		parts = append(parts, p.Author)
	} // Preserve pre-attribution identities.
	return hash(parts)
}
