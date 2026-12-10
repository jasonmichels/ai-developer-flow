package implementation

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"time"

	"developeragent/internal/pairedreview"
	"developeragent/internal/runner"
	"developeragent/internal/workflowhost"
	"developeragent/internal/workspace"
)

// Corrections retain their original transition identity. A later edit to the
// same path is a distinct transition and cannot borrow earlier attribution.
func allCoverage(r Record) []Coverage {
	out := []Coverage{}
	indexes := map[string]int{}
	for _, o := range r.Observations {
		for _, c := range o.Coverage {
			if i, ok := indexes[c.TransitionID]; ok {
				out[i] = c
			} else {
				indexes[c.TransitionID] = len(out)
				out = append(out, c)
			}
		}
	}
	return out
}

func verifyCoverage(ctx context.Context, r Record) error {
	if len(r.Observations) == 0 {
		return nil
	}
	previous := r.Baseline
	a, err := workspace.SnapshotManifest(ctx, previous)
	if err != nil {
		return err
	}
	known := map[string]Coverage{}
	for seq, o := range r.Observations {
		if o.PreviousHash != previous.Hash {
			return invalid("observation chain is broken")
		}
		b, e := workspace.SnapshotManifest(ctx, o.Snapshot)
		if e != nil {
			return e
		}
		paths := workspace.ChangedManifestPaths(previous, o.Snapshot, a, b)
		wanted := map[string]Coverage{}
		for _, c := range transitionCoverage(previous, o.Snapshot, seq, paths, a, b, "unknown", "", "") {
			wanted[c.TransitionID] = c
		}
		seen := map[string]bool{}
		for _, c := range o.Coverage {
			if seen[c.TransitionID] {
				return invalid("duplicate coverage transition")
			}
			seen[c.TransitionID] = true
			original, ok := wanted[c.TransitionID]
			if !ok {
				original, ok = known[c.TransitionID]
			}
			if !ok || original.Path != c.Path || original.Before != c.Before || original.After != c.After {
				return invalid("coverage does not describe an observed transition")
			}
			switch c.Kind {
			case "task", "check":
				found := false
				for _, op := range r.Operations {
					if op.ID == c.OperationID && op.Status != "running" && op.Evidence != nil && op.Before.Hash == previous.Hash && op.After.Hash == o.Snapshot.Hash {
						before, declared := op.ExpectedFiles[c.Path]
						after, confirmed := op.RecordedFiles[c.Path]
						found = declared && confirmed && before == c.Before && after == c.After && ((c.Kind == "task" && op.Kind == "edit") || (c.Kind == "check" && op.Kind == "check"))
						break
					}
				}
				if !found {
					return invalid("task/check coverage lacks matching native intent and completion")
				}
			case "user":
				if !textOK(c.UserInstruction, 64<<10) || !textOK(c.Rationale, 64<<10) {
					return invalid("user attribution requires actual direction and rationale")
				}
			case "unrelated":
				if !textOK(c.Rationale, 64<<10) {
					return invalid("unrelated attribution requires a scope rationale")
				}
			case "unknown":
			default:
				return invalid("unsupported coverage classification")
			}
			known[c.TransitionID] = c
			delete(wanted, c.TransitionID)
		}
		if len(wanted) != 0 {
			return invalid("observed source delta lacks full coverage")
		}
		previous, a = o.Snapshot, b
	}
	return nil
}

