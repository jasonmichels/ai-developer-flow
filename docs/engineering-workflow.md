# Engineering workflow in Codex and Antigravity

Start a ticket, pause at the agreed plan, or resume saved work in a fresh Codex conversation with `$engineering-workflow`. Use `$ask-claude` for an independent second opinion at any stage, including after manual takeover.

## Use the skills in Antigravity

Build the companion in the environment that already has Claude Code and your workflow history. Choose the setup command for your client.

```sh
go build -o bin/engineer ./cmd/engineer
# Local Linux or macOS client
bin/engineer setup --user --antigravity
# Windows app plus the WSL CLI. Run this inside the target WSL distribution.
bin/engineer setup --user --antigravity --windows-home /mnt/c/Users/YOUR_WINDOWS_USER
```

Setup puts all 12 skills and their references in Antigravity’s personal skills directory and adds the local companion to its MCP configuration. The Windows registration launches the existing WSL binary and uses the same task database as the WSL CLI. Setup can be rerun after a build. Open a fresh session in each client after upgrading so both use the new companion. It preserves other MCP entries and reports conflicts with customized managed files.

In a new local Antigravity chat, type `/engineering-workflow` followed by your ticket or a request to resume a saved task. Use `/ask-claude` for a standalone Claude opinion. To start the CLI directly on Neon High, run `agy --model gemini-4-neon-high`. Existing app chats retain their own model selection. In the CLI, `/skills` lists the installed skills and `agy mcp list` shows the companion as `developeragent_requirements`. Google's [skills guide](https://antigravity.google/docs/skills/) also covers refreshing existing chats.

| Starting chat | Formal review | Optional opinion in paired projects |
| --- | --- | --- |
| Codex | Claude Code | Gemini Neon High through `agy` |
| Antigravity | Claude Code | Codex CLI using its configured model |

Use the same per-project `engineer neon enable` setting described below for either client. A missing advisory CLI is skipped. Read `advisory_status` for the provider and report recorded on the particular attempt. Stored `codex_*` field names are retained for compatibility. New records include the coordinating host or author. Older records without author metadata came from Codex.

The engineering-workflow, engineering-requirements, engineering-plan and engineering-implementation skills coordinate the native stages. Ask-claude requests a separate opinion. Requirements-review, plan-review and code-review provide the review criteria. Engineering-lead, implementation-plan, dual-agent-review and engineering-verification apply when the separate dashboard assigns those roles. Installing the skills does not grant dashboard approvals.

## Ask Claude Code and Gemini Neon High together

From a project you trust, run the following commands once after installing the companion. Sign in to the ordinary Claude Code and Antigravity CLI sessions you intend to use. No separate account profile is required.

```sh
~/.local/share/developeragent/bin/engineer neon enable --project "$PWD"
~/.local/share/developeragent/bin/engineer neon status --project "$PWD"
```

The setting is private to the local companion and applies to that exact project directory. A repository cannot enable itself. On each new requirements, plan, and implementation review, Claude Code and `agy` run from the live project with the user's normal profiles, environment, tools and vendor permissions. They can read other accessible files, change files, run configured hooks, and use configured network services. The workflow asks for a review and does not automatically approve a vendor prompt. Noninteractive clients can decline actions that ordinarily require a person. Provider account settings determine usage and billing.

Neon uses the direct `gemini-4-neon-high` model. Codex reports its advisory findings separately. Missing `agy` is a skip. Sign-in, quota, timeouts and model-selection errors never replace a Claude result or change approval rules. A pending result remains available through `neon_status` with the stage record ID and attempt number. Reading status does not start another review. Existing records have no retrospective advisory.

Claude can finish while Neon is still reviewing. Neon can continue until the workflow accepts a replacement for its input, starts a newer attempt for that record, or cancels the review. Completed findings stay available under their original attempt. If the database cannot save a cancellation, the companion records which attempts to stop in a separate private file. Stopping a review cannot recall input the provider already received.

A Neon review can stream up to 32 MiB, with up to 4 MiB per event. The saved report is limited to 64 KiB. If the companion cannot confirm a worker’s final database write, a status lookup can recover its recorded outcome or report that the result is unavailable. It never relaunches Neon to recover a result.

The workflow attaches the saved evidence directory to each CLI with its session-only `--add-dir` option. Both CLIs still start in the live checkout, with their existing settings. This attachment lets a noninteractive reviewer read the material that Codex asked it to review. A detected change to captured source during either review invalidates that review's source evidence. The checks cannot detect an edit that is reverted between samples. They also exclude ignored and external files, external services, agent settings and workflow databases. A process running as your user may alter the companion’s metadata. These checks cannot establish who made a change. The separate ask-Claude consultation and dashboard retain their existing behavior.

