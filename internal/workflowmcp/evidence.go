package workflowmcp

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"

	"developeragent/internal/consultation"
	"developeragent/internal/implementation"
	"developeragent/internal/planning"
	"developeragent/internal/requirements"
	"developeragent/internal/workspace"
)

// TaskEvidence reads saved stages for advisory consultation. No status
// refresh, recovery, or execution transition runs while reading an attachment.
type TaskEvidence struct {
	Requirements   *requirements.Service
	Planning       *planning.Service
	Implementation *implementation.Service
}

type sourceReference struct {
	Task   consultation.TaskRef `json:"task"`
	Input  string               `json:"saved_input"`
	Source string               `json:"saved_source"`
	Basis  string               `json:"basis"`
}

func (e TaskEvidence) ResolveConsultationEvidence(ctx context.Context, task consultation.TaskRef) (consultation.TaskEvidence, error) {
	out := consultation.TaskEvidence{Documents: make(map[string][]byte)}
	ref := sourceReference{Task: task}
	put := func(name, body string) {
		if body != "" {
			out.Documents[name] = []byte(body)
		}
	}
	switch task.Stage {
	case "requirements":
		r, err := e.Requirements.ConsultationRecord(ctx, task.ID)
		if err != nil {
			return out, err
		}
		out.RepositoryPath, out.Snapshot = r.RepositoryPath, r.Snapshot
		ref.Input, ref.Basis = r.ContextHash, "Saved requirements input"
		put("ticket.md", r.Context)
		put("reconciled-requirements.md", r.FinalAssessment)
		if r.FinalAssessment == "" {
			out.Limitations = append(out.Limitations, "This requirements record has no reconciled assessment.")
		}
		if r.SupersededBy != "" {
			out.Historical = true
			out.Limitations = append(out.Limitations, "This requirements record has been superseded.")
		}
	case "plan":
		r, err := e.Planning.ConsultationRecord(ctx, task.ID)
		if err != nil {
			return out, err
		}
		out.RepositoryPath, out.Snapshot = r.RepositoryPath, r.Snapshot
		requirement := r.Requirements
		ref.Input, ref.Basis = requirement.Hash, "Saved planning evidence before a plan version"
		if count := len(r.Versions); count > 0 {
			v := r.Versions[count-1]
			requirement = v.Requirements
			out.Snapshot = v.Snapshot
			ref.Input, ref.Basis = v.InputHash, "Source captured for the saved plan version"
			put("plan.md", v.Text)
			if v.Requirements.ID != r.Requirements.ID || r.Status == "needs_requirements" {
				out.Historical = true
				out.Limitations = append(out.Limitations, "This plan version was saved for earlier requirements.")
			}
		} else {
			out.Limitations = append(out.Limitations, "This planning record has no submitted plan version.")
		}
		put("ticket.md", requirement.Context)
		put("reconciled-requirements.md", requirement.Report)
	case "implementation":
		r, contract, err := e.Implementation.ConsultationRecord(ctx, task.ID)
		if err != nil {
			return out, err
		}
		out.RepositoryPath, out.Snapshot = r.RepositoryPath, r.Baseline
		ref.Input, ref.Basis = contract.Plan.InputHash, "Pre-implementation baseline"
		put("ticket.md", contract.Requirements.Context)
		put("reconciled-requirements.md", contract.Requirements.Report)
		put("plan.md", contract.Plan.Text)
		if count := len(r.Candidates); count > 0 {
			p := r.Candidates[count-1]
			out.Snapshot = p.Snapshot
			ref.Input, ref.Basis = p.InputHash, "Saved candidate and its recorded change and check evidence"
			if contract.ProofHash != r.Contract.ProofHash || contract.Plan.InputHash != r.Contract.Plan.InputHash {
				out.Historical = true
				out.Limitations = append(out.Limitations, "The saved candidate belongs to a prior implementation contract.")
			}
			out.Limitations = append(out.Limitations, p.Limitations...)
			out.Limitations = append(out.Limitations, p.BlockingLimitations...)
			documents, err := implementation.ConsultationCandidateDocuments(ctx, p)
			if err != nil {
				return out, err
			}
			maps.Copy(out.Documents, documents)
		} else {
			out.Limitations = append(out.Limitations, "No saved implementation candidate is available. The saved source is the baseline.")
		}
	default:
		return out, errors.New("select a requirements, plan, or implementation record")
	}
	if out.RepositoryPath == "" {
		out.Snapshot = workspace.Snapshot{}
		out.Limitations = append(out.Limitations, "The selected record is context-only.")
	}
	ref.Source = out.Snapshot.Hash
	doc, err := json.Marshal(ref)
	if err != nil {
		return out, err
	}
	out.Documents["saved-evidence.json"] = doc
	identity, err := json.Marshal(struct {
		Path        string
		Documents   map[string][]byte
		Limitations []string
		Historical  bool
	}{out.RepositoryPath, out.Documents, out.Limitations, out.Historical})
	if err != nil {
		return out, err
	}
	sum := sha256.Sum256(identity)
	out.Identity = hex.EncodeToString(sum[:])
	return out, nil
}
