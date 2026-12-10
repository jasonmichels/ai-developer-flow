package workflowmcp

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"developeragent/internal/consultation"
	"developeragent/internal/implementation"
	"developeragent/internal/pairedreview"
	"developeragent/internal/planning"
	"developeragent/internal/requirements"
	"developeragent/internal/runner"
	"developeragent/internal/workflowcatalog"
	"developeragent/internal/workflowhost"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type consultationReviewer struct{}

func (consultationReviewer) Run(_ context.Context, req runner.Request) (runner.Result, error) {
	if req.Provider != "claude" || (!req.ReadOnly && req.NormalProject == "") {
		return runner.Result{}, errors.New("unexpected provider invocation")
	}
	if req.BeforeStart != nil {
		release, err := req.BeforeStart()
		if err != nil {
			return runner.Result{LaunchState: runner.LaunchNotStarted}, err
		}
		release()
	}
	if req.OnStarted != nil {
		if err := req.OnStarted(); err != nil {
			return runner.Result{LaunchState: runner.LaunchStarted}, err
		}
	}
	result := runner.Result{Completed: true, LaunchState: runner.LaunchStarted}
	switch req.Role {
	case "consultation":
		ticket, err := os.ReadFile(filepath.Join(req.CWD, "task", "ticket.md"))
		if err != nil || string(ticket) != "Keep the user note intact." {
			return result, errors.New("saved ticket evidence is missing")
		}
		fields := strings.Fields(req.Prompt)
		body, err := json.Marshal(consultation.Answer{
			InputHash: fields[len(fields)-1], Answer: "Keep the note as a baseline file.",
			Evidence: []string{"task/ticket.md"}, Limitations: []string{},
		})
		result.Output = string(body)
		return result, err
	case "requirements-review":
		result.Output = `{"report":"Preserve the original note.","gate":"READY TO PLAN","concerns":[]}`
	case "plan-review":
		_, payload, ok := strings.Cut(req.Prompt, "JSON_INPUT:\n")
		var input struct {
			Hash string `json:"input_hash"`
		}
		if !ok || json.Unmarshal([]byte(payload), &input) != nil || input.Hash == "" {
			return result, errors.New("plan input hash missing")
		}
		body, err := json.Marshal(planning.Assessment{InputHash: input.Hash, Report: "Mapped baseline verification.", Endorsed: true, Findings: []planning.Finding{}})
		result.Output = string(body)
		return result, err
	default:
		return result, errors.New("unexpected Claude role")
	}
	return result, nil
}

