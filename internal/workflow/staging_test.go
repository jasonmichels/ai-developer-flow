package workflow_test

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"developeragent/internal/model"
	"developeragent/internal/runner"
)

func TestProductionCheckStagingProtectsCanonicalFromDetachedWriter(t *testing.T) {
	if runtime.GOOS != "darwin" || !runner.SandboxAvailable() {
		t.Skip("macOS production sandbox required")
	}
	e, fixture, root := newEngine(t)
	task := seed(t, e, fixture, root)
	repo := detail(t, e, task.ID).Repository
	e.UseLiveAdapters()
	settings, _ := e.Settings()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	// The detached process tries both a late relative write in its disposable
	// stage and an absolute write to the canonical repository (must be denied).
	canonical := filepath.Join(repo.Path, "late-canonical.txt")
	script := `import subprocess,sys; subprocess.Popen(['/bin/sh','-c','sleep 0.7; printf late > late-stage.txt; printf bad > "$1"','sh',sys.argv[1]],start_new_session=True,stdin=subprocess.DEVNULL,stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL); print('spawned')`
	c := model.Command{Name: "detached-regression", Argv: []string{"python3", "-c", script, canonical}}
	result, err := e.CheckRunner(ctx, repo.Path, c, settings)
	if err != nil {
		t.Fatalf("sandbox check start: %v %s", err, result.Stderr)
	}
	if !strings.Contains(result.Stdout, "spawned") {
		t.Fatal("detached regression did not run")
	}
	time.Sleep(1200 * time.Millisecond)
	if _, err = os.Stat(canonical); !os.IsNotExist(err) {
		t.Fatal("detached child modified canonical source")
	}
	if _, err = os.Stat(filepath.Join(repo.Path, "late-stage.txt")); !os.IsNotExist(err) {
		t.Fatal("late stage output reached canonical source")
	}
	if status := fixtureGit(t, repo.Path, "status", "--porcelain"); status != "" {
		t.Fatal("production check dirtied canonical checkout", status)
	}
}

func TestProductionCheckUsesRealSourceAndRejectsMutation(t *testing.T) {
	if runtime.GOOS != "darwin" || !runner.SandboxAvailable() {
		t.Skip("macOS production sandbox required")
	}
	e, fixture, root := newEngine(t)
	task := seed(t, e, fixture, root)
	repo := detail(t, e, task.ID).Repository
	e.UseLiveAdapters()
	settings, _ := e.Settings()
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	result, err := e.CheckRunner(ctx, repo.Path, model.Command{Name: "fixture", Argv: []string{"go", "test", "./..."}}, settings)
	if err == nil || result.ExitCode == 0 {
		t.Fatal("seeded boundary defect was not detected")
	}
	result, err = e.CheckRunner(ctx, repo.Path, model.Command{Name: "mutation", Argv: []string{"python3", "-c", `open('shipping.go','w').write('corrupted')`}}, settings)
	if err == nil || result.ExitCode == 0 {
		t.Fatal("check source mutation was accepted")
	}
	if status := fixtureGit(t, repo.Path, "status", "--porcelain"); status != "" {
		t.Fatal("production checks changed canonical source", status)
	}
}
