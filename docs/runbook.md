# Operator runbook

## Start and stop

Build with `go build -o bin/engineer ./cmd/engineer`. Run `./bin/engineer serve -data .local`, then open the displayed loopback URL. Read `.local/auth-token` locally for sign-in. Use Settings to configure the provider paths, limits, GitLab instance/environment-variable name, repositories, and checks.

Use Ctrl-C or a normal termination signal to stop the server. It cancels the worker and shuts down the HTTP server. Process-group cleanup is best effort: a deliberately detached child may temporarily remain, confined to its run's sandbox grants and discarded stage/scratch, with the provider proxy closed. Inspect unexpected remaining processes through normal system tools; do not assume cancellation provides VM-level resource containment. Start again with the same `-data` directory to retain tasks and audit history. A second server using that data directory is rejected.

`doctor` probes configured executable versions, required help flags, OS sandbox availability, and local provider authentication status. It reports sanitized health information without credentials. A reported login does not prove subscription access, network reachability, or valid model responses. Perform normal provider sign-in outside the dashboard. Do not paste credentials into a task.

On WSL2, run the server from the Linux distribution where the repositories, provider logins, and verification tools are installed. The dashboard recognizes the bundled Linux Codex CLI and the native payload of an official Linux npm installation. Register a verification command that works offline. Checks can use distribution-installed tools, local Go module download archives and installed Go toolchains, and Node from NVM. A launcher that depends on a private home directory, such as a virtual environment outside the project, needs an equivalent runtime available to the check.

## Native conversation workflow

Use the [requirements](requirements-workflow.md), [planning](plan-workflow.md) and [implementation](implementation-workflow.md) guides for the Codex MCP workflow. Rebuild and repeat the [setup command for your platform](engineering-workflow.md). When updating Windows Codex from WSL, keep the same `--windows-home` path. `engineer mcp --check` probes local capabilities and reports the rubric hashes without a model request.

For an implementation stop, use `impl_cancel` and stop known native sessions through their own controls. Retain the candidate and record native cancellation separately from managed Claude cancellation. After restart, inspect retained source and uncertain operations; do not replay a possibly completed edit or check. Explicit continuation uses remaining allowance, and further attempts/cycles require a finite actual user grant. Native evidence is agent-reported, and changed source can invalidate prior checks or reviews. Never reset, stash or clean existing edits to remove a blocker.

Private native records live in the existing requirements data directory with `planning` and `implementation` subdirectories. Preserve all three when backing up; setup does not migrate or remove old records. The dashboard cleanup command does not prune this native evidence.

## Task decisions

| State | Operator action |
| --- | --- |
| Draft | Inspect pasted/source context and start analysis. |
| Awaiting clarification | Open **Requirements**, answer the questions in place, and choose **Save answers and review again**. The dashboard adds the answers to the ticket context and starts a new read-only review. |
| Awaiting scope approval | Inspect the matrix; record include/defer/exclude for every requirement and rationale where needed. |
| Awaiting plan approval | Review affected files, risks, and requirement-to-check mapping; approve this exact version or request changes. |
| Blocked after restart | Inspect retained worktree, latest run output, and current base before an explicit retry. |
| Escalated | Resolve the material disagreement, scope drift, or exhausted rounds. A changed scope needs new approvals. |
| Ready for human review | Review exact diff, test evidence, findings, and remaining risks; copy the MR draft if useful and accept the handoff only when satisfied. Copying creates no remote MR. |
| Completed | The handoff was accepted. Push/MR/merge/deployment remain separate manual operations. |

Cancellation preserves the published task worktree and evidence. Live agents work in disposable staging copies; a failed/canceled run does not intentionally publish that stage. An interrupted host publication can leave partial changes because publication is not an all-files transaction. Inspect the published worktree and logs before retrying. Retry revalidates required approvals and repository state. Do not reset, clean, or stash another person's changes to make a task pass.

## GitLab comments and freshness

Set the GitLab token in the environment of the server process using an existing secure mechanism. The Settings form receives only the variable's name. A public ticket may be readable without a token; posting requires suitable write permission. Do not enable posting until the target instance/project and access are correct.

Draft questions, inspect the exact text, then use the separate Post action. The application will not automatically retry a POST after a timeout, HTTP failure, or malformed response because the comment might already exist. Inspect the target ticket manually, compare the draft, and reconcile the result. Do not delete an external-operation claim from SQLite to force a retry. If a genuinely new comment is needed, prepare a separately reviewed operation after reconciliation; the current application does not provide a claim-reset control.

Use Refresh ticket to ingest changed GitLab content. The snapshot version includes issue/MR metadata and discussion contents. Changed scope requires renewed review and approval. A pagination or response-size failure means the snapshot is incomplete; do not treat the partial content as reviewed. Narrow the source or paste the relevant complete context explicitly.

## Common failures