To turn off paired reviews for future attempts, run `~/.local/share/developeragent/bin/engineer neon disable --project "$PWD"`. Disabling requests cancellation of active advisories. Work previously sent to a provider cannot be recalled. Reconnect the Codex MCP server or open a new chat after upgrading its executable if the current chat still has the older tool list.

## Install on a new Mac

1. Install Git, Go 1.26 or newer, the Codex desktop app, and the Claude Code CLI. Sign in to Codex. The default Claude reviewer uses the macOS Seatbelt sandbox. [Go downloads](https://go.dev/dl/) · [Claude Code setup](https://code.claude.com/docs/en/setup)
2. For subscription usage, sign in to the official Claude Code CLI with your Claude account. Run these checks from your normal macOS terminal.

   ```sh
   git --version
   go version
   claude --version
   claude auth login --claudeai
   claude auth status
   ```

3. Clone, build, and install the companion.

   ```sh
   git clone https://github.com/jasonmichels/ai-developer-flow.git
   cd ai-developer-flow
   go build -o bin/engineer ./cmd/engineer
   ./bin/engineer setup --user
   ~/.local/share/developeragent/bin/engineer mcp --check
   ```

The installer copies the binary and skills and registers `developeragent_requirements` in your Codex configuration. Before enabling paired reviews, `mcp --check` checks the existing isolated Claude runner and sign-in. In an enabled project it reports which ordinary CLIs it found and the requested Neon model. It makes no model call and does not verify either sign-in. A live review also depends on provider availability and account usage limits. Quit and reopen Codex after setup, then open the project that will use the workflow. The project can be a different checkout from the one you built the companion in.

## Install on Windows with Ubuntu WSL2

Sign in to Codex desktop on Windows. In your Ubuntu WSL2 terminal, install Git, Go 1.26 or newer for Linux, and the native Linux Claude Code executable. Use the same WSL user and distribution for setup and Claude sign-in. The default isolated reviewer requires Bubblewrap with user namespaces enabled. [Go downloads](https://go.dev/dl/) · [Claude Code setup](https://code.claude.com/docs/en/setup)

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

Setup puts the Codex skills in `%USERPROFILE%\.agents\skills` and registers the server in `%USERPROFILE%\.codex\config.toml` on Windows. Codex launches the server through `wsl.exe` as the WSL user who ran setup. The Claude skills, server executable, and private review history stay in that Linux account. Before enabling paired reviews, the capability check verifies the isolated Claude runner and sign-in. In an enabled project, look for `paired_reviews_enabled: true` and the detected CLI paths. This check makes no model call. Reopen Windows Codex and start a chat in the project you want to work on. To verify a live handoff, use `$ask-claude` with a short question.

Requirements, planning, implementation, code review, and consultation all run from the Codex chat. Windows Codex performs the edits and checks with its normal permissions. Claude receives the captured evidence in WSL. In projects with paired reviews enabled, both CLIs can also use their normal tools in the live project. To run a ticket through the dashboard instead, start `./bin/engineer serve -data .local` in WSL and open `http://127.0.0.1:8747` in Windows. The dashboard uses the WSL installation of both provider CLIs. It can discover the Linux Codex CLI bundled with Windows Codex. Check **Settings → Agent execution** or run `./bin/engineer doctor -data .local` before starting a mission.

### Claude sign-in and billing

With your Claude subscription login, local `claude -p` reviews use your plan's included usage. Paid usage credits can incur charges beyond that included usage when enabled on your account. Keep `ANTHROPIC_API_KEY` unset in the environment of the Codex MCP server to use your subscription login. For intentional API billing, supply `ANTHROPIC_API_KEY` to the MCP server's environment through your secret manager. Claude Code gives the key priority and charges the linked Console account. [Subscription usage for `claude -p`](https://support.claude.com/en/articles/15036540-use-the-claude-agent-sdk-with-your-claude-plan) · [API key precedence](https://support.claude.com/en/articles/12304248-manage-api-key-environment-variables-in-claude-code) · [Paid usage credits](https://support.claude.com/en/articles/12429409-manage-usage-credits-for-paid-claude-plans)

The workflow leaves model selection to Claude Code. The default can vary with your account and installed Claude Code version. [Claude Code model defaults](https://code.claude.com/docs/en/model-config#default-model-setting)

### Upgrade and troubleshoot

For an existing installation, update your companion checkout and repeat your platform's build, setup, and capability check above. On WSL, run setup from the same Linux account and pass the same `--windows-home` path on every update. The managed upgrade keeps saved task records and unrelated configuration. Restart Codex to load the upgraded MCP process.

| Symptom | What to check |
| --- | --- |
| GitHub says the repository was not found | Check the clone URL. For a private checkout, authenticate with a GitHub account that has access to it. |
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
