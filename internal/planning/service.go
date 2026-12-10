package planning

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"developeragent/internal/pairedreview"
	"developeragent/internal/workspace"
	"developeragent/skills"
)

func (s *Service) Begin(ctx context.Context, in BeginInput) (Record, error) {
	var r Record
	if !requestOK(in.RequestID) {
		return r, invalid("request_id is required (maximum 128 bytes)")
	}
	req, ref, err := s.eligible(ctx, in.RequirementsID)
	if err != nil {
		return r, err
	}
	root, err := s.lineage(ctx, req)
	if err != nil {
		return r, err
	}
	release, err := s.lock(ctx, "begin-"+root)
	if err != nil {
		return r, err
	}
	defer release()
	var id string
	err = s.db.QueryRowContext(ctx, "SELECT id FROM plans WHERE requirements_root=?", root).Scan(&id)
	if err == nil {
		r, err = s.load(ctx, id)
		if err != nil {
			return r, err
		}
		if _, err = replay(r, "begin", in.RequestID, in); err != nil {
			return r, err
		}
		// One stage per requirements lineage. A new token cannot reset allowance.
		return s.Status(ctx, id)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return r, err
	}
	snapshot, err := s.capture(ctx, req.RepositoryPath)
	if err != nil {
		return r, err
	}
	keep := false
	defer func() {
		if !keep {
			_ = workspace.RemoveSnapshot(snapshot.Path)
		}
	}()
	_, after, err := s.eligible(ctx, in.RequirementsID)
	if err != nil {
		return r, err
	}
	if after.Hash != ref.Hash {
		return r, ErrConflict
	}
	id, err = newID()
	if err != nil {
		return r, err
	}
	skill, err := skills.ReadForHost("plan-review", s.Lead())
	if err != nil {
		return r, err
	}
	r = Record{OriginHost: s.Lead(), ID: id, RequirementsRoot: root, Requirements: ref, RepositoryPath: req.RepositoryPath, Snapshot: snapshot, CreatedAt: time.Now().UTC(), Status: "draft", Allowance: 3, SkillHash: digest(skill)}
	r.SkillArtifact, err = s.artifact(id, "plan-review-skill", skill)
	if err != nil {
		return r, err
	}
	remember(&r, "begin", in.RequestID, in)
	err = s.save(ctx, &r, true)
	keep = err == nil
	return r, err
}

func (s *Service) Status(ctx context.Context, id string) (Record, error) {
	r, err := s.load(ctx, id)
	if err != nil {
		return r, err
	}
	r, err = s.recover(ctx, r)
	if err != nil {
		return r, err
	}
	if r.Status != "running" {
		if e := s.fresh(ctx, r); e != nil {
			reason, paths, sourceHash := freshnessDetails(e)
			if r.Error == bounded(e.Error(), 4096) && r.FreshnessReason == reason && r.FreshnessSourceHash == sourceHash {
				decorate(&r)
				return r, nil
			}
			// Persist loss of current applicability, while preserving stop/failure
			// states so an update cannot turn a failed call into automatic retry.
			r, err = s.edit(ctx, id, func(latest *Record) error {
				if latest.Revision != r.Revision {
					return ErrConflict
				}
				if latest.Status != "canceled" && latest.Status != "failed" && latest.Status != "interrupted" {
					latest.Status = "needs_review"
					if _, _, re := s.eligible(ctx, latest.Requirements.ID); re != nil {
						latest.Status = "needs_requirements"
					}
				}
				latest.EndorsedBy = ""
				latest.CodexEndorsed = ""
				latest.Error = bounded(e.Error(), 4096)
				latest.FreshnessReason, latest.FreshnessPaths, latest.FreshnessSourceHash = reason, paths, sourceHash
				latest.eventOperation = "status"
				return nil
			})
			if errors.Is(err, ErrConflict) {
				return s.load(ctx, id)
			}
		}
	}
	decorate(&r)
	return r, err
}

