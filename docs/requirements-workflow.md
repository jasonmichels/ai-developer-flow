# Requirements review in Codex

The requirements workflow runs in your current Codex conversation. It uses your installed Claude Code CLI for one independent review and stops at reconciled requirements.

## Install for your user account

Follow the [Windows and Ubuntu WSL2 setup](engineering-workflow.md#install-on-windows-with-ubuntu-wsl2) or the [macOS setup](engineering-workflow.md#install-on-a-new-mac).

Setup installs the server executable at `~/.local/share/developeragent/bin/engineer` in the macOS or WSL account. It installs the shared review skills for Codex and Claude Code, the Codex coordinators, and the `developeragent_requirements` MCP registration for requirements, planning, implementation, and consultation.

In the table, `~` is the respective application's home. Windows Codex uses its Windows profile. Claude Code and private review records use the WSL account.

| Purpose | Location |
|---|---|
| Shared skill in Codex | ~/.agents/skills/requirements-review |
| Shared skill in local Claude Code | ~/.claude/skills/requirements-review |
| Codex coordinating skill | ~/.agents/skills/engineering-requirements |
| Private review records | ~/.local/share/developeragent/requirements |

Repeated setup is safe. It verifies existing content before writing, preserves unrelated Codex configuration, and reports conflicts with customized or unrelated files instead of overwriting them. The original requirements-review skill and its reference template remain unchanged. Its GitLab question headings are adapted to “Questions for the requester” in the coordinating conversation.

If the new MCP tools are not visible in an existing Codex conversation, reopen the conversation or app. A filesystem installation alone does not verify discovery in an already running session. Claude Code’s personal skills apply to local Code sessions; they do not install skills into ordinary Claude chat, Cowork, or cloud sessions.

## Use it

In the project you want to review, paste:

    $engineering-requirements

    Ticket:
    <the original request>

    Additional context:
    <constraints, examples, decisions, and anything the ticket leaves out>

Codex captures your supplied context and a read-only copy of the available project evidence. It reviews the snapshot with the shared skill and records its initial assessment. Claude then reviews the same original context, snapshot, skill, and template without seeing Codex’s conclusions. Codex compares the two reports and records how each material Claude concern was incorporated, rejected with evidence, or left unresolved for you.

You receive a requirements matrix, acceptance criteria, assumptions, evidence gaps, questions, and one readiness gate:

- **READY TO PLAN:** no material unresolved requirements decisions.
- **PARTIALLY READY:** some scope is understood, with specific outstanding decisions.
- **HOLD:** the requirements need decisions before planning can proceed.

A completed review may correctly end at HOLD. Readiness does not authorize implementation, and a single Claude pass does not imply Claude approved Codex’s final merged wording.

The service accepts uncommitted work and context-only requests. It does not alter your project files. Skipped files and unavailable evidence are reported rather than treated as reviewed.

## Intervene or continue later

Ask Codex to cancel an outstanding review. The coordinator calls the cancellation tool and retains completed evidence. Stopping a Codex turn alone does not prove the background Claude process was stopped.

Keep the review ID shown in the conversation. Codex can use it to retrieve persisted status and reports. When you supply clarifications, Codex creates a new immutable revision linked to the earlier review. Changed inputs invalidate earlier conclusions; stale reconciliations are rejected.

Each revision permits one Claude invocation with a 15-minute limit and bounded output. Authentication failures, malformed responses, cancellation, and interrupted runs are visible incomplete states. No paid call is silently retried. To try again, ask Codex to start a new revision.

Use $requirements-review in Codex or /requirements-review in local Claude Code when you want either tool to apply the shared review skill on its own.

## Check the installation

Run the installed executable’s capability check:

    ~/.local/share/developeragent/bin/engineer mcp --check

The check reports the installed CLI capability and shared skill identity without performing a model review. A successful local capability check does not prove network or model availability; the live smoke review verifies those separately.

For a subscription login, the host reads the default Claude Code Keychain item on macOS or the WSL account’s `~/.claude/.credentials.json` on Linux. It passes only the OAuth access token to the reviewer in memory. The credential store and refresh token stay on the host. Explicit `CLAUDE_CODE_OAUTH_TOKEN` or `ANTHROPIC_API_KEY` authentication takes precedence and is required for a custom `CLAUDE_CONFIG_DIR`. If the saved access token has expired, open Claude Code to refresh it or sign in again, then retry the review. [Claude Code environment variables](https://code.claude.com/docs/en/env-vars)
