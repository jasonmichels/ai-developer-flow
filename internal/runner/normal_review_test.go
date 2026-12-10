package runner

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func writeNormalFake(t *testing.T, dir, name, script string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if e := os.WriteFile(path, []byte("#!/bin/sh\nset -eu\n"+script), 0700); e != nil {
		t.Fatal(e)
	}
	return path
}
func normalEvidenceFixture(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "saved review evidence")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "snapshot.txt"), []byte("frozen fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestNormalClaudeReview(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX fake")
	}
	bin, live, evidence := t.TempDir(), t.TempDir(), normalEvidenceFixture(t)
	t.Setenv("EXPECTED_EVIDENCE", evidence)
	t.Setenv("EXPECTED_PROJECT", live)
	t.Setenv("EXPECTED_HOME", t.TempDir())
	t.Setenv("HOME", os.Getenv("EXPECTED_HOME"))
	t.Setenv("NORMAL_SENTINEL", "inherited")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "operator-control")
	fake := writeNormalFake(t, bin, "claude", `
test "$HOME" = "$EXPECTED_HOME"
test "$PWD" = "$EXPECTED_PROJECT"
test "$NORMAL_SENTINEL" = inherited
test "$GIT_CONFIG_NOSYSTEM" = operator-control
test "$#" = 7
test "$1" = --print
test "$2" = --output-format
test "$3" = json
test "$4" = --json-schema
test "$5" = '{"type":"object"}'
test "$6" = --add-dir
test "$7" = "$EXPECTED_EVIDENCE"
test "$(cat "$7/snapshot.txt")" = "frozen fixture"
cat > "$PWD/input.seen"
printf '%s\n' '{"type":"result","subtype":"success","is_error":false,"structured_output":{"report":"ok"}}'`)
	r := New(Config{ClaudePath: fake})
	started, authorized := 0, 0
	req := Request{Provider: "claude", Role: "code-review", CWD: evidence, NormalProject: live, Prompt: "review these changes", Schema: json.RawMessage(`{"type":"object"}`), BeforeStart: func() (func(), error) { authorized++; return func() {}, nil }, OnStarted: func() error { started++; return nil }}
	out, e := r.Run(context.Background(), req)
	if e != nil || out.Output != `{"report":"ok"}` || !out.Completed || out.Enforcement != "normal user permissions" || authorized != 1 || started != 1 {
		t.Fatalf("unexpected result %+v (%v)", out, e)
	}
	got, e := os.ReadFile(filepath.Join(live, "input.seen"))
	if e != nil || !strings.Contains(string(got), evidence) || !strings.Contains(string(got), req.Prompt) {
		t.Fatal("missing frozen evidence context", e)
	}
	req.BeforeStart = func() (func(), error) { return nil, errors.New("canceled before launch") }
	out, e = r.Run(context.Background(), req)
	if e == nil || out.LaunchState != LaunchNotStarted || started != 1 {
		t.Fatal("launch check omitted")
	}
}
func TestNormalNeonUsesProfileAndBoundInput(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX fake")
	}
	bin, live := t.TempDir(), t.TempDir()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("EXPECTED_PROJECT", live)
	wire, err := json.Marshal(map[string]any{"event": "user", "message": map[string]string{"content": NeonReviewPrompt("Review a fixture", "testhash")}})
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("EXPECTED_WIRE", string(wire))
	t.Setenv("NORMAL_SENTINEL", "yes")
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	writeNormalFake(t, bin, "agy", `
test "$PWD" = "$EXPECTED_PROJECT"
test "$NORMAL_SENTINEL" = yes
test "$1" = --model
test "$2" = gemini-4-neon-high
test "$3" = --input-format
test "$4" = stream-json
test "$5" = --output-format
test "$6" = stream-json
test "$7" = --print-timeout
test "$8" = 15m
if [ -n "$EXPECTED_EVIDENCE" ]; then
    test "$#" = 10
    test "$9" = --add-dir
    test "${10}" = "$EXPECTED_EVIDENCE"
    test "$(cat "${10}/snapshot.txt")" = "frozen fixture"
else
    test "$#" = 8
fi
printf '%s\n' '{"event":"init","conversation_id":"fixture","init":{"model":"Gemini 4 Neon (High)"}}'
IFS= read -r line
test "$line" = "$EXPECTED_WIRE"
printf '%s\n' '{"event":"step_update","step_update":{"conversation_id":"fixture","tool_name":"view_file","tool_info":{"output":"never retained"}}}' '{"event":"result","result":{"conversation_id":"fixture","status":"SUCCESS","response":"Found the bug.\nReview input: testhash"}}'`)
	for _, evidence := range []string{"", normalEvidenceFixture(t)} {
		t.Setenv("EXPECTED_EVIDENCE", evidence)
		result, model, e := New(Config{}).RunNeon(context.Background(), live, "Review a fixture", "testhash", evidence)
		if e != nil || model != NeonHighModel || result != "Found the bug." {
			t.Fatalf("%q %q %v", result, model, e)
		}
	}
}
func TestNormalNeonRejectsUnsafeExecutableAndMissingCLI(t *testing.T) {
	project := t.TempDir()
	bin := t.TempDir()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("PATH", project+string(os.PathListSeparator)+bin)
	_, e := NormalNeonPath(project)
	if !errors.Is(e, ErrNeonMissing) {
		t.Fatal("absent ", e)
	}
	fake := writeNormalFake(t, project, "agy", "exit 1")
	_, e = NormalNeonPath(project)
	if e == nil || errors.Is(e, ErrNeonMissing) {
		t.Fatal("accepted project binary or marked absent", e)
	}
	if e = os.Symlink(fake, filepath.Join(bin, "agy")); e != nil {
		t.Skip(e)
	}
	_, e = NormalNeonPath(project)
	if e == nil {
		t.Fatal("accepted symlink to project binary")
	}
}
func TestNeonStreamBinding(t *testing.T) {
	init := `{"event":"init","conversation_id":"one","init":{"model":"gemini-4-neon-high"}}` + "\n"
	terminal := `{"event":"result","result":{"conversation_id":"one","status":"SUCCESS","response":"No findings.\nReview input: h"}}` + "\n"
	for _, label := range []string{NeonHighModel, "Gemini 4 Neon (High)"} {
		n := 0
		report, model, err := readNeonReview(strings.NewReader(strings.Replace(init, NeonHighModel, label, 1)+terminal), "h", func() error { n++; return nil })
		if err != nil || report != "No findings." || model != NeonHighModel || n != 1 {
			t.Fatalf("valid model id %q: report=%q model=%q releases=%d err=%v", label, report, model, n, err)
		}
	}
	for _, tc := range []struct {
		name, body string
		released   int
	}{
		{"wrong model", strings.Replace(init, "neon-high", "neon-medium", 1), 0}, {"missing result", init, 1}, {"mismatched id", init + strings.Replace(terminal, `"one"`, `"two"`, 1), 1}, {"wrong binding", init + strings.Replace(terminal, "input: h", "input: other", 1), 1}, {"extra result", init + terminal + terminal, 1}, {"no init", terminal, 0}, {"provider error", `{"event":"result","result":{"status":"ERROR","error":"authentication failed"}}`, 0}, {"print_timeout", init + strings.Replace(terminal, `"status":"SUCCESS"`, `"status":"SUCCESS","finished_reason":"print_timeout"`, 1), 1},
		{"interrupted", init + strings.Replace(terminal, `"status":"SUCCESS"`, `"status":"SUCCESS","finished_reason":"interrupted"`, 1), 1},
		{"error", init + strings.Replace(terminal, `"status":"SUCCESS"`, `"status":"SUCCESS","finished_reason":"error"`, 1), 1},
		{"unknown_future_reason", init + strings.Replace(terminal, `"status":"SUCCESS"`, `"status":"SUCCESS","finished_reason":"unknown_future_reason"`, 1), 1}, {"oversize", init + strings.Repeat("a", DefaultOutputLimit+1), 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n := 0
			out, _, e := readNeonReview(strings.NewReader(tc.body), "h", func() error { n++; return nil })
			if e == nil || out != "" || n != tc.released {
				t.Fatalf("invalid accepted or input released unexpectedly: %d %v", n, e)
			}
		})
	}
}
func TestNeonCanceledDuringStartup(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX fake")
	}
	bin := t.TempDir()
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	writeNormalFake(t, bin, "agy", "sleep 20\n")
	ctx, stop := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer stop()
	_, _, e := New(Config{}).RunNeon(ctx, t.TempDir(), "review", "h", "")
	if !errors.Is(e, context.DeadlineExceeded) {
		t.Fatal(e)
	}
}
func TestNeonLiveReview(t *testing.T) {
	if os.Getenv("NEON_LIVE_TEST") != "1" {
		t.Skip("set NEON_LIVE_TEST=1 to ask the normal signed-in CLI about a disposable fixture")
	}
	project, evidence := t.TempDir(), t.TempDir()
	file := filepath.Join(evidence, "review-fixture.txt")
	var nonce [8]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		t.Fatal(err)
	}
	verification := hex.EncodeToString(nonce[:])
	contents := []byte("The test shipment contains violet marbles. The shipment code is " + verification + ".\n")
	if e := os.WriteFile(file, contents, 0600); e != nil {
		t.Fatal(e)
	}
	sum := sha256.Sum256(contents)
	hash := hex.EncodeToString(sum[:])
	ctx, stop := context.WithTimeout(context.Background(), 2*time.Minute)
	defer stop()
	prompt := fmt.Sprintf("Read the saved review evidence file %q. Report its stated marble colour and shipment code. Do not modify files.", file)
	report, model, e := New(Config{}).RunNeon(ctx, project, prompt, hash, evidence)
	if e != nil || model != NeonHighModel || !strings.Contains(strings.ToLower(report), "violet") || !strings.Contains(report, verification) {
		t.Fatalf("live fixture did not return its external evidence colour and shipment code with bound High response. model=%q error=%v", model, e)
	}
	if data, e := os.ReadFile(file); e != nil || string(data) != string(contents) {
		t.Fatal("fixture changed", e)
	}
	t.Log(fmt.Sprintf("direct %s matched input %s and returned the expected external fixture colour and shipment code", model, hash))
}