func validateResponses(findings []Finding, responses []Response, prior []Response) error {
	known := map[string]Finding{}
	for _, f := range findings {
		known[f.ID] = f
	}
	seen := map[string]bool{}
	for _, r := range responses {
		if _, ok := known[r.FindingID]; !ok || seen[r.FindingID] {
			return invalid("responses require unique known finding IDs")
		}
		seen[r.FindingID] = true
		if r.Disposition != "incorporated" && r.Disposition != "rejected" && r.Disposition != "unresolved" {
			return invalid("disposition must be incorporated, rejected or unresolved")
		}
		if strings.TrimSpace(r.Rationale) == "" || len(r.Rationale) > 64<<10 {
			return invalid("each response needs a bounded rationale")
		}
	}
	for _, f := range findings {
		if f.Material && f.Status != "resolved" && !seen[f.ID] {
			return fmt.Errorf("missing response for material finding %s", f.ID)
		}
	}
	for _, p := range prior {
		if p.Material && p.Disposition == "unresolved" && !seen[p.FindingID] {
			return fmt.Errorf("missing response for the coordinator's unresolved material finding %s", p.FindingID)
		}
	}
	return nil
}
func (s *Service) Update(ctx context.Context, in UpdateInput) (Record, error) {
	// Recover an abandoned owner before evaluating a mutation; do not spend a call.
	r, err := s.load(ctx, in.ID)
	if err != nil {
		return r, err
	}
	if _, err = s.recover(ctx, r); err != nil {
		return r, err
	}
	if strings.TrimSpace(in.Plan) == "" || len(in.Plan) > 2<<20 {
		return r, invalid("plan must be nonempty and no larger than 2 MiB")
	}
	release, err := s.lock(ctx, "state-"+in.ID)
	if err != nil {
		return r, err
	}
	defer release()
	r, err = s.load(ctx, in.ID)
	if err != nil {
		return r, err
	}
	if yes, e := replay(r, "update", in.RequestID, in); yes || e != nil {
		return r, e
	}
	if err = expected(r, in.ExpectedRevision); err != nil {
		return r, err
	}
	if r.Status == "running" {
		return r, invalid("cancel the active review before revising its inputs")
	}
	if err = validateResponses(r.Findings, in.Responses, r.Responses); err != nil {
		return r, err
	}
	rid := in.RequirementsID
	if rid == "" {
		rid = r.Requirements.ID
	}
	req, ref, err := s.eligible(ctx, rid)
	if err != nil {
		return r, err
	}
	root, err := s.lineage(ctx, req)
	if err != nil {
		return r, err
	}
	if root != r.RequirementsRoot {
		return r, invalid("revised requirements must belong to this stage's original lineage")
	}
	attach := r.RepositoryPath == "" && req.RepositoryPath != "" && in.RequirementsID != "" && rid != r.Requirements.ID
	if !pathEqual(req.RepositoryPath, r.RepositoryPath) && !attach {
		return r, invalid("requirements changed repository; return the scope change to the user")
	}
	target := r.RepositoryPath
	if attach {
		if len(in.UnrelatedChanges) != 0 {
			return r, invalid("target attachment requires a new source-backed plan review; unrelated_changes cannot attach a target")
		}
		target, err = filepath.Abs(req.RepositoryPath)
		if err != nil {
			return r, err
		}
		target, err = filepath.EvalSymlinks(target)
		if err != nil {
			return r, err
		}
	}
	snap, err := s.capture(ctx, target)
	if err != nil {
		return r, err
	}
	newPath := snap.Path
	keep := false
	defer func() {
		if !keep {
			_ = workspace.RemoveSnapshot(newPath)
		}
	}()
	_, after, err := s.eligible(ctx, rid)
	if err != nil {
		return r, err
	}
	if after.Hash != ref.Hash {
		return r, ErrConflict
	}
	previous := current(r)
	same := previous != nil && previous.Text == in.Plan && previous.Requirements.Hash == ref.Hash && hash(previous.Responses) == hash(in.Responses)
	if len(in.UnrelatedChanges) > 0 {
		if !same {
			return r, invalid("unrelated source reasoning cannot approve changed plan, requirements or responses")
		}
		if err = unrelated(ctx, r.Snapshot, snap, in.UnrelatedChanges); err != nil {
			return r, err
		}
		if snap.Hash != r.Snapshot.Hash {
			r.cancelAdvisories = pairedreview.SupersededReason
		}
		r.Observations = append(r.Observations, SourceObservation{Snapshot: snap, Reasons: in.UnrelatedChanges, At: time.Now().UTC()})
		r.Snapshot = snap
		r.Error = ""
		r.FreshnessReason, r.FreshnessPaths, r.FreshnessSourceHash = "", nil, ""
		r.EndorsedBy = ""
		r.CodexEndorsed = ""
		if r.Status != "failed" && r.Status != "interrupted" && r.Status != "canceled" {
			r.Status = "reviewed"
			if len(r.Attempts) == 0 || r.Attempts[len(r.Attempts)-1].Review == nil {
				r.Status = "draft"
			}
		}
	} else {
		if attach || !same || snap.Hash != r.Snapshot.Hash || hash(previous.Findings) != hash(r.Findings) {
			v := PlanVersion{Author: s.Lead(), Number: len(r.Versions) + 1, Text: in.Plan, Hash: digest(in.Plan), Requirements: ref, Snapshot: snap, Responses: in.Responses, Findings: append([]Finding(nil), r.Findings...)}
			v.InputHash = v.identity(r.SkillHash)
			v.Artifact, err = s.artifact(r.ID, "plan", in.Plan)
			if err != nil {
				return r, err
			}
			if previous != nil && (v.InputHash != previous.InputHash || r.Snapshot.Hash != snap.Hash) {
				r.cancelAdvisories = pairedreview.SupersededReason
			}
			r.Versions = append(r.Versions, v)
			r.Requirements = ref
			r.RepositoryPath = target
			r.Snapshot = snap
			r.Responses = in.Responses
			r.EndorsedBy = ""
			r.CodexEndorsed = ""
			r.FinalArtifact = ""
			r.Error = ""
			r.FreshnessReason, r.FreshnessPaths, r.FreshnessSourceHash = "", nil, ""
			if r.Status != "failed" && r.Status != "interrupted" && r.Status != "canceled" {
				r.Status = "draft"
			}
		} else {
			_ = workspace.RemoveSnapshot(snap.Path)
			snap = r.Snapshot
		}
	}
	decorate(&r)
	if r.Used >= r.Allowance && r.Status == "draft" {
		r.Status = "limit_reached"
	}
	remember(&r, "update", in.RequestID, in)
	err = s.save(ctx, &r, false)
	keep = err == nil
	return r, err
}

