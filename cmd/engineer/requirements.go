package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"os"
	"path/filepath"

	"developeragent/internal/consultation"
	"developeragent/internal/implementation"
	"developeragent/internal/planning"
	"developeragent/internal/requirements"
	"developeragent/internal/runner"
	"developeragent/internal/setup"
	"developeragent/internal/workflowcatalog"
	"developeragent/internal/workflowmcp"
	"developeragent/skills"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func runSetup(args []string, stdout, stderr io.Writer) error {
	f := flag.NewFlagSet("setup", flag.ContinueOnError)
	f.SetOutput(stderr)
	user := f.Bool("user", false, "Install the native engineering workflow skills and local MCP integration for this user")
	claude := f.String("claude", "", "Claude Code executable; auto-detected by default")
	if err := f.Parse(args); err != nil {
		return err
	}
	if !*user || f.NArg() != 0 {
		return errors.New("usage: engineer setup --user [--claude /absolute/path/to/claude]")
	}
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	claudePath, err := runner.ResolvePath("claude", *claude)
	if err != nil {
		return err
	}
	result, err := setup.Install(setup.Options{Executable: executable, ClaudePath: claudePath})
	if err != nil {
		return err
	}
	enc := json.NewEncoder(stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(result)
}

func runMCP(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	f := flag.NewFlagSet("mcp", flag.ContinueOnError)
	f.SetOutput(stderr)
	data := f.String("data", filepath.Join(home, ".local", "share", "developeragent", "requirements"), "Private engineering workflow databases and evidence directory")
	claude := f.String("claude", "", "Claude Code executable; auto-detected by default")
	check := f.Bool("check", false, "Check local Claude compatibility and authentication without calling a model")
	if err = f.Parse(args); err != nil {
		return err
	}
	if f.NArg() != 0 {
		return errors.New("usage: engineer mcp [--data directory] [--claude executable] [--check]")
	}
	if *check {
		capability, probeErr := runner.Probe(ctx, "claude", *claude)
		canonical, skillErr := skills.Read("requirements-review")
		if skillErr != nil {
			return skillErr
		}
		hash := sha256.Sum256([]byte(canonical))
		planSkill, skillErr := skills.Read("plan-review")
		if skillErr != nil {
			return skillErr
		}
		planHash := sha256.Sum256([]byte(planSkill))
		codeSkill, skillErr := skills.Read("code-review")
		if skillErr != nil {
			return skillErr
		}
		codeHash := sha256.Sum256([]byte(codeSkill))
		askSkill, skillErr := skills.Read("ask-claude")
		if skillErr != nil {
			return skillErr
		}
		askHash := sha256.Sum256([]byte(askSkill))
		workflowSkill, skillErr := skills.Read("engineering-workflow")
		if skillErr != nil {
			return skillErr
		}
		workflowHash := sha256.Sum256([]byte(workflowSkill))
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(map[string]any{
			"claude": capability, "skill_hash": hex.EncodeToString(hash[:]), "plan_skill_hash": hex.EncodeToString(planHash[:]), "code_skill_hash": hex.EncodeToString(codeHash[:]),
			"ask_claude_skill_hash": hex.EncodeToString(askHash[:]), "workflow_skill_hash": hex.EncodeToString(workflowHash[:]),
			"planning": true, "implementation": true, "consultation": true, "workflow_discovery": true, "model_called": false,
		}); err != nil {
			return err
		}
		if probeErr != nil {
			return probeErr
		}
		if !capability.Authenticated {
			return errors.New("Claude Code is not authenticated in this environment; sign in through its normal local login flow")
		}
		return nil
	}
	absolute, err := filepath.Abs(*data)
	if err != nil {
		return err
	}
	reviewer := runner.New(runner.Config{ClaudePath: *claude, DataDir: absolute})
	service, err := requirements.Open(absolute, reviewer)
	if err != nil {
		return err
	}
	defer service.Close()
	plans, err := planning.Open(filepath.Join(absolute, "planning"), reviewer, service)
	if err != nil {
		return err
	}
	defer plans.Close()
	implementations, err := implementation.Open(filepath.Join(absolute, "implementation"), reviewer, plans)
	if err != nil {
		return err
	}
	defer implementations.Close()
	catalog, err := workflowcatalog.Open(absolute)
	if err != nil {
		return err
	}
	defer catalog.Close()
	consultations, err := consultation.Open(filepath.Join(absolute, "consultation"), reviewer, workflowmcp.TaskEvidence{
		Requirements: service, Planning: plans, Implementation: implementations,
	})
	if err != nil {
		return err
	}
	defer consultations.Close()
	// Stdout belongs exclusively to MCP. Diagnostics go to stderr in main.
	return workflowmcp.New(service, plans, implementations, consultations, catalog).Run(ctx, &mcp.StdioTransport{})
}
