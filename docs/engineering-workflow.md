# Engineering workflow in Codex

Start a ticket, pause at the agreed plan, or resume saved work in a fresh Codex conversation with `$engineering-workflow`. Use `$ask-claude` for an independent second opinion at any stage, including after manual takeover.

## Install on a new Mac

1. Install Git, Go 1.26 or newer, the Codex desktop app, and the Claude Code CLI. Sign in to Codex. The live reviewer uses the macOS Seatbelt sandbox. [Go downloads](https://go.dev/dl/) · [Claude Code setup](https://code.claude.com/docs/en/setup)
2. Authorize Git for your GitHub account with access to `jasonmichels/ai-developer-flow`. For example, with GitHub CLI installed, run `gh auth login --hostname github.com --git-protocol https` and then `gh auth setup-git --hostname github.com`. If you use SSH, clone with `git clone git@github.com:jasonmichels/ai-developer-flow.git` in step 4.
3. For subscription usage, sign in to the official Claude Code CLI with your Claude account. Run these checks from your normal macOS terminal.

   ```sh
   git --version
   go version
   claude --version
   claude auth login --claudeai
   claude auth status
   ```

4. Clone, build, and install the companion.

   ```sh
   git clone https://github.com/jasonmichels/ai-developer-flow.git
   cd ai-developer-flow
   go build -o bin/engineer ./cmd/engineer
   ./bin/engineer setup --user
   ~/.local/share/developeragent/bin/engineer mcp --check
   ```

The installer copies the binary and skills and registers `developeragent_requirements` in your Codex configuration. `mcp --check` should report Claude as supported and authenticated, with `model_called: false`. This verifies local availability and sign-in. A live review also depends on provider availability and account usage limits. Quit and reopen Codex after setup, then open the project that will use the workflow. The project can be a different checkout from the one you built the companion in.

## Install on Windows with Ubuntu WSL2

Sign in to Codex desktop on Windows. In your Ubuntu WSL2 terminal, install Git, Go 1.26 or newer for Linux, and the native Linux Claude Code executable. Use the same WSL user and distribution for setup and Claude sign-in. The read-only reviewer requires Bubblewrap with user namespaces enabled. [Go downloads](https://go.dev/dl/) · [Claude Code setup](https://code.claude.com/docs/en/setup)

```sh
sudo apt update
sudo apt install bubblewrap ripgrep
go version
claude --version
claude auth status
```

If Claude needs a subscription login, run `claude auth login --claudeai` in that terminal. From this repository's checkout in WSL, build the server and install it. Replace `/mnt/c/Users/NAME` with the mounted path to the Windows profile that runs Codex.

```sh
go build -o bin/engineer ./cmd/engineer
./bin/engineer setup --user --windows-home "/mnt/c/Users/NAME"
~/.local/share/developeragent/bin/engineer mcp --check
```

Setup puts the Codex skills in `%USERPROFILE%\.agents\skills` and registers the server in `%USERPROFILE%\.codex\config.toml` on Windows. Codex launches the server through `wsl.exe` as the WSL user who ran setup. The Claude skills, server executable, and private review history stay in that Linux account. In the capability check, look for `supported: true`, `authenticated: true`, and `model_called: false`. Reopen Windows Codex and start a chat in the project you want to work on. To verify a live handoff, use `$ask-claude` with a short question.

Requirements, planning, implementation, code review, and consultation all run from the Codex chat. Windows Codex performs the edits and checks with its normal permissions. Each independent Claude call reads a captured evidence bundle in WSL. To run a ticket through the dashboard instead, start `./bin/engineer serve -data .local` in WSL and open `http://127.0.0.1:8747` in Windows. The dashboard uses the WSL installation of both provider CLIs. It can discover the Linux Codex CLI bundled with Windows Codex. Check **Settings → Agent execution** or run `./bin/engineer doctor -data .local` before starting a mission.

### Claude sign-in and billing

With your Claude subscription login, local `claude -p` reviews use your plan's included usage. Paid usage credits can incur charges beyond that included usage when enabled on your account. Keep `ANTHROPIC_API_KEY` unset in the environment of the Codex MCP server to use your subscription login. For intentional API billing, supply `ANTHROPIC_API_KEY` to the MCP server's environment through your secret manager. Claude Code gives the key priority and charges the linked Console account. [Subscription usage for `claude -p`](https://support.claude.com/en/articles/15036540-use-the-claude-agent-sdk-with-your-claude-plan) · [API key precedence](https://support.claude.com/en/articles/12304248-manage-api-key-environment-variables-in-claude-code) · [Paid usage credits](https://support.claude.com/en/articles/12429409-manage-usage-credits-for-paid-claude-plans)

The workflow leaves model selection to Claude Code. The default can vary with your account and installed Claude Code version. [Claude Code model defaults](https://code.claude.com/docs/en/model-config#default-model-setting)

### Upgrade and troubleshoot

For an existing installation, update your companion checkout and repeat your platform's build, setup, and capability check above. On WSL, run setup from the same Linux account and pass the same `--windows-home` path on every update. The managed upgrade keeps saved task records and unrelated configuration. Restart Codex to load the upgraded MCP process.

| Symptom | What to check |
| --- | --- |
| GitHub says the repository was not found | Verify that Git is authenticated as an account with access to the private repository. |
| Setup cannot find Claude Code | Put `claude` on your terminal's `PATH` or use `./bin/engineer setup --user --claude /absolute/path/to/claude`. Pass the same `--claude` path to `mcp --check`. |
| Capability check says Claude is unsupported | Check the reported CLI capabilities. On WSL2, use the native Linux Claude executable and check that `/usr/bin/bwrap` is installed and the kernel permits unprivileged user namespaces. |
| Claude authentication failed or expired | Open Claude Code to refresh the session or sign in again. Run `mcp --check` from your normal terminal, then ask Codex to retry the saved review. |
| Skills or MCP tools are missing in Codex | Restart Codex and open a new chat in the target project. On Windows, verify that `--windows-home` selected the active Windows profile and check its `.codex/config.toml`. On macOS, check the active `CODEX_HOME`. |
| Setup reports a configuration or skill conflict | Inspect the named file and back up your customizations before reconciling the conflict. Setup stops before overwriting conflicting files. |

## Start and steer a ticket

```text
$engineering-workflow
Review this ticket with Claude and bring me unresolved decisions with a
recommendation for each. Once the requirements are ready, draft and review
the implementation plan. Stop at the agreed plan before editing.

<ticket and context>
```

The active conversation applies the [requirements](requirements-workflow.md), [planning](plan-workflow.md), and [implementation](implementation-workflow.md) stages. Ask to stop at requirements, stop at the plan, or continue through implementation and handoff. An explicit implementation instruction can be given up front or after the plan. Codex still needs current `READY TO PLAN` requirements, an exact current plan agreed with Claude, and the linked workspace before it edits. A requested pause retains any applicable authorization until you resume. You can withdraw authorization or change the stopping point.

When you're ready to proceed from the agreed plan, say “Implement the agreed plan” in the same Codex chat.

Codex surfaces consequential unresolved decisions as it goes. Changed behavior or scope returns to requirements, and a material design change returns to planning. In-scope fixes continue within the saved review and repair limits. At handoff, inspect the changes, executed checks, review findings and remaining limitations. Commit and publication decisions stay with you.

## Find and resume work in another chat

On the same installation, open the same project in Codex and ask to find and resume the task.

```text
$engineering-workflow
Find my paused work for this project and resume the matching ticket.
```

Discovery groups requirements, plan, and implementation records for each task. It shows titles where available, stage states, dates, and record IDs. It searches the current project by default. Ask explicitly for context-only work or all local projects to broaden the search. If several tasks fit, pick the one you want.

After selection, Codex inspects the current record and checks source freshness, plan agreement, and ownership before advancing. It can recover your actual saved implementation instruction for the same requirements input and target. A resume clears a pause and uses the existing stage and its remaining allowance. For uncertain native work, inspect the actual workspace and record the outcome before another operation. A revised requirements input or changed target requires applicable authorization and renewed agreement under the stage rules.

The default task store is `~/.local/share/developeragent/requirements` in the macOS or WSL account running the server. It holds private records and evidence tied to the original workspace. Resume a task on the installation that recorded it. A fresh installation starts with an empty history.

## Ask Claude a question

```text
$ask-claude
Given this example, what failure case should I consider?
<question context>
```

Or ask Claude about a saved task. For example, “Look at my current edits since the handoff and ask Claude if I missed an edge case.” Codex selects the task and captures current source for that request. For a question about a saved result, it uses that result's captured evidence. The answer identifies the question, the evidence used, and whether it still applies to the current source.

The default consultation allowance is one started Claude call. An explicit new follow-up question adds one start when the allowance is exhausted. A retry needs your direction and an explicit finite grant if the prior attempt used the last call. Ask to stop a running consultation to cancel its managed reviewer. Completed answers, stopped attempts and failures remain available by ID. The consultation uses the existing read-only sandbox and keeps its own allowance. Codex returns Claude's answer separately from its assessment and records consequential disagreement in the conversation.

## Added tools

| Tool | Purpose |
|---|---|
| `consult_start` | Start one bounded consultation with a question and selected evidence. |
| `consult_status` | Read the durable answer, evidence identity, status and allowance, with an optional bounded wait. |
| `consult_cancel` | Stop a running consultation. |
| `consult_continue` | Submit an explicit follow-up, retry or finite allowance grant. |
| `workflow_find` | Search and page through local task summaries. |
| `workflow_status` | Inspect the coordination state and applicable user instruction for a selected task. |
| `workflow_record_intent` | Save a stopping point or an actual authorize, pause, resume or revoke instruction. |

The stage status tools still supply detailed evidence. Discovery stays local. Only selected consultation evidence is sent to Claude under the existing [security model](security.md). See [test results](test-results.md) for executed verification and its limits.