func checkEvidence(r Record) []Operation {
	byID := map[string]Operation{}
	contract := hash(r.Contract)
	for _, o := range r.Operations {
		if o.Kind == "check" && o.ContractHash == contract {
			byID[o.CheckID] = o
		}
	}
	ids := make([]string, 0, len(byID))
	for id := range byID {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	result := []Operation{}
	for _, id := range ids {
		result = append(result, byID[id])
	}
	return result
}

func checkApplicability(ctx context.Context, r Record, source string) map[string]string {
	out := map[string]string{}
	latest := map[string]Operation{}
	for _, o := range checkEvidence(r) {
		latest[o.CheckID] = o
	}
	for _, spec := range r.Checks {
		op, ok := latest[spec.ID]
		if !ok {
			out[spec.ID] = "unexecuted"
			continue
		}
		if e := checkInputBlocker(ctx, r.RepositoryPath, spec, op); e != nil {
			out[spec.ID] = "unavailable/stale inputs: " + bounded(runner.Redact(e.Error()), 4096)
		} else if !checkPass(op, source) {
			out[spec.ID] = op.Status + "; not a passing check on this source"
		} else {
			out[spec.ID] = "passed/current (native reported evidence)"
		}
	}
	return out
}

func candidateIdentity(r Record, p Candidate) string {
	parts := []any{p.ContractHash, r.Baseline.Hash, p.Snapshot.Hash, p.Bundle.Hash, p.CoverageHash, p.EvidenceHash, p.Checks, p.CheckApplicability, p.Responses, p.Findings, p.Limitations, p.BlockingLimitations, p.ScopeReason, r.SkillHash}
	if p.Author != "" {
		parts = append(parts, p.Author)
	}
	return hash(parts)
}
func (s *Service) sealCandidate(r *Record, p *Candidate) error {
	p.InputHash = candidateIdentity(*r, *p)
	p.Artifact = ""
	body, e := json.MarshalIndent(p, "", "  ")
	if e != nil {
		return e
	}
	p.Artifact, e = s.artifact(r.ID, "candidate", string(body))
	return e
}
func (s *Service) verifyCandidate(r Record, p Candidate) error {
	if p.InputHash != candidateIdentity(r, p) || p.CoverageHash != hash(p.Coverage) {
		return invalid("candidate input identity changed")
	}
	artifact := p.Artifact
	p.Artifact = ""
	body, e := json.MarshalIndent(p, "", "  ")
	if e != nil {
		return e
	}
	expected := filepath.Join(s.data, "artifacts", r.ID, "candidate-"+digest(string(body))+".md")
	if artifact != expected {
		return invalid("candidate artifact identity changed")
	}
	st, e := os.Lstat(artifact)
	if e != nil {
		return e
	}
	if !st.Mode().IsRegular() || st.Size() > 32<<20 {
		return invalid("invalid candidate artifact")
	}
	actual, e := os.ReadFile(artifact)
	if e != nil {
		return e
	}
	if !bytes.Equal(actual, body) {
		return invalid("immutable candidate artifact changed")
	}
	return nil
}

var leadFindingID = regexp.MustCompile(`^C[1-9][0-9]{0,5}$`)

func (s *Service) updateLeadFindings(r *Record, findings []Finding) error {
	indexes := map[string]int{}
	for i, f := range r.Findings {
		indexes[f.ID] = i
	}
	seen := map[string]bool{}
	for _, f := range findings {
		if !leadFindingID.MatchString(f.ID) || seen[f.ID] || !textOK(f.Summary, 64<<10) || !textOK(f.Evidence, 64<<10) || (f.Status != "open" && f.Status != "resolved") {
			return invalid("coordinator findings need unique C-number identities, evidence and explicit status")
		}
		seen[f.ID] = true
		f.Summary = runner.Redact(f.Summary)
		f.Evidence = runner.Redact(f.Evidence)
		if i, ok := indexes[f.ID]; ok {
			old := r.Findings[i]
			if old.Author != f.Author || workflowhost.Validate(old.Author) != nil {
				return invalid("finding author cannot change")
			}
			if old.Author != s.Lead() && old.Summary != f.Summary {
				return invalid("a different coordinator can respond to this finding or record a new finding, but cannot rewrite its summary")
			}
			if old.Material && old.Status != "resolved" && f.Status != "resolved" {
				f.Material = true
			}
			f.UpdatedBy = old.UpdatedBy
			if old != f {
				f.UpdatedBy = s.Lead()
			}
			r.Findings[i] = f
		} else {
			f.UpdatedBy = "" // Attribution is derived from this service, never from the client.
			if f.Author != s.Lead() {
				return invalid("new findings must identify the current coordinator as their author")
			}
			if f.Status != "open" {
				return invalid("new coordinator findings cannot be pre-resolved")
			}
			r.Findings = append(r.Findings, f)
		}
	}
	return nil
}

func (s *Service) Update(ctx context.Context, in UpdateInput) (Record, error) {
	return s.edit(ctx, in.ID, func(r *Record) error {
		if yes, e := replay(*r, "update", in.RequestID, in); yes {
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
		if owner, e := nativeOwner(*r); e != nil || owner != "" {
			return invalid("finish or explicitly stop native work before candidate capture")
		}
		if !textOK(in.ScopeReason, 64<<10) || len(in.Limitations)+len(in.BlockingLimitations) > 128 || len(in.Classifications) > 10000 {
			return invalid("bounded scope rationale and evidence classifications required")
		}
		for _, v := range append(append([]string(nil), in.Limitations...), in.BlockingLimitations...) {
			if !textOK(v, 64<<10) {
				return invalid("invalid limitation")
			}
		}
		if e := s.contractFresh(ctx, *r); e != nil {
			return e
		}
		if e := verifyCoverage(ctx, *r); e != nil {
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
		before := observed(*r)
		paths, e := workspace.ChangedPaths(ctx, before, snap)
		if e != nil {
			return e
		}
		if len(paths) > 0 {
			a, e := workspace.SnapshotManifest(ctx, before)
			if e != nil {
				return e
			}
			b, e := workspace.SnapshotManifest(ctx, snap)
			if e != nil {
				return e
			}
			r.Observations = append(r.Observations, Observation{Snapshot: snap, PreviousHash: before.Hash, Coverage: transitionCoverage(before, snap, len(r.Observations), paths, a, b, "unknown", "", "Source changed outside a confirmed native operation"), At: time.Now().UTC()})
		}
		coverage := allCoverage(*r)
		corrections := []Coverage{}
		seen := map[string]bool{}
		for _, cl := range in.Classifications {
			if cl.Kind != "unknown" && cl.Kind != "user" && cl.Kind != "unrelated" {
				return invalid("manual classification cannot fabricate native task/check provenance")
			}
			if !textOK(cl.Rationale, 64<<10) || cl.Kind == "user" && !textOK(cl.UserInstruction, 64<<10) {
				return invalid("classification requires actual rationale and user direction where applicable")
			}
			matches := []Coverage{}
			for _, c := range coverage {
				if (cl.TransitionID == "" || cl.TransitionID == c.TransitionID) && c.Path == cl.Path && c.Before == cl.Before && c.After == cl.After {
					matches = append(matches, c)
				}
			}
			if len(matches) != 1 || seen[matches[0].TransitionID] {
				return invalid("classification must uniquely match a real transition; supply transition_id when ambiguous")
			}
			c := matches[0]
			seen[c.TransitionID] = true
			c.Kind = cl.Kind
			c.OperationID = ""
			c.Rationale = runner.Redact(cl.Rationale)
			c.UserInstruction = runner.Redact(cl.UserInstruction)
			corrections = append(corrections, c)
		}
		if len(corrections) > 0 {
			latest := observed(*r)
			r.Observations = append(r.Observations, Observation{Snapshot: latest, PreviousHash: latest.Hash, Coverage: corrections, At: time.Now().UTC()})
		}
		if e = verifyCoverage(ctx, *r); e != nil {
			return e
		}
		if len(in.AdditionalChecks) > 0 {
			checks := append(append([]CheckSpec(nil), r.Checks...), in.AdditionalChecks...)
			if e = validateChecks(checks, r.RepositoryPath); e != nil {
				return e
			}
			r.Checks = checks
		}
		if e = s.updateLeadFindings(r, in.CodexFindings); e != nil {
			return e
		}
		if e = reviewValidateResponses(r.Findings, in.Responses, r.Responses); e != nil {
			return e
		}
		r.Responses = append([]Response(nil), in.Responses...)
		for i := range r.Responses {
			r.Responses[i].Rationale = runner.Redact(r.Responses[i].Rationale)
		}
		candidateSource := observed(*r)
		diff, e := sourceDiff(ctx, r.Baseline, candidateSource)
		if e != nil {
			return e
		}
		evidence := checkEvidence(*r)
		ids := []string{}
		for _, o := range evidence {
			ids = append(ids, o.ID)
		}
		p := Candidate{Author: s.Lead(), Number: len(r.Candidates) + 1, ContractHash: hash(r.Contract), EvidenceHash: hash(evidence), Snapshot: candidateSource, DiffFile: candidateDiffFile, Coverage: allCoverage(*r), Checks: append([]CheckSpec(nil), r.Checks...), CheckIDs: ids, Responses: append([]Response(nil), r.Responses...), Findings: append([]Finding(nil), r.Findings...), ScopeReason: runner.Redact(in.ScopeReason), Limitations: append([]string(nil), in.Limitations...)}
		// Keep the complete diff in the sealed bundle. Avoid duplicating a
		// large document in every journal revision and status response.
		if len(diff) <= inlineDiffLimit {
			p.Diff = diff
		}
		for i := range p.Limitations {
			p.Limitations[i] = runner.Redact(p.Limitations[i])
		}
		p.BlockingLimitations = append([]string(nil), in.BlockingLimitations...)
		for i := range p.BlockingLimitations {
			p.BlockingLimitations[i] = runner.Redact(p.BlockingLimitations[i])
		}
		p.CoverageHash = hash(p.Coverage)
		p.CheckApplicability = checkApplicability(ctx, *r, p.Snapshot.Hash)
		docs, e := reviewDocuments(*r, p, diff, evidence)
		if e != nil {
			return e
		}
		p.Bundle, e = workspace.ComposeReviewBundle(ctx, filepath.Join(s.data, "snapshots"), reviewSourceTrees(*r, candidateSource), docs)
		if e != nil {
			return e
		}
		bundleKeep := false
		defer func() {
			if !bundleKeep {
				_ = workspace.RemoveSnapshot(p.Bundle.Path)
			}
		}()
		if e = s.sealCandidate(r, &p); e != nil {
			return e
		}
		if e = s.plans.ValidateImplementationContract(ctx, r.Contract); e != nil {
			return e
		}
		if prev := current(*r); prev != nil && prev.InputHash != p.InputHash {
			r.cancelAdvisories = pairedreview.SupersededReason
		}
		r.Candidates = append(r.Candidates, p)
		invalidate(r)
		r.RetryAllowed = false
		remember(r, "update", in.RequestID, in)
		bundleKeep = true
		keep = len(paths) > 0
		return nil
	})
}
