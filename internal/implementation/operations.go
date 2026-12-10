package implementation

import (
	"context"
	"fmt"
	"maps"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"time"

	"developeragent/internal/pairedreview"
	"developeragent/internal/runner"
	"developeragent/internal/workspace"
)

func value(m map[string]string, p string) string {
	if v, ok := m[p]; ok {
		return v
	}
	return "absent"
}
func requiredIDs(r Record) []string {
	var out []string
	for _, c := range r.Checks {
		if c.Required {
			out = append(out, c.ID)
		}
	}
	sort.Strings(out)
	return out
}
func checkSpec(r Record, id string) (CheckSpec, bool) {
	for _, c := range r.Checks {
		if c.ID == id {
			return c, true
		}
	}
	return CheckSpec{}, false
}
func openCycle(r Record, id, owner string) bool {
	for _, c := range r.Cycles {
		if c.ID == id && c.Owner == owner && c.Status == "running" {
			return true
		}
	}
	return false
}
func runningOperation(r Record) bool {
	for _, o := range r.Operations {
		if o.Status == "running" {
			return true
		}
	}
	return false
}
func invalidate(r *Record) {
	r.EndorsedBy = ""
	r.CodexEndorsed = ""
	r.Status = "draft"
	r.Blockers = nil
	r.FinalArtifact = ""
}
func (s *Service) Intent(ctx context.Context, in IntentInput) (Record, error) {
	return s.edit(ctx, in.ID, func(r *Record) error {
		if yes, e := replay(*r, "intent", in.RequestID, in); yes {
			return errReplay
		} else if e != nil {
			return e
		}
		if e := expected(*r, in.ExpectedRevision); e != nil {
			return e
		}
		if e := active(*r); e != nil {
			return e
		}
		if !requestOK(in.Owner) || !textOK(in.Rationale, 64<<10) {
			return invalid("native owner and scope rationale required")
		}
		if in.Kind != "edit" && in.Kind != "check" && in.Kind != "repair_cycle" {
			return invalid("kind must be edit, check or repair_cycle")
		}
		if r.PrerequisiteBlocked != "" {
			return invalid("required prerequisite unavailable; resolve it and explicitly continue: " + r.PrerequisiteBlocked)
		}
		if runningOperation(*r) {
			return invalid("complete or explicitly stop the outstanding native operation first")
		}
		if owner, e := nativeOwner(*r); e != nil {
			return e
		} else if owner != "" && owner != in.Owner {
			return invalid("another owner has the active repair cycle")
		}
		if e := s.contractFresh(ctx, *r); e != nil {
			return e
		}
		snap, e := s.work.RequirementsSnapshot(ctx, r.RepositoryPath)
		if e != nil {
			return e
		}
		defer workspace.RemoveSnapshot(snap.Path)
		if snap.Hash != observed(*r).Hash || snap.Hash != in.SourceHash {
			return invalid("source/preconditions changed; capture and classify edits first")
		}
		for _, c := range allCoverage(*r) {
			if c.Kind == "unknown" {
				return invalid("unknown attribution must be resolved before automatic writes/checks")
			}
		}
		if in.Kind == "repair_cycle" {
			if !r.FailureEpisode {
				return invalid("no required failure episode is active")
			}
			if r.FailedCycles >= r.RepairLimit {
				return invalid("local repair allowance exhausted; explicit finite grant required")
			}
			for _, c := range r.Cycles {
				if c.Status == "running" {
					return invalid("repair cycle is already reserved")
				}
			}
			id, e := newID()
			if e != nil {
				return e
			}
			r.Cycles = append(r.Cycles, Cycle{ID: id, Owner: in.Owner, Status: "running", Checks: requiredIDs(*r), StartedAt: time.Now().UTC()})
			remember(r, "intent", in.RequestID, in)
			return nil
		}
		if r.FailureEpisode && !openCycle(*r, in.CycleID, in.Owner) {
			return invalid("reserve a repair cycle before fixing or rerunning failed verification")
		}
		if in.CycleID != "" && !openCycle(*r, in.CycleID, in.Owner) {
			return invalid("unknown or completed repair cycle")
		}
		if in.CycleID != "" {
			for _, o := range r.Operations {
				if o.CycleID == in.CycleID && o.Kind == "check" && o.Status != "running" && (in.Kind == "edit" || o.CheckID == in.CheckID) {
					return invalid("verification already ran in this repair cycle; close it before another repair or diagnostic rerun")
				}
			}
		}
		manifest, e := workspace.SnapshotManifest(ctx, snap)
		if e != nil {
			return e
		}
		if in.Kind == "edit" && len(in.ExpectedFiles) == 0 {
			return invalid("edit preconditions must name affected paths")
		}
		for path, want := range in.ExpectedFiles {
			if !workspace.ReviewPathAllowed(path, !slices.Contains(snap.Skipped, ".git/")) {
				return invalid("edit/check output path is excluded or unsafe")
			}
			if value(manifest, path) != want {
				return invalid("affected-file precondition changed: " + path)
			}
		}
		if in.Kind == "check" {
			if _, ok := checkSpec(*r, in.CheckID); !ok {
				return invalid("unknown acceptance check ID")
			}
		}
		id, e := newID()
		if e != nil {
			return e
		}
		// Reference the retained observation, not the disposable preflight copy.
		op := Operation{Author: s.Lead(), ContractHash: hash(r.Contract), ID: id, Kind: in.Kind, Owner: in.Owner, Status: "running", CheckID: in.CheckID, CycleID: in.CycleID, Before: observed(*r), ExpectedFiles: in.ExpectedFiles, Rationale: in.Rationale, StartedAt: time.Now().UTC()}
		if in.Kind == "check" {
			spec, _ := checkSpec(*r, in.CheckID)
			op.InputBefore, e = fingerprintCheckInputs(ctx, r.RepositoryPath, spec)
			if e != nil {
				op.InputError = bounded(runner.Redact(e.Error()), 4096)
			}
		}
		if in.Kind == "edit" {
			r.cancelAdvisories = pairedreview.SupersededReason
		}
		r.Operations = append(r.Operations, op)
		invalidate(r)
		remember(r, "intent", in.RequestID, in)
		return nil
	})
}
func transitionCoverage(before, after workspace.Snapshot, seq int, paths []string, a, b map[string]string, kind, op, why string) []Coverage {
	out := make([]Coverage, 0, len(paths))
	for _, p := range paths {
		out = append(out, Coverage{TransitionID: hash([]any{before.Hash, after.Hash, seq, p}), Path: p, Before: metaValue(before, a, p), After: metaValue(after, b, p), Kind: kind, OperationID: op, Rationale: why})
	}
	return out
}
func metaValue(s workspace.Snapshot, m map[string]string, p string) string {
	switch p {
	case "@base_commit":
		return s.BaseSHA
	case "@omitted_evidence":
		return hash(s.Skipped)
	default:
		return value(m, p)
	}
}
func (s *Service) RecordOperation(ctx context.Context, in RecordInput) (Record, error) {
	originalInput := in
	return s.edit(ctx, in.ID, func(r *Record) error {
		if yes, e := replay(*r, "record", in.RequestID, in); yes {
			return errReplay
		} else if e != nil {
			return e
		}
		if e := expected(*r, in.ExpectedRevision); e != nil {
			return e
		}
		if r.Control == "running" {
			return invalid("cannot record native work during managed review")
		}
		for i := range r.Cycles {
			if r.Cycles[i].ID == in.OperationID {
				return s.finishCycle(ctx, r, i, in)
			}
		}
		index := -1
		for i, o := range r.Operations {
			if o.ID == in.OperationID {
				index = i
				break
			}
		}
		if index < 0 {
			return invalid("unknown native operation")
		}
		op := r.Operations[index]
		if op.Status != "running" || op.Owner != in.Owner {
			return invalid("operation is completed or owned by a different conversation")
		}
		if !slices.Contains([]string{"passed", "failed", "canceled", "unexecuted", "unavailable"}, in.Status) {
			return invalid("record an actual native result status")
		}
		if len(in.Output) > 2<<20 || len(in.ToolReference) > 16384 || len(in.Assumptions) > 64<<10 || in.DurationMS < 0 {
			return invalid("native evidence exceeds bounds; report unavailability rather than truncate required evidence")
		}
		if !textOK(in.ToolReference, 16384) {
			return invalid("native tool/session or manual evidence reference required")
		}
		if op.Kind == "check" {
			spec, ok := checkSpec(*r, op.CheckID)
			if !ok {
				return invalid("recorded check no longer exists")
			}
			if op.InputError != "" && in.Status != "unavailable" {
				return invalid("known unavailable check inputs require an unavailable result; do not execute the check")
			}
			inputs, inputErr := fingerprintCheckInputs(ctx, r.RepositoryPath, spec)
			op.InputAfter = inputs
			if inputErr != nil {
				op.InputError = bounded(runner.Redact(inputErr.Error()), 4096)
			}
			if in.Status == "passed" && (op.InputError != "" || !maps.Equal(op.InputBefore, op.InputAfter)) {
				return invalid("check inputs unavailable or changed; passing evidence is inapplicable")
			}
			if !reflect.DeepEqual(spec.Argv, in.Argv) && !(len(spec.Argv) == 0 && len(in.Argv) == 0) {
				return invalid("recorded command differs from required check")
			}
			if spec.Method != in.Method {
				return invalid("recorded manual method differs from required check")
			}
			if len(spec.Argv) > 0 {
				want := spec.CWD
				if !filepath.IsAbs(want) {
					want = filepath.Join(r.RepositoryPath, want)
				}
				got := in.CWD
				if !filepath.IsAbs(got) {
					got = filepath.Join(r.RepositoryPath, got)
				}
				w, e := canonical(want)
				if e != nil {
					return e
				}
				g, e := canonical(got)
				if e != nil || w != g {
					return invalid("recorded check working directory differs")
				}
				in.CWD = g
				if in.Status == "passed" && (in.ExitCode == nil || *in.ExitCode != 0) {
					return invalid("passing executable check requires actual zero exit code")
				}
			} else if in.Status == "passed" && !textOK(in.Output, 2<<20) {
				return invalid("manual pass requires explicit acceptance evidence")
			}
			if !textOK(in.Assumptions, 64<<10) {
				return invalid("record verification assumptions or unavailable cause")
			}
		}
		if e := workspace.VerifyRequirementsSnapshot(ctx, op.Before); e != nil {
			return e
		}
		snap, e := s.work.RequirementsSnapshot(ctx, r.RepositoryPath)
		if e != nil {
			return e
		}
		keep := false
		defer func() {
			if !keep {
				_ = workspace.RemoveSnapshot(snap.Path)
			}
		}()
		a, e := workspace.SnapshotManifest(ctx, op.Before)
		if e != nil {
			return e
		}
		b, e := workspace.SnapshotManifest(ctx, snap)
		if e != nil {
			return e
		}
		paths, e := workspace.ChangedPaths(ctx, op.Before, snap)
		if e != nil {
			return e
		}
		coverage := transitionCoverage(op.Before, snap, len(r.Observations), paths, a, b, "unknown", op.ID, "Unexpected or unconfirmed native change")
		for j := range coverage {
			c := &coverage[j]
			_, declared := op.ExpectedFiles[c.Path]
			got, confirmed := in.ExpectedFiles[c.Path]
			if declared && confirmed && got == value(b, c.Path) && !strings.HasPrefix(c.Path, "@") {
				c.Kind = "task"
				if op.Kind == "check" {
					c.Kind = "check"
				}
				c.Rationale = op.Rationale
			}
		}
		for path, want := range in.ExpectedFiles {
			if value(b, path) != want {
				return invalid("post-write expected contents differ: " + path)
			}
		}
		in.Output = runner.Redact(in.Output)
		in.Assumptions = runner.Redact(in.Assumptions)
		in.ToolReference = runner.Redact(in.ToolReference)
		r.Operations[index].After = snap
		r.Operations[index].InputAfter = op.InputAfter
		r.Operations[index].InputError = op.InputError
		r.Operations[index].Status = in.Status
		r.Operations[index].ChangedPaths = paths
		r.Operations[index].RecordedFiles = in.ExpectedFiles
		r.Operations[index].Evidence = &in
		r.Operations[index].FinishedAt = time.Now().UTC()
		r.Observations = append(r.Observations, Observation{Snapshot: snap, PreviousHash: observed(*r).Hash, Coverage: coverage, OperationID: op.ID, At: time.Now().UTC()})
		if op.Kind == "check" {
			spec, _ := checkSpec(*r, op.CheckID)
			if spec.Required && in.Status != "passed" {
				r.FailureEpisode = true
			}
			if spec.Required && in.Status == "unavailable" {
				r.PrerequisiteBlocked = spec.ID + ": " + in.Assumptions
			}
		}
		invalidate(r)
		if in.Status == "unavailable" {
			r.Blockers = append(r.Blockers, "required prerequisite unavailable; resolve it before repair")
		}
		remember(r, "record", in.RequestID, originalInput)
		keep = true
		return nil
	})
}
func (s *Service) finishCycle(ctx context.Context, r *Record, index int, in RecordInput) error {
	c := r.Cycles[index]
	if c.Status != "running" || c.Owner != in.Owner {
		return invalid("cycle is completed or owned by another conversation")
	}
	if runningOperation(*r) {
		return invalid("finish native operations before closing the repair cycle")
	}
	if !slices.Equal(c.Checks, requiredIDs(*r)) {
		return invalid("required verification changed during a cycle; rebind/resolve explicitly")
	}
	passed := true
	for _, id := range c.Checks {
		found := false
		for i := len(r.Operations) - 1; i >= 0; i-- {
			o := r.Operations[i]
			if o.CycleID == c.ID && o.CheckID == id {
				found = true
				if !checkPass(o, observed(*r).Hash) {
					passed = false
				}
				spec, _ := checkSpec(*r, id)
				if checkInputBlocker(ctx, r.RepositoryPath, spec, o) != nil {
					passed = false
				}
				break
			}
		}
		if !found {
			passed = false
		}
	}
	var freshnessIssue string
	if e := s.contractFresh(ctx, *r); e != nil {
		passed = false
		freshnessIssue = e.Error()
	} else {
		live, e := s.work.RequirementsSnapshot(ctx, r.RepositoryPath)
		if e != nil {
			passed = false
			freshnessIssue = e.Error()
		} else {
			if live.Hash != observed(*r).Hash {
				passed = false
				freshnessIssue = "source changed before repair-cycle completion"
			}
			_ = workspace.RemoveSnapshot(live.Path)
		}
	}
	r.Cycles[index].FinishedAt = time.Now().UTC()
	if passed {
		r.Cycles[index].Status = "passed"
		r.FailureEpisode = false
		r.FailedCycles = 0
		r.RepairLimit = 3
	} else {
		r.Cycles[index].Status = "failed"
		r.FailureEpisode = true
		r.FailedCycles++
	}
	invalidate(r)
	if freshnessIssue != "" {
		r.Blockers = append(r.Blockers, bounded(runner.Redact(freshnessIssue), 4096))
	}
	remember(r, "record", in.RequestID, in)
	return nil
}
func checkPass(o Operation, source string) bool {
	return o.Kind == "check" && o.Status == "passed" && o.Before.Hash == source && o.After.Hash == source && o.Evidence != nil
}
func (s *Service) reviewBlockers(ctx context.Context, r Record) []string {
	var out []string
	if owner, e := nativeOwner(r); e != nil {
		out = append(out, e.Error())
	} else if owner != "" {
		out = append(out, "native operation/repair cycle remains open")
	}
	var claim string
	if e := s.db.QueryRowContext(ctx, "SELECT stage FROM native_claims WHERE project=?", r.RepositoryPath).Scan(&claim); e == nil && claim != r.ID {
		out = append(out, "another implementation stage owns native work in this project")
	}
	c := current(r)
	if c == nil {
		return append(out, "capture a candidate before review")
	}
	for _, x := range c.Coverage {
		if x.Kind == "unknown" {
			out = append(out, "unknown attribution: "+x.Path)
		}
	}
	out = append(out, c.BlockingLimitations...)
	return out
}
func (s *Service) checkBlockers(ctx context.Context, r Record) []string {
	out := s.reviewBlockers(ctx, r)
	c := current(r)
	if c == nil {
		return out
	}
	if hash(c.Checks) != hash(r.Checks) {
		out = append(out, "required verification mapping changed after candidate capture")
	}
	for _, spec := range r.Checks {
		if !spec.Required {
			continue
		}
		found := false
		for i := len(r.Operations) - 1; i >= 0; i-- {
			o := r.Operations[i]
			if o.CheckID == spec.ID && o.Kind == "check" && o.ContractHash == hash(r.Contract) {
				found = true
				if !checkPass(o, c.Snapshot.Hash) {
					out = append(out, fmt.Sprintf("required check %s is %s or stale", spec.ID, o.Status))
				}
				if e := checkInputBlocker(ctx, r.RepositoryPath, spec, o); e != nil {
					out = append(out, "required check "+spec.ID+" inputs: "+e.Error())
				}
				break
			}
		}
		if !found {
			out = append(out, "required check unexecuted: "+spec.ID)
		}
	}
	if r.FailureEpisode {
		out = append(out, "required failure episode remains unresolved")
	}
	if r.PrerequisiteBlocked != "" {
		out = append(out, "required prerequisite unavailable: "+r.PrerequisiteBlocked)
	}
	for _, f := range r.Findings {
		if f.Material && f.Status != "resolved" {
			out = append(out, "unresolved material finding: "+f.ID)
		}
	}
	for _, response := range r.Responses {
		if response.Material && response.Disposition == "unresolved" {
			out = append(out, "Coordinator material objection: "+response.FindingID)
		}
	}
	if len(r.Attempts) == 0 {
		out = append(out, "candidate has not completed Claude review")
	} else {
		a := r.Attempts[len(r.Attempts)-1]
		if a.Status != "reviewed" || a.Review == nil || a.InputHash != c.InputHash {
			out = append(out, "latest candidate lacks a completed exact-input review")
		} else if !a.Review.Endorsed {
			out = append(out, "Claude has not endorsed current input")
		}
	}
	return out
}
