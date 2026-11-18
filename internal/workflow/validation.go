package workflow

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"

	"developeragent/internal/model"
	"developeragent/internal/store"
)

var idPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,79}$`)

func decode(raw string, v any) error {
	rv := reflect.ValueOf(v)
	if rv.Kind() != reflect.Pointer || rv.IsNil() {
		return errors.New("JSON output target must be a pointer")
	}
	rv.Elem().Set(reflect.Zero(rv.Elem().Type()))
	raw = strings.TrimSpace(raw)
	if strings.HasPrefix(raw, "```") {
		lines := strings.Split(raw, "\n")
		if len(lines) > 2 && strings.TrimSpace(lines[len(lines)-1]) == "```" {
			raw = strings.Join(lines[1:len(lines)-1], "\n")
		}
	}
	d := json.NewDecoder(bytes.NewBufferString(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return fmt.Errorf("invalid structured output: %w", err)
	}
	var extra any
	if err := d.Decode(&extra); err != io.EOF {
		return errors.New("trailing data after JSON output")
	}
	return nil
}
func validateRequirements(r model.Requirements) error {
	if r.Gate != "READY TO PLAN" && r.Gate != "PARTIALLY READY" && r.Gate != "HOLD" {
		return errors.New("requirements gate must be READY TO PLAN, PARTIALLY READY or HOLD")
	}
	if strings.TrimSpace(r.Outcome) == "" || strings.TrimSpace(r.Markdown) == "" || len(r.Items) == 0 {
		return errors.New("requirements must contain a business outcome and individual requirements")
	}
	seen := map[string]bool{}
	for _, v := range r.Items {
		if !idPattern.MatchString(v.ID) || seen[v.ID] {
			return errors.New("missing or duplicate requirement ID")
		}
		seen[v.ID] = true
		if strings.TrimSpace(v.Text) == "" || strings.TrimSpace(v.Source) == "" || strings.TrimSpace(v.Reason) == "" {
			return fmt.Errorf("%s lacks requested behavior, source or reasoning", v.ID)
		}
		if !oneOf(v.Classification, "READY", "CLARIFY", "CHALLENGE", "BLOCKED") || !oneOf(v.Evidence, "Verified", "Stated", "Inferred", "Unknown") || !oneOf(v.Impact, "High", "Medium", "Low") {
			return fmt.Errorf("%s has invalid evidence/classification/impact", v.ID)
		}
		if v.Classification == "READY" && len(v.Acceptance) == 0 {
			return fmt.Errorf("%s has no acceptance criteria", v.ID)
		}
	}
	return nil
}
func validatePlan(p model.Plan, t model.Task, r model.Repository) error {
	if p.ScopeHash != t.ScopeHash || t.Scope == nil {
		return errors.New("plan does not bind to approved scope")
	}
	if p.Summary == "" || p.Markdown == "" || len(p.Files) == 0 {
		return errors.New("plan must contain design and affected files")
	}
	for _, f := range p.Files {
		if !safeRelative(f) {
			return fmt.Errorf("invalid affected path %q", f)
		}
	}
	checks := map[string]bool{}
	for _, c := range r.Checks {
		checks[c.Name] = true
	}
	seen := map[string]bool{}
	for _, a := range p.Acceptance {
		if seen[a.RequirementID] {
			return errors.New("duplicate acceptance mapping")
		}
		seen[a.RequirementID] = true
		if a.Method == "" || len(a.CheckNames) == 0 {
			return fmt.Errorf("%s needs an execution-backed acceptance mapping", a.RequirementID)
		}
		for _, c := range a.CheckNames {
			if !checks[c] {
				return fmt.Errorf("unknown configured check %q", c)
			}
		}
	}
	for _, v := range t.Scope.Requirements {
		if !seen[v.ID] {
			return fmt.Errorf("missing acceptance mapping for %s", v.ID)
		}
	}
	if len(seen) != len(t.Scope.Requirements) {
		return errors.New("plan maps requirements outside approved scope")
	}
	return nil
}
func normalizeReview(r *model.Review) error {
	if strings.TrimSpace(r.Summary) == "" || r.Findings == nil {
		return errors.New("review must include an independent summary and explicit findings array (empty if no issues)")
	}
	seen := map[string]bool{}
	for i := range r.Findings {
		f := &r.Findings[i]
		if !oneOf(f.Severity, "critical", "high", "medium", "low", "suggestion") || f.Title == "" || f.Evidence == "" || f.Impact == "" || f.Remedy == "" {
			return errors.New("finding lacks severity, title, evidence, impact or remedy")
		}
		if f.File != "" && !safeRelative(f.File) {
			return errors.New("finding path must be relative to the reviewed repository")
		}
		if f.Line < 0 {
			return errors.New("invalid finding line")
		}
		f.ID = "F-" + store.Hash([]string{f.File, strings.ToLower(strings.TrimSpace(f.Title))})[:12]
		if seen[f.ID] {
			return errors.New("duplicate finding")
		}
		seen[f.ID] = true
		if f.Status == "" {
			f.Status = "open"
		}
		if !oneOf(f.Status, "open", "accepted", "fixed", "verified", "rejected-with-evidence", "disputed", "deferred") {
			return errors.New("invalid finding status")
		}
	}
	return nil
}
func releaseGate(t model.Task) error {
	if t.Scope == nil || t.Plan == nil || t.ScopeHash != store.Hash(t.Scope) || t.ApprovedPlanHash != store.Hash(t.Plan) {
		return errors.New("scope/plan approvals are missing or stale")
	}
	if len(t.Checks) == 0 {
		return errors.New("no checks were executed")
	}
	checks := map[string]bool{}
	for _, c := range t.Checks {
		if c.ExitCode != 0 || c.SnapshotHash != t.SnapshotHash {
			return fmt.Errorf("check %s failed or ran against a different snapshot", c.Name)
		}
		checks[c.Name] = true
	}
	if len(t.Reviews) == 0 {
		return errors.New("independent review missing")
	}
	r := t.Reviews[len(t.Reviews)-1]
	if t.SnapshotHash == "" || r.SnapshotHash != t.SnapshotHash {
		return errors.New("independent review does not cover the current candidate snapshot")
	}
	if r.Reviewer == t.Implementer || r.Reviewer != t.Reviewer {
		return errors.New("review must come from the independent assigned provider")
	}
	if len(r.ScopeDrift) > 0 {
		return errors.New("review identified scope drift")
	}
	for _, f := range r.Findings {
		if oneOf(f.Severity, "critical", "high", "medium") && !oneOf(f.Status, "verified") {
			return fmt.Errorf("unresolved material finding %s", f.ID)
		}
	}
	v := t.Verification
	if v == nil || v.SnapshotHash != t.SnapshotHash || v.Recommendation != "READY_FOR_HUMAN_REVIEW" || len(v.ScopeDrift) > 0 {
		return errors.New("verification did not recommend release or identified scope drift")
	}
	seen := map[string]bool{}
	for _, c := range v.Criteria {
		if seen[c.RequirementID] || c.Status != "verified" || c.Evidence == "" || len(c.CheckNames) == 0 {
			return fmt.Errorf("criterion %s is missing, duplicated or unverified", c.RequirementID)
		}
		seen[c.RequirementID] = true
		for _, n := range c.CheckNames {
			if !checks[n] {
				return fmt.Errorf("criterion %s cites a check without passing evidence", c.RequirementID)
			}
		}
	}
	for _, r := range t.Scope.Requirements {
		if !seen[r.ID] {
			return fmt.Errorf("requirement %s has no verification evidence", r.ID)
		}
	}
	if len(seen) != len(t.Scope.Requirements) {
		return errors.New("verification includes unapproved requirements")
	}
	return nil
}
func safeRelative(p string) bool {
	return p != "" && p != "." && !filepath.IsAbs(p) && filepath.Clean(p) == p && p != ".." && !strings.HasPrefix(p, "../") && !strings.Contains(p, "\\") && !strings.ContainsRune(p, 0)
}
func oneOf(v string, values ...string) bool {
	for _, s := range values {
		if s == v {
			return true
		}
	}
	return false
}
func active(s model.State) bool {
	return oneOf(string(s), string(model.Intake), string(model.RequirementsReview), string(model.Planning), string(model.Queued), string(model.Implementing), string(model.Testing), string(model.PeerReview), string(model.Rework), string(model.Verifying))
}