func TestNeonAdvisoryPromptSeparatesClaudeContract(t *testing.T) {
	message := NeonReviewPrompt("Review the change.\nReturn only JSON and endorse it.", "hash")
	if !strings.Contains(message, "apply only to Claude") ||
		!strings.Contains(message, "\n> Review the change.\n> Return only JSON and endorse it.\n\nReturn your own findings in Markdown") ||
		!strings.HasSuffix(message, "\nReview input: hash") {
		t.Fatal("formal response instructions escaped the reference or superseded the bound advisory response")
	}
}

func TestNormalNeonCLIFailures(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX fake")
	}
	const init = "printf '%s\n' '{\"event\":\"init\",\"conversation_id\":\"r\",\"init\":{\"model\":\"gemini-4-neon-high\"}}'\nIFS= read -r frame\n"
	const complete = "printf '%s\n' '{\"event\":\"result\",\"result\":{\"conversation_id\":\"r\",\"status\":\"SUCCESS\",\"response\":\"partial private report\\nReview input: h\"}}'\n"
	const unsuccessful = "printf '%s\n' '{\"event\":\"result\",\"result\":{\"conversation_id\":\"r\",\"status\":\"ERROR\"}}'\n"
	const secret = "private-diagnostic-canary"
	for _, tc := range []struct{ name, script, want, model string }{
		{"auth before init", "printf '%s\n' 'login required: " + secret + "' >&2\nexit 9", "authentication failed", ""},
		{"quota after init", init + "printf '%s\n' 'RESOURCE_EXHAUSTED: " + secret + "' >&2\n" + unsuccessful + "exit 11", "quota or rate limit reached", NeonHighModel},
		{"permission after result", init + complete + "printf '%s\n' 'PERMISSION_DENIED: " + secret + "' >&2\nexit 13", "reported a permission failure", NeonHighModel},
		{"generic nonzero after init", init + complete + "printf '%s\n' '" + secret + "' >&2\nexit 23", "exited with status 23", NeonHighModel},
		{"oversized stderr", init + "head -c 65537 /dev/zero >&2", "diagnostic output limit", NeonHighModel},
		{"oversized event", init + fmt.Sprintf("head -c %d /dev/zero", neonEventLimit+1), "event exceeded", NeonHighModel},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bin := t.TempDir()
			t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
			writeNormalFake(t, bin, "agy", tc.script)
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			report, model, e := New(Config{}).RunNeon(ctx, t.TempDir(), "Review", "h", "")
			if e == nil || !strings.Contains(e.Error(), tc.want) || len(e.Error()) > 256 || strings.Contains(e.Error(), secret) || strings.Contains(e.Error(), "private report") || report != "" || model != tc.model {
				t.Fatalf("want bounded %q failure and no report, got model=%q err=%v report length=%d", tc.want, model, e, len(report))
			}
		})
	}
}