func (s *Service) Cancel(ctx context.Context, id string) (Record, error) {
	return s.edit(ctx, id, func(r *Record) error {
		r.cancelAdvisories = pairedreview.StageCanceledReason
		r.eventOperation = "cancel"
		if r.Status == "agreed" || r.Status == "overridden" {
			return nil
		}
		r.Status = "canceled"
		r.RetryAllowed = false
		r.EndorsedBy = ""
		r.CodexEndorsed = ""
		r.FreshnessReason, r.FreshnessPaths, r.FreshnessSourceHash = "control_changed", nil, ""
		r.Error = "Planning canceled. Completed history is retained; an explicit user instruction is required to resume."
		return nil
	})
}

func (s *Service) Continue(ctx context.Context, in ContinueInput) (Record, error) {
	r, err := s.load(ctx, in.ID)
	if err != nil {
		return r, err
	}
	if _, err = s.recover(ctx, r); err != nil {
		return r, err
	}
	return s.edit(ctx, in.ID, func(r *Record) error {
		if yes, e := replay(*r, "continue", in.RequestID, in); yes {
			return errReplay
		} else if e != nil {
			return e
		}
		if err := expected(*r, in.ExpectedRevision); err != nil {
			return err
		}
		if r.Status == "running" {
			return invalid("cannot change allowance or resume during a review")
		}
		if strings.TrimSpace(in.UserInstruction) == "" || len(in.UserInstruction) > 64<<10 {
			return invalid("quote the user's explicit retry, resume or extension instruction")
		}
		if in.AdditionalAttempts < 0 || in.AdditionalAttempts > 100 {
			return invalid("a finite extension must add between 1 and 100 calls; zero resumes within remaining allowance")
		}
		decorate(r)
		if r.Used >= r.Allowance && in.AdditionalAttempts == 0 {
			return invalid("allowance exhausted; the user must explicitly grant additional attempts")
		}
		r.Allowance += in.AdditionalAttempts
		r.Grants = append(r.Grants, Grant{in.RequestID, in.UserInstruction, in.AdditionalAttempts, time.Now().UTC()})
		r.RetryAllowed = true
		r.Status = "draft"
		r.Error = ""
		r.FreshnessReason, r.FreshnessPaths, r.FreshnessSourceHash = "", nil, ""
		r.EndorsedBy = ""
		r.CodexEndorsed = ""
		remember(r, "continue", in.RequestID, in)
		return nil
	})
}

