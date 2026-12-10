package implementation

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"developeragent/internal/pairedreview"
	"developeragent/internal/runner"
	"developeragent/internal/workspace"
	"developeragent/skills"
)

func textOK(s string, n int) bool { return strings.TrimSpace(s) != "" && len(s) <= n }
func stopped(r Record) bool {
	return r.Control == "canceled" || r.Control == "failed" || r.Control == "interrupted"
}
func active(r Record) error {
	if r.Control != "active" {
		return invalid("managed work is active or stopped; wait or explicitly continue")
	}
	return nil
}
func canonical(path string) (string, error) {
	p, e := filepath.Abs(path)
	if e != nil {
		return "", e
	}
	return filepath.EvalSymlinks(p)
}
func validateChecks(checks []CheckSpec, root string) error {
	if len(checks) == 0 || len(checks) > 512 {
		return invalid("a bounded required verification mapping from the agreed plan is required")
	}
	ids := map[string]bool{}
	required := false
	for _, c := range checks {
		if e := validateCheckInputs(c); e != nil {
			return e
		}
		if !requestOK(c.ID) || ids[c.ID] || !textOK(c.PlanReference, 16384) || len(c.Requirements) == 0 || !textOK(c.Assumptions, 16384) {
			return invalid("checks need unique IDs, requirement and plan references, and explicit assumptions")
		}
		ids[c.ID] = true
		required = required || c.Required
		if (len(c.Argv) == 0) == (strings.TrimSpace(c.Method) == "") {
			return invalid("each check needs exactly one executable argv or manual method")
		}
		if len(c.Argv) > 128 || len(c.Method) > 65536 {
			return invalid("check method exceeds bounds")
		}
		for _, a := range c.Argv {
			if len(a) > 16384 || runner.Redact(a) != a {
				return invalid("check arguments cannot contain recognized credentials or oversized values")
			}
		}
		if len(c.Argv) > 0 {
			cwd := c.CWD
			if !filepath.IsAbs(cwd) {
				cwd = filepath.Join(root, cwd)
			}
			p, e := canonical(cwd)
			if e != nil {
				return fmt.Errorf("check working directory: %w", e)
			}
			rel, e := filepath.Rel(root, p)
			if e != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				return invalid("check cwd must be within the project")
			}
		}
	}
	if !required {
		return invalid("at least one required executable or explicit manual acceptance check is needed")
	}
	return nil
}
func (s *Service) Begin(ctx context.Context, in BeginInput) (Record, error) {
	var r Record
	if !requestOK(in.RequestID) || !textOK(in.UserInstruction, 64<<10) {
		return r, invalid("request_id and exact user implementation instruction are required")
	}
	var existing string
	if e := s.db.QueryRowContext(ctx, "SELECT id FROM implementations WHERE plan_id=?", in.PlanID).Scan(&existing); e == nil {
		r, e = s.load(ctx, existing)
		if e != nil {
			return r, e
		}
		if _, e = replay(r, "begin", in.RequestID, in); e != nil {
			return r, e
		}
		return s.Status(ctx, existing)
	} else if !errors.Is(e, sql.ErrNoRows) {
		return r, e
	}
	contract, err := s.plans.ImplementationContract(ctx, in.PlanID)
	if err != nil {
		return r, err
	}
	if contract.Requirements.ID != in.RequirementsID || contract.Plan.InputHash != in.InputHash {
		return r, invalid("exact agreed requirements and plan input are required")
	}
	if contract.RepositoryPath == "" {
		return r, invalid("supply a project through a new requirements revision and renewed plan agreement before implementation")
	}
	root, err := canonical(contract.RepositoryPath)
	if err != nil {
		return r, err
	}
	st, err := os.Stat(root)
	if err != nil || !st.IsDir() {
		return r, invalid("editable project directory required")
	}
	release, err := s.lock(ctx, "begin-"+contract.RequirementsRoot)
	if err != nil {
		return r, err
	}
	defer release()
	var id string
	err = s.db.QueryRowContext(ctx, "SELECT id FROM implementations WHERE requirements_root=?", contract.RequirementsRoot).Scan(&id)
	if err == nil {
		r, err = s.load(ctx, id)
		if err != nil {
			return r, err
		}
		if _, err = replay(r, "begin", in.RequestID, in); err != nil {
			return r, err
		}
		return s.Status(ctx, id)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return r, err
	}
	if err = validateChecks(in.Checks, root); err != nil {
		return r, err
	}
	snap, err := s.work.RequirementsSnapshot(ctx, root)
	if err != nil {
		return r, err
	}
	keep := false
	defer func() {
		if !keep {
			_ = workspace.RemoveSnapshot(snap.Path)
		}
	}()
	if snap.Hash != contract.Snapshot.Hash {
		return r, invalid("source changed after plan entry verification")
	}
	if err = s.plans.ValidateImplementationContract(ctx, contract); err != nil {
		return r, err
	}
	id, err = newID()
	if err != nil {
		return r, err
	}
	rubric, err := skills.ReadForHost("code-review", s.Lead())
	if err != nil {
		return r, err
	}
	r = Record{OriginHost: s.Lead(), ID: id, RequirementsRoot: contract.RequirementsRoot, RepositoryPath: root, CreatedAt: time.Now().UTC(), Status: "draft", Control: "active", Contract: contract, UserInstruction: in.UserInstruction, Baseline: snap, Checks: in.Checks, Allowance: 3, RepairLimit: 3, SkillHash: digest(rubric)}
	r.Epochs = []ContractEpoch{{contract, in.UserInstruction, in.Checks, time.Now().UTC()}}
	r.SkillArtifact, err = s.artifact(id, "code-review-skill", rubric)
	if err != nil {
		return r, err
	}
	remember(&r, "begin", in.RequestID, in)
	err = s.save(ctx, &r, true)
	keep = err == nil
	return r, err
}
func (s *Service) contractFresh(ctx context.Context, r Record) error {
	if err := safeContract(ctx, s.plans, r); err != nil {
		return err
	}
	return workspace.VerifyRequirementsSnapshot(ctx, r.Baseline)
}
func safeContract(ctx context.Context, plans PlanReader, r Record) error {
	return plans.ValidateImplementationContract(ctx, r.Contract)
}
func (s *Service) fresh(ctx context.Context, r Record) error {
	if e := s.contractFresh(ctx, r); e != nil {
		return e
	}
	if e := verifyCoverage(ctx, r); e != nil {
		return e
	}
	target := observed(r)
	if c := current(r); c != nil {
		target = c.Snapshot
		if e := s.verifyCandidate(r, *c); e != nil {
			return e
		}
		if hash(c.CheckApplicability) != hash(checkApplicability(ctx, r, c.Snapshot.Hash)) {
			return invalid("check applicability changed after candidate capture")
		}
		if c.ContractHash != hash(r.Contract) || c.EvidenceHash != hash(checkEvidence(r)) || hash(c.Checks) != hash(r.Checks) || c.CoverageHash != hash(allCoverage(r)) {
			return invalid("candidate contract, checks or coverage changed; capture a new candidate")
		}
		if e := workspace.VerifyReviewBundle(ctx, c.Bundle); e != nil {
			return e
		}
	}
	if e := workspace.VerifyRequirementsSnapshot(ctx, target); e != nil {
		return e
	}
	live, e := s.work.RequirementsSnapshot(ctx, r.RepositoryPath)
	if e != nil {
		return e
	}
	defer workspace.RemoveSnapshot(live.Path)
	if live.Hash != target.Hash {
		return invalid("source changed; capture/classify the new candidate before consuming review evidence")
	}
	return s.plans.ValidateImplementationContract(ctx, r.Contract)
}
func (s *Service) sourceAt(ctx context.Context, r Record) (workspace.Snapshot, error) {
	var snap workspace.Snapshot
	if e := s.contractFresh(ctx, r); e != nil {
		return snap, e
	}
	return s.work.RequirementsSnapshot(ctx, r.RepositoryPath)
}
func (s *Service) Status(ctx context.Context, id string) (Record, error) {
	r, e := s.load(ctx, id)
	if e != nil {
		return r, e
	}
	r, e = s.recover(ctx, r)
	if e != nil {
		return r, e
	}
	if r.Control != "running" {
		blockers := s.checkBlockers(ctx, r)
		freshnessFailed := false
		if e = s.fresh(ctx, r); e != nil {
			freshnessFailed = true
			blockers = append(blockers, "freshness: "+bounded(runner.Redact(e.Error()), 4096))
		}
		if !slices.Equal(blockers, r.Blockers) {
			r, e = s.edit(ctx, id, func(latest *Record) error {
				if latest.Revision != r.Revision {
					return ErrConflict
				}
				latest.Blockers = blockers
				if len(blockers) > 0 {
					latest.EndorsedBy = ""
					latest.CodexEndorsed = ""
				}
				if freshnessFailed {
					latest.Status = "blocked"
				}
				return nil
			})
			if e != nil {
				return r, e
			}
		}
	}
	decorate(&r)
	return r, nil
}
func (s *Service) Cancel(ctx context.Context, id string) (Record, error) {
	return s.edit(ctx, id, func(r *Record) error {
		r.cancelAdvisories = pairedreview.StageCanceledReason
		r.Control = "canceled"
		r.RetryAllowed = false
		r.EndorsedBy = ""
		r.CodexEndorsed = ""
		r.Error = "Managed work stopped. Native operations must be stopped using their native controls; retained files are unchanged."
		return nil
	})
}
func (s *Service) Continue(ctx context.Context, in ContinueInput) (Record, error) {
	return s.edit(ctx, in.ID, func(r *Record) error {
		if yes, e := replay(*r, "continue", in.RequestID, in); yes {
			return errReplay
		} else if e != nil {
			return e
		}
		if e := expected(*r, in.ExpectedRevision); e != nil {
			return e
		}
		if r.Control == "running" {
			return invalid("cancel running review before continuation")
		}
		if !textOK(in.UserInstruction, 64<<10) || in.AdditionalAttempts < 0 || in.AdditionalAttempts > 100 || in.AdditionalRepairs < 0 || in.AdditionalRepairs > 100 {
			return invalid("explicit instruction and finite nonnegative grants (at most 100) required")
		}
		if e := s.contractFresh(ctx, *r); e != nil {
			return e
		}
		owner, e := nativeOwner(*r)
		if e != nil {
			return e
		}
		if owner != "" {
			if !in.NativeWorkStopped {
				return invalid("native work has uncertain ownership; explicitly confirm it has stopped before takeover")
			}
			for i := range r.Operations {
				if r.Operations[i].Status == "running" {
					r.Operations[i].Status = "interrupted"
					r.Operations[i].FinishedAt = time.Now().UTC()
				}
			}
			for i := range r.Cycles {
				if r.Cycles[i].Status == "running" {
					r.Cycles[i].Status = "interrupted"
					r.FailedCycles++
					r.Cycles[i].FinishedAt = time.Now().UTC()
				}
			}
		}
		r.Allowance += in.AdditionalAttempts
		r.RepairLimit += in.AdditionalRepairs
		r.Grants = append(r.Grants, Grant{in.RequestID, in.UserInstruction, in.AdditionalAttempts, in.AdditionalRepairs, time.Now().UTC()})
		r.Control = "active"
		r.Status = "draft"
		r.Error = ""
		r.RetryAllowed = true
		r.EndorsedBy = ""
		r.CodexEndorsed = ""
		r.Blockers = nil
		r.PrerequisiteBlocked = ""
		remember(r, "continue", in.RequestID, in)
		return nil
	})
}
func (s *Service) Rebind(ctx context.Context, in RebindInput) (Record, error) {
	return s.edit(ctx, in.ID, func(r *Record) error {
		if yes, e := replay(*r, "rebind", in.RequestID, in); yes {
			return errReplay
		} else if e != nil {
			return e
		}
		if e := expected(*r, in.ExpectedRevision); e != nil {
			return e
		}
		if r.Control == "running" {
			return invalid("stop managed review before rebinding")
		}
		if owner, e := nativeOwner(*r); e != nil || owner != "" {
			return invalid("finish or explicitly stop native operations before rebinding")
		}
		if !textOK(in.UserInstruction, 64<<10) {
			return invalid("record explicit direction covering the newly agreed contract")
		}
		c, e := s.plans.ImplementationContract(ctx, in.PlanID)
		if e != nil {
			return e
		}
		if c.RequirementsRoot != r.RequirementsRoot || c.RepositoryPath != r.RepositoryPath || c.Requirements.ID != in.RequirementsID || c.Plan.InputHash != in.InputHash {
			return invalid("rebind requires the same lineage/project and exact new agreed input")
		}
		if c.PlanID == r.Contract.PlanID && c.Generation <= r.Contract.Generation {
			return invalid("rebind requires a newly agreed contract; the current contract cannot replace required verification")
		}
		if e = validateChecks(in.Checks, r.RepositoryPath); e != nil {
			return e
		}
		if e = s.plans.ValidateImplementationContract(ctx, c); e != nil {
			return e
		}
		r.cancelAdvisories = pairedreview.SupersededReason
		r.Contract = c
		r.Checks = in.Checks
		r.Epochs = append(r.Epochs, ContractEpoch{c, in.UserInstruction, in.Checks, time.Now().UTC()})
		r.EndorsedBy = ""
		r.CodexEndorsed = ""
		r.Status = "draft"
		r.Blockers = nil
		remember(r, "rebind", in.RequestID, in)
		return nil
	})
}