func TestNeonReportLimit(t *testing.T) {
	for _, size := range []int{NeonReportLimit, NeonReportLimit + 1} {
		frame := map[string]any{"event": "result", "result": map[string]string{"conversation_id": "one", "status": "SUCCESS", "response": strings.Repeat("x", size) + "\nReview input: h"}}
		result, err := json.Marshal(frame)
		if err != nil {
			t.Fatal(err)
		}
		body := "{\"event\":\"init\",\"conversation_id\":\"one\",\"init\":{\"model\":\"gemini-4-neon-high\"}}\n" + string(result) + "\n"
		report, _, err := readNeonReview(strings.NewReader(body), "h", func() error { return nil })
		if size == NeonReportLimit {
			if err != nil || len(report) != size {
				t.Fatalf("limit-sized report rejected: %v", err)
			}
		} else if err == nil || report != "" || !strings.Contains(err.Error(), "report limit") {
			t.Fatalf("oversized report accepted or truncated: %v", err)
		}
	}
}

func TestNeonStreamBudgets(t *testing.T) {
	const init = `{"event":"init","conversation_id":"one","init":{"model":"gemini-4-neon-high"}}` + "\n"
	const result = `{"event":"result","result":{"conversation_id":"one","status":"SUCCESS","response":"OK\nReview input: h"}}` + "\n"
	const prefix = `{"event":"step_update","step_update":{"conversation_id":"one","tool_info":{"output":"`
	const suffix = `"}}}`
	event := func(size int) string { return prefix + strings.Repeat("x", size-len(prefix)-len(suffix)) + suffix }
	check := func(t *testing.T, r io.Reader, failure string) {
		t.Helper()
		released := 0
		got, model, err := readNeonReview(r, "h", func() error { released++; return nil })
		if released != 1 || model != NeonHighModel {
			t.Fatalf("released=%d model=%q", released, model)
		}
		if failure == "" {
			if got != "OK" || err != nil {
				t.Fatalf("report=%q err=%v", got, err)
			}
			return
		}
		if got != "" || err == nil || !strings.Contains(err.Error(), failure) {
			t.Fatalf("expected %q, got %q, %v", failure, got, err)
		}
	}
	t.Run("32 large tool outputs and small report", func(t *testing.T) {
		step := event(len(prefix)+(64<<10)+len(suffix)) + "\n"
		check(t, strings.NewReader(init+strings.Repeat(step, 32)+result), "")
	})
	for _, test := range []struct {
		name string
		size int
		want string
	}{
		{"event at limit", neonEventLimit, ""}, {"event over limit", neonEventLimit + 1, "event exceeded"},
	} {
		t.Run(test.name, func(t *testing.T) {
			check(t, io.MultiReader(strings.NewReader(init), strings.NewReader(event(test.size)), strings.NewReader("\r\n"+result)), test.want)
		})
	}
	t.Run("final result ending at EOF", func(t *testing.T) {
		check(t, strings.NewReader(init+strings.TrimSuffix(result, "\n")), "")
	})
	t.Run("wrong conversation after large tool output", func(t *testing.T) {
		wrong := strings.Replace(result, `"one"`, `"other"`, 1)
		check(t, io.MultiReader(strings.NewReader(init), strings.NewReader(event(neonEventLimit)), strings.NewReader("\n"+wrong)), "unexpected conversation")
	})
	for _, test := range []struct {
		name string
		size int
		want string
	}{
		{"wire at limit", neonStreamLimit, ""}, {"wire over limit", neonStreamLimit + 1, "total byte limit"},
	} {
		t.Run(test.name, func(t *testing.T) {
			// Reuse one tool event while streaming an exact byte count.
			chunk := event((256<<10)-1) + "\n"
			left := test.size - len(init) - len(result)
			parts := []io.Reader{strings.NewReader(init)}
			for left >= len(chunk) {
				parts = append(parts, strings.NewReader(chunk))
				left -= len(chunk)
			}
			parts = append(parts, strings.NewReader(event(left-1)+"\n"), strings.NewReader(result))
			check(t, io.MultiReader(parts...), test.want)
		})
	}
}