var errReplay = errors.New("idempotent replay")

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
		if r.Status == "running" || r.Status == "canceled" || r.Status == "failed" || r.Status == "interrupted" {
			return invalid("no completed current review is available for reconciliation")
		}
		if len(r.Attempts) == 0 {
			return invalid("a complete Claude review is required")
		}
		a := r.Attempts[len(r.Attempts)-1]
		if a.Review == nil || a.Status != "reviewed" || a.InputHash != p.InputHash {
			return invalid("latest plan inputs have not completed Claude review")
		}
		if err := s.fresh(ctx, *r); err != nil {
			return err
		}
		if err := validateResponses(r.Findings, in.Responses, r.Responses); err != nil {
			return err
		}
		if strings.TrimSpace(in.Summary) == "" || len(in.Summary) > 2<<20 {
			return invalid("a bounded final summary is required")
		}
		blocked := !a.Review.Endorsed || !in.CodexEndorsed
		for _, f := range r.Findings {
			if f.Material && f.Status != "resolved" {
				blocked = true
			}
		}
		for _, response := range in.Responses {
			if response.Material && response.Disposition == "unresolved" {
				blocked = true
			}
		}
		r.Responses = in.Responses
		r.Summary = in.Summary
		r.EndorsedBy = ""
		r.CodexEndorsed = ""
		r.Error = ""
		r.FreshnessReason, r.FreshnessPaths, r.FreshnessSourceHash = "", nil, ""
		if in.CodexEndorsed {
			r.EndorsedBy = s.Lead()
			r.CodexEndorsed = p.InputHash
		}
		if in.UserOverride != "" {
			if strings.TrimSpace(in.UserOverride) == "" || len(in.UserOverride) > 64<<10 {
				return invalid("user override must be a bounded explicit instruction")
			}
			r.Status = "overridden"
			r.Summary += "\n\nUser override (not agent agreement): " + in.UserOverride
		} else if blocked {
			r.Status = "disputed"
			decorate(r)
			if r.Used >= r.Allowance {
				r.Status = "limit_reached"
			}
		} else {
			r.Status = "agreed"
		}
		body := fmt.Sprintf("# Planning result\n\nOutcome: %s\nInput: %s\nPlan version: %d\n\n%s\n\n## Plan\n\n%s\n", r.Status, p.InputHash, p.Number, r.Summary, p.Text)
		var err error
		r.FinalArtifact, err = s.artifact(r.ID, "result", body)
		if err != nil {
			return err
		}
		remember(r, "reconcile", in.RequestID, in)
		return nil
	})
}
