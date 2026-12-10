package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"developeragent/internal/processcontrol"
)

// Codex uses the model selected by the user's normal Codex configuration.
// Its final response file does not attest to a particular model.
const CodexDefaultModel = "configured default"

var ErrCodexMissing = errors.New("optional Codex CLI is not installed")

func NormalCodexPath(project string) (string, error) { return normalExecutable("codex", "", project) }

func CodexAdvisoryPrompt(prompt, inputHash string) string {
	return fmt.Sprintf("Give Antigravity an independent engineering review. Use the supplied criteria and evidence for your own findings. Claude owns the formal verdict. Return your findings directly without starting another workflow or advancing a formal gate. Include supporting evidence in your Markdown report, or say there are no findings. Return the requested structured output with input_hash %q.\n\n%s", inputHash, prompt)
}

const codexAdvisorySchema = `{"type":"object","properties":{"input_hash":{"type":"string"},"report":{"type":"string"}},"required":["input_hash","report"],"additionalProperties":false}`

// RunCodexAdvisory starts a separate CLI session in the live project using
// ordinary user settings. Neither the formal verdict nor the host conversation
// is available to resume. Only the bound final response is retained.
func (r *Runner) RunCodexAdvisory(ctx context.Context, project, prompt, inputHash, evidenceDir string) (string, string, error) {
	dir, err := validatedDir(project)
	if err != nil {
		return "", "", err
	}
	path, err := normalExecutable("codex", r.config.CodexPath, dir)
	if err != nil {
		return "", "", err
	}
	if inputHash == "" || len(inputHash) > 128 || strings.ContainsAny(inputHash, "\r\n\t ") || strings.TrimSpace(prompt) == "" || len(prompt) > 5<<20 {
		return "", "", errors.New("invalid or oversized Codex review input")
	}
	if evidenceDir != "" {
		if _, err = validatedDir(evidenceDir); err != nil {
			return "", "", fmt.Errorf("invalid Codex review evidence directory: %w", err)
		}
	}
	scratch, err := r.scratch()
	if err != nil {
		return "", "", err
	}
	defer os.RemoveAll(scratch)
	schema, final := filepath.Join(scratch, "schema.json"), filepath.Join(scratch, "final.json")
	if err = os.WriteFile(schema, []byte(codexAdvisorySchema), 0600); err != nil {
		return "", "", err
	}
	limited, stop := context.WithTimeout(ctx, 15*time.Minute)
	defer stop()
	cmd := exec.CommandContext(limited, path, "exec", "--ephemeral", "--skip-git-repo-check", "--output-schema", schema, "--output-last-message", final, "-")
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader(CodexAdvisoryPrompt(prompt, inputHash))
	processcontrol.Configure(cmd)
	cmd.WaitDelay = 2 * time.Second
	err = cmd.Run()
	processcontrol.Cleanup(cmd)
	if limited.Err() != nil {
		return "", "", limited.Err()
	}
	if err != nil {
		return "", "", fmt.Errorf("Codex advisory did not complete: %w", err)
	}
	// JSON string escaping can expand a byte of the report to six bytes.
	data, err := readBounded(final, 6*AdvisoryReportLimit+1024)
	if err != nil {
		return "", "", fmt.Errorf("could not read Codex advisory result: %w", err)
	}
	var result struct {
		Hash   string `json:"input_hash"`
		Report string `json:"report"`
	}
	if err := json.Unmarshal(data, &result); err != nil || result.Hash != inputHash || strings.TrimSpace(result.Report) == "" || len(result.Report) > AdvisoryReportLimit {
		return "", "", errors.New("Codex returned an invalid, oversized, or mismatched advisory result")
	}
	return Redact(result.Report), "", nil
}
