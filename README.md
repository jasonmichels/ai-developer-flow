# AI Engineering Lead

A local engineering companion for Codex and Google Antigravity. Start with a ticket in either chat. Your chat writes the requirements assessment and plan, and Claude Code reviews them independently. With your authorization, the same chat implements the plan and gets a Claude code review. Find and resume saved work across chats, or ask Claude for a separate second opinion at any point.

## Start inside Antigravity

Build the companion and run `bin/engineer setup --user --antigravity`. For the Windows app with WSL, add `--windows-home /mnt/c/Users/YOUR_WINDOWS_USER` when running setup inside WSL. Open your project in Antigravity and start a new local chat with `/engineering-workflow` followed by your ticket. Use `/ask-claude` for a standalone second opinion.

The installer includes all 12 engineering skills. Both clients use the same local task history. When paired reviews are enabled for a project, Antigravity asks Claude for the formal review and Codex for an optional opinion. Codex-led chats keep their Neon High advisory. See the [Antigravity setup and verification guide](docs/engineering-workflow.md#use-the-skills-in-antigravity).

## Start inside Codex

The Codex workflow supports macOS and Windows with WSL2. Both use Git, Go 1.26 or newer, Codex desktop, and a signed-in Claude Code CLI. On Windows, install the Linux CLI in the WSL distribution that will hold your review history. Follow the [Windows and Ubuntu WSL2 setup](docs/engineering-workflow.md#install-on-windows-with-ubuntu-wsl2) or the [macOS setup](docs/engineering-workflow.md#install-on-a-new-mac).

Setup registers the local MCP server and installs the workflow skills for your user. The capability check verifies local Claude Code compatibility and sign-in without making a model call. Restart Codex, open the project you want to work on, and start a chat with this prompt.

```text
$engineering-workflow
Review this ticket and agree on a plan with Claude. Implement the agreed plan,
run the required checks, and return the code-review handoff.
<ticket text and context>
```

Ask to stop after requirements or planning to choose a shorter workflow. On the same installation, ask `$engineering-workflow` to find and resume a saved task. Use `$ask-claude` for a focused question with standalone context or about a saved task or current edits. See the [connected workflow guide](docs/engineering-workflow.md).

The individual stage skills are still available. Use the requirements skill to begin with review only.

```text
$engineering-requirements
Review these requirements with Claude before we plan any implementation:
<ticket text and additional context>
```

Codex and Claude use the same captured evidence and original review skill. Claude's first pass does not see Codex's conclusions. You receive a requirements matrix, proposed or confirmed acceptance criteria, dispositions for disagreements, and consolidated questions. Ask Codex to cancel a running review or revise the context when needed. Clarifications create a new revision; failed or interrupted model calls are not automatically retried.

The plain review skill is also available as `$requirements-review` in Codex and `/requirements-review` in local Claude Code. It reviews requirements on its own; `engineering-requirements` coordinates both agents. Personal filesystem skills do not install themselves into Claude web chat or Cowork.

See the [requirements workflow guide](docs/requirements-workflow.md) for setup, evidence storage, failure handling, and the five MCP tools. The older dashboard workflow below remains available separately.

When the reconciled requirements are `READY TO PLAN`, request:

```text
$engineering-plan
Draft a plan from requirements review <review ID>, review it with Claude,
and return the plan before implementation.
```

The planning stage keeps immutable input versions and a persistent finding ledger. Routine rounds continue within an initial allowance of three started Claude calls; failures and cancellations count, duplicates do not, and retries or extensions need an explicit request. Agreement requires both agents to endorse the same reviewed input without a remaining material objection. See the [planning workflow guide](docs/plan-workflow.md) for intervention, source freshness and the seven planning tools.

When the exact plan is agreed, say “implement the plan” or invoke `$engineering-implementation`. Codex preserves the current baseline, journals native edits and check results, and handles routine in-scope fixes through independent Claude review. The default is three started code-review calls and three unsuccessful local repair cycles; explicit retry or finite additional allowance is required after failure or limits. Readiness requires exact-input agreement, complete change accounting and passing applicable required checks. See the [implementation workflow guide](docs/implementation-workflow.md) for the ten tools, evidence, stops and trust boundary.

The [remaining workflow roadmap](docs/codex-workflow-roadmap.md) preserves background and earlier open decisions; the workflow guides describe implemented behavior. The [plan-review ticket](docs/tickets/plan-review-loop.md) preserves the original scope and proposed defaults; the planning guide describes the selected first-release behavior.

The application never merges, deploys, or pushes a branch. GitLab comments require an enabled setting, an exact preview, and a separate human action. A model recommendation cannot approve its own work.

## Run the existing dashboard

The [free-shipping demo](#reproducible-demo) uses simulated agents and runs real Go tests. **Mission control** shows when the task is ready for your review.

![Mission control shows the free-shipping task at Handoff, with one passing check and no unresolved findings.](docs/screenshots/dashboard-overview.png)

Open **Results & evidence** to see which order amounts the test covered and inspect the change to `shipping.go`.

![The results page shows the shipping threshold test passed for orders of $0, $99, $100, and $101 and lists the changed file.](docs/screenshots/dashboard-results.png)

Prerequisites: Git, Go 1.26 or a Go installation with automatic toolchain download enabled, and either macOS or WSL2 with Bubblewrap and user namespaces enabled for live execution. Use signed-in native Codex and Claude CLIs in the same environment as the server. The pinned SQLite dependency requires Go 1.26. The dashboard and deterministic fixture tests do not require model credentials.

```sh
go build -o bin/engineer ./cmd/engineer
./bin/engineer doctor -data .local
./bin/engineer serve -data .local
```

Open <http://127.0.0.1:8747>. Read the owner-only `.local/auth-token` file locally and paste its value into the sign-in form. Do not put that token in a URL or share it. The server prints the token's file path, not the token. Sessions expire after 12 hours and after a server restart.

Use `-addr 127.0.0.1:PORT` to select another loopback port. Public or LAN binding is rejected. Keep the data directory on a private local filesystem.

## Dashboard task workflow

1. In **Settings**, select the Codex and Claude executable paths. Use absolute paths when a CLI is not on the server process's `PATH`. The capability check reports installed versions, required flags, sandbox availability, and sanitized local authentication status. Sign in through each provider's normal flow; local login status does not prove network or model availability.
2. Register a clean local Git repository, its base branch, optional GitLab project path, and trusted check commands. Commands are JSON argument arrays, for example `["go", "test", "./..."]`; they are not shell expressions. Live runs use disposable source copies capped at 64 MiB. Ignored dependency trees are not copied; use tracked vendoring or available permitted tool caches. Missing dependencies fail visibly, and verification commands have no network access.
3. Create a task from pasted requirements or a configured GitLab source. The default team is you + Codex for implementation, with Claude providing independent critique.
4. Start requirements analysis. If the review asks for clarification, open **Requirements**, type your responses under the questions, and click **Save answers and review again**. When the review is ready for a scope decision, choose **Include**, **Defer**, or **Exclude** for each requirement and explain your decisions.
5. Approve the exact scope, then separately approve the plan. For new dashboard tasks, the worker prepares an isolated task worktree and hands control to you. Open **Native workspace**, prepare the saved chat, and open it in Codex desktop. Implement and steer there; keep changes uncommitted for review.
6. Stop native agent turns and return control from the app or `engineer native`. Fresh checks run, Claude critiques the candidate, Codex responds and fixes findings, and final verification checks the approved requirements. Review rounds are bounded; disagreements or scope changes come back to you.
7. Inspect the final evidence and use **Prepare return to Codex**. Read the refreshed context in the saved native chat, then decide how to commit. Accepting the app's handoff does not commit, push, merge or create an MR.

See the [native workflow guide](docs/native-workflow.md) for terminal commands, session behavior and ownership boundaries. The existing automatic implementation path remains available for older tasks and deterministic demos; automated fixes still use isolated staging copies.

The existing requirements-review skill is preserved byte-for-byte in `skills/requirements-review`. Both `.agents/skills` and `.claude/skills` point to the same canonical skill directories; the server also embeds them in its binary. `engineer setup --user` installs identical copies in the personal skill folders.

## Reproducible demo

The demo uses **simulated model responses and simulated human decisions**, with real disposable Git repositories, isolated worktrees, SQLite history, and executed Go tests. It does not validate provider authentication or model quality. Each demo needs a new empty data directory.

```sh
./bin/engineer demo -data .local/demo-codex -implementer codex
./bin/engineer demo -data .local/demo-claude -implementer claude
./bin/engineer serve -data .local/demo-codex -addr 127.0.0.1:8748
```

The fixture deliberately has a failing `$100` free-shipping boundary and ambiguous loyalty ideas. The demo records clarification, explicit scope exclusion, plan approval, a flawed first implementation, actual test failure, an independent simulated finding, a fix, actual passing tests, and final verification. It stops at **Ready for human review**. The original fixture checkout retains its seeded bug; the fix lives in the task worktree.

`-fixture PATH` selects the source fixture directory. Only use trusted fixture source because its Go tests execute locally. The shipped fixture's nested module is intentionally excluded from the platform's normal `go test ./...`.

## GitLab

Configure the instance URL and the name of an environment variable containing your token in Settings. The default variable name is `GITLAB_TOKEN`; the token value stays out of SQLite and the dashboard. Supply it to the server process through your existing secret-management or shell environment workflow, then restart the server if that environment changes.

Use a project namespace path such as `group/subgroup/repository`. Sources may be an issue IID (`42` or `#42`), an MR IID (`!42`), or an exact-instance issue/MR URL. Numeric project IDs work with numeric IIDs; use a matching project path for URL sources. Descriptions and bounded, paginated discussions form a versioned snapshot. External links and attachments remain references; the application does not automatically crawl or download them.

Reading can use public access or an appropriately authorized token. Posting needs write-capable access and **Allow GitLab posting** enabled. Drafting or copying questions never posts them. A failed or uncertain POST is not automatically retried; reconcile it in GitLab before considering another operation. See the [operator runbook](docs/runbook.md).

## Validation

```sh
go test ./...
go test -race ./...
go vet ./...
```

The suite exercises durable approval gates, source/plan freshness, cancellation and restart recovery, both simulated role directions, failed and passing fixture checks, review limits/disputes, Git isolation, provider process restrictions, GitLab transport boundaries, and authenticated dashboard actions. Real provider behavior must be tested separately with the installed CLI and account.

An opt-in integration test exercises the actual canonical requirements-review skill and adapter with authenticated Codex on a newly copied fixture:

```sh
ENGINEER_LIVE_INTAKE=1 go test -run '^TestLiveCanonicalRequirementsIntake$' -v -count=1 -timeout 4m ./internal/workflow
```

It makes a real provider request, stops at scope approval or clarification, and checks that no approvals or code changes occurred. It is skipped by default and does not test a full live implementation or reciprocal review loop.

## Scope and current limits

- Windows with WSL2 supports all stages in the Codex conversation. Codex performs native edits and checks. Bubblewrap isolates the independent Claude reviews. When you use the dashboard, Bubblewrap isolates its Codex and Claude runs and its offline verification commands. On macOS the dashboard uses Seatbelt.
- Automated implementation and review fixes use host-published staging copies. Native work uses your coding tool's normal permissions in the task worktree. Stop native turns before returning control; the app cannot lock out independently opened editors. Checks use separate copies and never publish their changes.
- Native steering chats receive labeled task context. Automated reviewer conversations stay independent; native messages are not continuously mirrored into the dashboard. Read the refreshed context file when returning to an already open chat.
- One workflow phase runs at a time. Each implementation has its own branch and worktree; parallel task execution is not enabled.
- The default review cap is three rounds. Material disagreement, scope drift, stale evidence, missing capabilities, and interrupted execution stop for a human decision.
- A copy-ready MR draft is included in the final handoff. Remote MR creation, branch push, merge, deployment, scheduling, public access, and automatic linked-attachment retrieval are not implemented.
- `engineer prune` previews expired raw run/check log cleanup using the retention-days setting; `-confirm` explicitly applies it for old human-completed tasks. Approvals, events, final results, and worktrees stay. There is no automatic purge; see the [runbook](docs/runbook.md#retention-and-cleanup).
- Provider usage/cost is not estimated. The application records measured durations, CLI versions, exit codes, and captured evidence.
- The sandbox limits file access/writes and routes provider traffic through a local proxy that checks both CONNECT destination and TLS SNI. Missing/malformed SNI and encrypted ClientHello are rejected. Encrypted HTTP content is not inspected; provider processes still need their selected credentials and native auth services.
- Process-group cleanup is best effort on macOS. Deliberately detached descendants may temporarily outlive a run, with access limited to its discarded stage/scratch and other allowed resources; the provider proxy closes. This is not a VM, complete descendant reaping, or CPU/memory resource containment.

[Architecture](docs/architecture.md) · [Security model](docs/security.md) · [Operator runbook](docs/runbook.md) · [Configuration example](config.example.json) · [Requirements review](docs/requirements-review.md) · [Original specification](docs/AI_ENGINEERING_PLATFORM_SPEC.md)

[Contributing](CONTRIBUTING.md) · [MIT license](LICENSE)