func call[Output any](t *testing.T, ctx context.Context, c *mcp.ClientSession, name string, in any) Output {
	t.Helper()
	var out Output
	r, err := c.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: in})
	if err != nil || r.IsError {
		t.Fatalf("%s: %v (%#v)", name, err, r)
	}
	b, err := json.Marshal(r.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestInstalledCompositionFindsAndConsultsSavedTask(t *testing.T) {
	for _, host := range []string{workflowhost.Codex, workflowhost.Antigravity} {
		t.Run(host, func(t *testing.T) { testInstalledComposition(t, host) })
	}
}

func testInstalledComposition(t *testing.T, host string) {
	data, project := t.TempDir(), t.TempDir()
	referenceNote := filepath.Join(t.TempDir(), "reference-note.txt")
	if err := os.WriteFile(referenceNote, []byte("original user file\n"), 0600); err != nil {
		t.Fatal(err)
	}
	clientPath, clientReference := project, referenceNote
	if runtime.GOOS == "linux" {
		t.Setenv("WSL_DISTRO_NAME", "Fixture")
		windowsPath := func(path string) string {
			return "\\\\wsl.localhost\\Fixture" + strings.ReplaceAll(path, "/", "\\")
		}
		clientPath, clientReference = windowsPath(project), windowsPath(referenceNote)
	}
	t.Cleanup(func() {
		_ = filepath.WalkDir(data, func(path string, d fs.DirEntry, err error) error {
			if err == nil && d.IsDir() {
				return os.Chmod(path, 0700)
			}
			return err
		})
	})
	if err := os.WriteFile(filepath.Join(project, "note.txt"), []byte("original user file\n"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	reviewer := consultationReviewer{}
	req, err := requirements.Open(data, reviewer)
	if err != nil {
		t.Fatal(err)
	}
	defer req.Close()
	plans, err := planning.Open(filepath.Join(data, "planning"), reviewer, req)
	if err != nil {
		t.Fatal(err)
	}
	defer plans.Close()
	impl, err := implementation.Open(filepath.Join(data, "implementation"), reviewer, plans)
	if err != nil {
		t.Fatal(err)
	}
	defer impl.Close()
	catalog, err := workflowcatalog.Open(data)
	if err != nil {
		t.Fatal(err)
	}
	defer catalog.Close()
	consult, err := consultation.Open(filepath.Join(data, "consultation"), reviewer, TaskEvidence{req, plans, impl})
	if err != nil {
		t.Fatal(err)
	}
	defer consult.Close()
	req.Host, plans.Host, impl.Host, consult.Host = host, host, host, host
	server := New(req, plans, impl, consult, catalog)
	var manager *pairedreview.Manager
	if host == workflowhost.Antigravity {
		if _, err := pairedreview.Configure(data, project, "enable"); err != nil {
			t.Fatal(err)
		}
		manager, err = pairedreview.OpenForHost(data, func(ctx context.Context, dir, prompt, input, bundle string) (string, string, error) {
			if dir != project || input == "" || bundle == "" {
				return "", "", errors.New("unexpected advisory input")
			}
			return "Independently verified the note.", "", nil
		}, host)
		if err != nil {
			t.Fatal(err)
		}
		defer manager.Close()
		for _, attach := range []func(*pairedreview.Manager) error{req.SetPairedReviews, plans.SetPairedReviews, impl.SetPairedReviews} {
			if err := attach(manager); err != nil {
				t.Fatal(err)
			}
		}
		RegisterAdvisoryStatus(server, manager, host)
	}
	connect := func() *mcp.ClientSession {
		serverTransport, clientTransport := mcp.NewInMemoryTransports()
		session, err := server.Connect(ctx, serverTransport, nil)
		if err != nil {
			t.Fatal(err)
		}
		client, err := mcp.NewClient(&mcp.Implementation{Name: "workflow-test", Version: "1"}, nil).Connect(ctx, clientTransport, nil)
		if err != nil {
			_ = session.Close()
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = session.Close() })
		return client
	}
	client := connect()
	defer client.Close()
	tools, err := client.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Fields("requirements_begin requirements_review requirements_status requirements_reconcile requirements_cancel plan_begin plan_update plan_review plan_reconcile plan_continue plan_status plan_cancel impl_begin impl_intent impl_record impl_update impl_rebind impl_review impl_reconcile impl_continue impl_status impl_cancel consult_start consult_status consult_cancel consult_continue workflow_find workflow_status workflow_record_intent")
	super := make(map[string]bool)
	for _, tool := range tools.Tools {
		super[tool.Name] = true
	}
	if manager != nil {
		want = append(want, "advisory_status")
	}
	if len(super) != len(want) {
		t.Fatalf("got %d tools, expected %d", len(super), len(want))
	}
	for _, name := range want {
		if !super[name] {
			t.Fatalf("missing %s", name)
		}
	}
	original := call[requirements.Record](t, ctx, client, "requirements_begin", requirements.BeginInput{Context: "Keep the user note intact.", RepositoryPath: clientPath})
	saved := call[workflowcatalog.Intent](t, ctx, client, "workflow_record_intent", workflowcatalog.RecordIntentInput{
		RequirementsID: original.ID, RequirementsRevision: original.Revision, RepositoryPath: clientPath, RequestID: "configure-note",
		Action: "configure", Title: "Preserve the note", StopAfter: "requirements", UserInstruction: "Review the note requirements.",
	})
	page := call[workflowcatalog.Page](t, ctx, client, "workflow_find", workflowcatalog.FindInput{RepositoryPath: clientPath, Query: "preserve"})
	if len(page.Tasks) != 1 || page.Tasks[0].Requirements.ID != original.ID || saved.Revision == 0 {
		t.Fatalf("saved task not discoverable: %+v", page)
	}
	ask := call[consultation.Record](t, ctx, client, "consult_start", consultation.StartInput{
		RequestID: "ask-about-note", Question: "What should we preserve?",
		Task: &consultation.TaskRef{Stage: "requirements", ID: page.Tasks[0].Requirements.ID},
	})
	done := call[consultation.Record](t, ctx, client, "consult_status", consultationStatus{ID: ask.ID, WaitSeconds: 5})
	if done.Status != "completed" || done.Answer == nil || done.Used != 1 || done.Answer.InputHash != done.Attempts[0].InputHash {
		t.Fatalf("consultation did not return its exact answer: %+v", done)
	}
	after := call[requirements.Record](t, ctx, client, "requirements_status", map[string]any{"id": original.ID})
	if after.Revision != original.Revision || after.Status != original.Status || after.ClaudeAssessment != nil {
		t.Fatal("consultation advanced the requirements review")
	}

	const userGrant = "Implement the agreed work and pause at plan agreement."
	granted := call[workflowcatalog.Intent](t, ctx, client, "workflow_record_intent", workflowcatalog.RecordIntentInput{
		RequirementsID: original.ID, RequirementsRevision: original.Revision, RepositoryPath: project,
		ExpectedRevision: saved.Revision, RequestID: "grant-note", Action: "authorize", StopAfter: "handoff", UserInstruction: userGrant,
	})
	_ = call[requirements.Record](t, ctx, client, "requirements_review", requirements.ReviewInput{ID: original.ID, CodexAssessment: "R1: Keep note bytes unchanged."})
	r := call[requirements.Record](t, ctx, client, "requirements_status", map[string]any{"id": original.ID, "wait_seconds": 5})
	r = call[requirements.Record](t, ctx, client, "requirements_reconcile", requirements.ReconcileInput{
		ID: r.ID, ExpectedRevision: r.Revision, FinalAssessment: "R1: Keep note bytes unchanged.", Gate: "READY TO PLAN", Decisions: []requirements.Decision{},
	})
	if r.OriginHost != host || r.AssessmentHost != host || r.ReconciledBy != host || ask.OriginHost != host {
		t.Fatal("wrong requirements or consultation author")
	}
	if manager != nil {
		got := call[pairedreview.Status](t, ctx, client, "advisory_status", map[string]any{"id": r.ID, "stage": "requirements", "attempt": 1, "wait_seconds": 5})
		if got.Provider != "codex" || got.Report != "Independently verified the note." || got.Status != "completed" {
			t.Fatalf("wrong advisor: %+v", got)
		}
	}
	p := call[planning.Record](t, ctx, client, "plan_begin", planning.BeginInput{RequirementsID: r.ID, RequestID: "plan-note"})
	p = call[planning.Record](t, ctx, client, "plan_update", planning.UpdateInput{
		ID: p.ID, ExpectedRevision: p.Revision, RequestID: "update-note",
		Plan: "R1: Compare the saved note and workspace note byte for byte.", Responses: []planning.Response{},
	})
	_ = call[planning.Record](t, ctx, client, "plan_review", planning.ReviewInput{ID: p.ID, ExpectedRevision: p.Revision, RequestID: "review-note"})
	p = call[planning.Record](t, ctx, client, "plan_status", map[string]any{"id": p.ID, "wait_seconds": 5})
	input := p.Versions[len(p.Versions)-1].InputHash
	p = call[planning.Record](t, ctx, client, "plan_reconcile", planning.ReconcileInput{
		ID: p.ID, ExpectedRevision: p.Revision, RequestID: "reconcile-note", InputHash: input,
		Responses: []planning.Response{}, CodexEndorsed: true, Summary: "The required note comparison is covered.",
	})
	paused := call[workflowcatalog.Intent](t, ctx, client, "workflow_record_intent", workflowcatalog.RecordIntentInput{
		RequirementsID: r.ID, RequirementsRevision: r.Revision, RepositoryPath: project,
		ExpectedRevision: granted.Revision, RequestID: "pause-note", Action: "pause", UserInstruction: "Pause at plan agreement.",
	})
	if p.Status != "agreed" || !paused.Paused || paused.AuthorizationCurrent || paused.ImplementationInstruction != "" {
		t.Fatalf("plan boundary incorrect: plan=%s intent=%+v", p.Status, paused)
	}
	if err := client.Close(); err != nil {
		t.Fatal(err)
	}

	resumed := connect()
	defer resumed.Close()
	page = call[workflowcatalog.Page](t, ctx, resumed, "workflow_find", workflowcatalog.FindInput{RepositoryPath: project, Query: "preserve"})
	if len(page.Tasks) != 1 || !page.Tasks[0].Paused || page.Tasks[0].Plan == nil || page.Tasks[0].Plan.ID != p.ID || page.Tasks[0].Implementation != nil {
		t.Fatalf("fresh connection did not find the paused plan: %+v", page)
	}
	checkpoint := call[workflowcatalog.Intent](t, ctx, resumed, "workflow_status", workflowcatalog.StatusInput{
		RequirementsID: page.Tasks[0].Requirements.ID, RepositoryPath: clientPath,
	})
	authorized := call[workflowcatalog.Intent](t, ctx, resumed, "workflow_record_intent", workflowcatalog.RecordIntentInput{
		RequirementsID: checkpoint.RequirementsID, RequirementsRevision: checkpoint.RequirementsRevision, RepositoryPath: project,
		ExpectedRevision: checkpoint.Revision, RequestID: "resume-note", Action: "resume", UserInstruction: "Resume the note task.",
	})
	if !authorized.AuthorizationCurrent || authorized.ImplementationInstruction != userGrant {
		t.Fatalf("original grant not restored: %+v", authorized)
	}
	currentPlan := call[planning.Record](t, ctx, resumed, "plan_status", map[string]any{"id": page.Tasks[0].Plan.ID})
	if currentPlan.Status != "agreed" || currentPlan.Used != 1 {
		t.Fatalf("resume changed plan status or budget: %s/%d", currentPlan.Status, currentPlan.Used)
	}
	begin := implementation.BeginInput{
		RequirementsID: checkpoint.RequirementsID, PlanID: currentPlan.ID, InputHash: input, RequestID: "implement-note",
		UserInstruction: authorized.ImplementationInstruction, Checks: []implementation.CheckSpec{{
			ID: "note-bytes", Requirements: []string{"R1"}, PlanReference: "R1 in the plan", Required: true,
			Method: "Compare workspace and reference note bytes.", CWD: clientPath,
			InputScope: "files", InputFiles: []string{"note.txt", clientReference}, Assumptions: "The reference note is stored outside the project.",
		}},
	}
	started := call[implementation.Record](t, ctx, resumed, "impl_begin", begin)
	begin.Checks[0].CWD = project
	begin.Checks[0].InputFiles[1] = referenceNote
	replayed := call[implementation.Record](t, ctx, resumed, "impl_begin", begin)
	if replayed.ID != started.ID || started.Checks[0].CWD != project {
		t.Fatal("equivalent client and host paths must identify the same check and implementation")
	}
	if files := started.Checks[0].InputFiles; len(files) != 2 || files[0] != "note.txt" || files[1] != referenceNote {
		t.Fatalf("unexpected check input paths: %v", files)
	}
	if p.OriginHost != host || p.Versions[0].Author != host || p.Attempts[0].RequestedBy != host || p.EndorsedBy != host || started.OriginHost != host || started.Contract.EndorsedBy != host {
		t.Fatal("wrong plan or implementation author")
	}
	if started.Contract.Plan.InputHash != input || started.UserInstruction != userGrant || started.Used != 0 {
		t.Fatalf("implementation failed to bind the saved plan and grant: %+v", started)
	}
}