| Symptom | What to check |
| --- | --- |
| CLI executable not found | Select the actual absolute executable path in Settings; the server may have a different PATH from an interactive shell. |
| Missing flags or isolation unavailable | Compare `doctor` output with the installed CLI. Upgrade through the official provider mechanism if appropriate; do not remove sandbox gates to force execution. |
| Provider login/network failure | Check the sanitized local auth status, authenticate the CLI normally if needed, and verify account/network access. A local login report does not prove a provider request will succeed. |
| Verification lacks dependencies | Live stages exclude ignored dependency trees and are capped at 64 MiB of eligible source. Use tracked vendoring or available permitted tool caches. Installing only into an ignored `node_modules`/virtualenv in the active checkout will not make it available in a stage. Checks have no network access; missing dependencies fail visibly. |
| Per-run source copy exceeds 64 MiB | Narrow the repository/task input or reduce included source. Do not disable the bound or silently omit required files. |
| Verification command modified staged source | Inspect the check command. It must verify existing source without rewriting it; generated output is discarded, and checks never publish changes into the task worktree. |
| Provider proxy rejected a connection | The selected destination must be an allowed provider TLS host with matching ordinary TLS SNI. Missing/malformed SNI and encrypted ClientHello are intentionally rejected; encrypted HTTP content is not inspected. |
| Repository contains uncommitted work | Commit intentionally or register a separate clean checkout. The application will not modify/stash/clean the active work. |
| Base branch moved | Re-review against the new base and renew scope/plan approvals. A retry alone does not make stale evidence current. |
| Output cannot be normalized | Inspect the two retained attempts. Correct missing input or provider configuration, then retry deliberately. |
| Review limit or material disagreement | Inspect finding evidence and rebuttals; make a human decision. Do not increase rounds merely to obtain agreement. |
| Candidate changed after tests/review | Inspect the extra changes and rerun the necessary review/check stages; old evidence cannot authorize final acceptance. |
| Form expired | Reload the current page, review the latest artifact, and submit using the new session/CSRF value. |

## Backup and restore

Stop the server and wait for it to exit before a filesystem backup. Copy the **entire private data directory**, including SQLite sidecar files if present, and separately back up the registered source repositories and their `.git` directories. A task worktree's `.git` file points into its source repository, so a data-directory copy alone is not a portable repository backup.

Keep backups private and encrypted using your normal local backup system. They contain source text, diffs, ticket discussion context, run output, and a dashboard login token even though known provider token formats are redacted. Do not commit backups to Git.

Restore with the server stopped, at the same paths when practical. If source/worktree locations move, inspect and repair Git worktree registrations deliberately before retrying any task. Confirm database, token, and directory ownership/modes remain private. Start the server, inspect recovered blocked tasks, and compare the repository base and worktree before retrying. Rotate the local dashboard token by stopping the server and removing only its `auth-token` file when revoking old browser access is intended; the next start creates a new token.

## Retention and cleanup

The retention-days setting controls explicit cleanup of old completed-task logs. Stop the server first so the CLI can own the data-directory lock, then preview:

```sh
./bin/engineer prune -data .local
```

Only tasks in `COMPLETED` state whose last update is older than the retention cutoff are eligible. Ready-for-review, canceled, blocked, escalated, and active tasks are not pruned. Inspect the preview and retain a private backup if you need the raw logs. To deliberately apply the same policy:

```sh
./bin/engineer prune -data .local -confirm
```

This removes raw `run_*` and `checks` artifacts for eligible tasks and expires duplicated check stdout/stderr. It retains check exit codes and snapshot hashes, approved scope/plan/source artifacts, decisions, event history, final verification and diffs, MR drafts, and worktrees. Cleanup records its own event. There is no automatic purge, full-task deletion, or secure-erasure guarantee; a backup may still contain expired output.

After a task has been accepted and all desired changes/evidence are saved, stop the server and inspect `git worktree list` in the source repository. Use Git's normal worktree-removal process only for the exact disposable task path, and remove branches only after confirming their changes are retained elsewhere. The application does not perform this potentially destructive cleanup for you. Never remove an active task's directory or shared source `.git` metadata.

For a disposable demo, stop its server, inspect the demo data directory and its contained repositories, and remove that dedicated directory only when the demonstration is no longer needed. Keep demo and real data directories separate.

## Validate an installation

Run `go test ./...`, `go test -race ./...`, and `go vet ./...` from the project root. Run each `demo` direction with a new data directory, then inspect its dashboard. The fixture intentionally fails before rework and passes after the inclusive-threshold fix.

For a live provider trial, use a separate throwaway repository with bounded requirements and explicit human approvals. Confirm each provider's version, read-only reviewer protections, actual check results, retained raw output, and final diff. Record unavailable credentials or unsupported capabilities as unverified; do not label a deterministic demo as a live Codex/Claude run.

For the narrower read-only canonical-skill check, run `ENGINEER_LIVE_INTAKE=1 go test -run '^TestLiveCanonicalRequirementsIntake$' -v -count=1 -timeout 4m ./internal/workflow`. This requires supported authenticated Codex and calls the real provider using a newly copied fixture. It asserts a valid requirements report, absence of scope/plan approvals or implementation worktree, and unchanged source files/HEAD. It does not authorize implementation or establish a full live reciprocal loop.
