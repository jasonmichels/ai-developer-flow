package main

import (
	"encoding/json"
	"errors"
	"flag"
	"io"
	"os"
	"path/filepath"

	"developeragent/internal/pairedreview"
	"developeragent/internal/runner"
)

func runNeonConfig(args []string, out, diagnostics io.Writer) error {
	const usage = "usage: engineer neon enable|disable|status [--project directory] [--data directory]"
	if len(args) == 0 {
		return errors.New(usage)
	}
	action := args[0]
	if action != "enable" && action != "disable" && action != "status" {
		return errors.New(usage)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	flags := flag.NewFlagSet("neon "+action, flag.ContinueOnError)
	flags.SetOutput(diagnostics)
	project := flags.String("project", ".", "Project directory using native Claude Code and Antigravity permissions")
	data := flags.String("data", filepath.Join(home, ".local", "share", "developeragent", "requirements"), "Private companion data directory")
	if err = flags.Parse(args[1:]); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New(usage)
	}
	path, err := filepath.Abs(*project)
	if err != nil {
		return err
	}
	path, err = filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	enabled, err := pairedreview.Configure(*data, path, action)
	if err != nil {
		return err
	}
	agy, err := runner.NormalNeonPath(path)
	return json.NewEncoder(out).Encode(map[string]any{"project": path, "enabled": enabled, "model": runner.NeonHighModel, "agy_available": err == nil, "agy_path": agy, "model_called": false, "when_enabled": "Claude Code and Antigravity run in this project using their ordinary user profiles, permissions and account settings. Review inputs and files they read may be sent to their providers. Neon is advisory. If agy is missing, it is skipped."})
}
