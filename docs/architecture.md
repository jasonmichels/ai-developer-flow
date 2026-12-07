# Architecture

The application has a native conversation MCP entry point and the existing dashboard entry point, each served by one Go process with embedded templates, assets, and skill documents. SQLite holds durable state and append-only audit evidence. Dashboard task Git worktrees keep each candidate separate from the registered checkout. New dashboard tasks hand initial implementation to the user's native coding tool. Automated review/fix subprocesses operate on disposable source copies, whose captured changes the host publishes into the task worktree.

```mermaid
flowchart LR
    Human[Authenticated local browser] --> Web[Go web handlers]
    Web --> Workflow[Durable workflow engine]
    Workflow --> Store[(SQLite)]
    Workflow --> Workspace[Git worktrees and review snapshots]
    Workflow --> Stage[Disposable per-run source copies]
    Workflow --> Runner[Bounded CLI runner and OS sandbox]
    Runner --> Stage
    Stage --> Publish[Host captures and validates bytes]
    Publish --> Workspace
    Runner --> Codex[Codex CLI]
    Runner --> Claude[Claude CLI]
    Workflow --> Tickets[GitLab adapter]
    Workflow --> Skills[Embedded canonical skills]
```

## Native conversation services

`engineer mcp` composes requirements, planning and implementation tool registrations on the installed `developeragent_requirements` transport. Existing standalone requirements/planning server constructors and tool contracts remain available. The current Codex conversation authors requirements and plans, then performs explicitly requested native edits/checks; the companion journals those operations and manages independent read-only Claude reviews. It does not launch a replacement Codex implementation process.

`internal/implementation` binds exact eligible `internal/planning` contracts, captures a dirty/non-Git baseline, journals owner-bound operations, and retains candidate/check/finding/allowance history in its own SQLite store. `internal/implementationmcp` exposes the ten implementation operations. Optimistic revisions and stable request IDs protect durable mutations; captured identities and full change accounting govern readiness. Native execution is agent-reported evidence, with no global interception claim.

`internal/evidence` owns only the shared immutable artifact write primitive. Requirements, planning and implementation retain separate policy and state, using the established `artifacts/<id>/<kind>-<sha256>.md` layout. Shared workspace comparison is content-based; it does not grant workflow transitions. The [implementation guide](implementation-workflow.md) describes the trust boundary, review/check prerequisites and separate native cancellation controls. Existing dashboard, native-task and automatic execution paths remain supported.

## Package responsibilities

| Package | Responsibility |
| --- | --- |
| `cmd/engineer` | Native `setup`/`mcp`, dashboard `serve`/`doctor`/`native`, fixture `demo`, and preview/confirmed `prune`; private data-directory ownership, loopback listener, login-token lifecycle, graceful shutdown. |
| `internal/web` | Server-rendered queue, task views, settings, session auth, CSRF/origin checks, and revision polling. |
| `internal/model` | Task, artifact, approval, requirement, review, plan, check, and settings structures. |
| `internal/store` | SQLite schema, JSON documents, optimistic task revisions, transactional event/decision/artifact writes, and external-operation claims. |
| `internal/workflow` | State transitions, exact-hash approvals, provider prompts/output validation, bounded review/rework, final evidence checks, cancellation, and restart recovery. |
| `internal/runner` | Runtime CLI capability probes, argv construction, bounded stdout/stderr, timeout/cancel handling, redaction, and process isolation using macOS Seatbelt or Bubblewrap for read-only Claude reviews in WSL2. |
| `internal/nativebridge` | Saved native steering conversations, Codex metadata-only app-server preparation, and safely quoted native CLI commands. Separate from isolated automated runs. |
| `internal/workspace` | Clean-state/base checks, task branches/worktrees, locks, read-only snapshots, per-run staging copies, rooted host publication, diff capture, and path safeguards. |
| `internal/tickets` | Same-origin GitLab issue/MR ingestion, paginated discussion snapshots, versioning, and single-attempt comment writes. |
| `internal/demo` | Explicitly simulated agents/human decisions over real disposable Git state and actual Go tests. Never a production-provider fallback. |
| `skills` | Embedded canonical requirements, planning, code-review and workflow skills. |

## Provider transport

Codex uses its local app-server JSON-RPC transport over stdio. Capability probing asks the installed binary to generate its protocol schema and verifies `externalSandbox` and structured-output support before a run. The host performs initialize → thread/start → turn/start and collects the bounded turn result. Its explicit external-sandbox policy delegates enforcement to the mandatory outer Seatbelt profile, avoiding an unsupported nested macOS sandbox. Interactive approval requests stop and escalate; they are not automatically granted.

Claude uses its probed noninteractive CLI output/tool controls under the same mandatory process boundary. The two roles receive separate runs and snapshots. Local auth probes provide sanitized signed-in/not-authenticated status; they do not establish network or account entitlement.

Provider processes can connect only to an ephemeral loopback CONNECT proxy that allows the selected provider's configured TLS hosts. Before forwarding a tunnel, it parses a bounded TLS ClientHello and requires its SNI to match the selected CONNECT destination. Missing/malformed SNI and encrypted ClientHello are rejected. Encrypted HTTP contents are not inspected or logged. Managed verification commands have no network access. Credential environment variables/files are separated by provider; native OS authentication-service exceptions still exist, and the selected CLI's shell tools share its process permissions.

## Staging and publication

For every dashboard-managed implementation/rework invocation, the host creates a new writable source copy from eligible tracked and non-ignored untracked files. Git metadata, runtime configuration, sensitive paths, and ignored dependency trees are excluded. Source capture is bounded to 64 MiB; symlinks and non-regular files are rejected. The subprocess gets the staging directory as its working directory, with no write grant for the published task worktree.

After a successful run with a valid response, the host captures candidate regular-file bytes into memory and checks a second capture for concurrent change. It compares the original task-worktree manifest with its baseline and publishes through `os.Root`-scoped file operations while the task writer lock is held. A detached subprocess cannot change those already captured host bytes or write the published candidate. Publication is not an all-files filesystem transaction: interruption or I/O failure requires inspection of any partial host-applied changes before retry.

Configured checks run in separate staging copies. They never publish output to the task worktree. Changes/deletions of existing staged source make verification fail; ordinary generated output is discarded with the copy. This avoids treating test-created source mutations as the reviewed candidate. Dependency availability is deliberately narrower than the user's working directory: use tracked vendoring or available permitted caches, and treat missing dependencies as a visible failed check.

Process-group termination and cleanup are best effort on macOS. A descendant that creates a new session can temporarily survive; it retains only its sandbox grants, including the discarded run's stage/scratch, and the provider proxy is closed after the run. The host does not claim complete descendant reaping, CPU/memory containment, or VM-level isolation.

## Durable execution

The worker executes one phase at a time. Every transition records the previous and next state, timestamp, actor, and reason. A task stores the active state plus current materialized artifacts; historical content remains in hash-addressed artifact rows. SQLite task revisions prevent a late process result from overwriting a newer human cancellation or decision.

The default path for new dashboard tasks is:

```text
DRAFT → INTAKE → REQUIREMENTS_REVIEW → AWAITING_SCOPE_APPROVAL
      → PLANNING → AWAITING_PLAN_APPROVAL → QUEUED → NATIVE_CONTROL
      → TESTING → PEER_REVIEW ↔ REWORK → VERIFYING
      → READY_FOR_HUMAN_REVIEW → COMPLETED
```

Clarification, blocked, failed, canceled, and escalated states retain their reasons and evidence. Restart recovery marks interrupted active phases blocked and requires an explicit retry; it does not assume a terminated subprocess left no edits. Queued work remains queued. Application startup holds a data-directory lock to avoid competing server instances.

The retained automatic path uses `IMPLEMENTING` after `QUEUED` for older tasks and deterministic demos. Native takeover during an active phase first records `PAUSING`, cancels the worker and waits for final output/cleanup. `NATIVE_CONTROL` survives restart. Returning requires a stopped-session attestation, worktree identity and candidate validation, and fresh checks/review even if candidate bytes are unchanged. Stale approvals or out-of-plan changes release ownership into a blocked state for renewed planning.

The `engineer native` command calls a narrow bearer-authenticated loopback API on the running server; it never opens a second engine or grants scope/plan approval. Its status response omits bulky run history. Shared context lives outside the candidate source tree and contains full approved scope/plan, bounded supporting evidence and the human's implementation note. The next reviewer receives that note as task data.

Codex's native steering chat is created in the normal native profile through supported `thread/start`, `thread/name/set` and `thread/inject_items` operations, without `turn/start`. The bridge disables and verifies hooks for its metadata process, without changing native config. Native MCP configuration remains in effect. Preparation and final context refresh revalidate the worktree afterward. A loaded desktop chat can retain old in-memory context, so the UI supplies an explicit prompt to read the current context file. Claude handoff supplies an initial UUID-session command and an exact resume command. Native conversations are separate from the independently run review sessions; this is an integration with native tools, not an embedded coding environment or OpenAI Agents SDK application.

## Approval and evidence binding

A scope approval records an explicit decision for every requirement and binds to the current requirements/source content. A plan must bind to that scope, cover every approved requirement, and cite configured checks. Plan approval binds to the exact plan hash. Revisions invalidate current authority without deleting historical decisions.

Before edits, the engine verifies the approved artifacts, captured base commit, and when appropriate the GitLab source revision. Each task gets its own branch/worktree. Checks and independent reviews refer to the candidate snapshot hash. A changed candidate cannot reuse older test evidence as final acceptance.

The first peer-review prompt contains the ticket, approved scope and plan, actual diff, and check evidence. It does not include the implementer's summary. Later rounds receive prior findings and responses so they can verify fixes and expose disagreement. Findings retain stable IDs; omitted unresolved findings remain open. A maximum round count bounds iteration.

Final readiness requires current approvals, executed passing checks for the candidate, independent review, verified requirements, and no unresolved material findings or scope drift. Human completion performs another freshness check. A ready recommendation still requires human review of the final diff.

The final gate also produces a copy-ready MR description and retains it as a `merge_request_draft` artifact. The results screen can copy this text; it does not call a remote MR-creation or push endpoint.

## Storage

`engineering.db` uses SQLite WAL mode and a schema-version table. Repository/task/settings records are JSON documents; events, decisions, artifacts, and external-operation claims have separate tables. A task update and its audit records commit together. Schema triggers reject updates/deletions to events and decisions and reject updates to stored artifacts.

Artifacts contain redacted raw agent output, human-readable/structured reports, snapshots, checks, and diffs. Provider tokens are not configuration fields: settings store the environment-variable name. Filesystem protections are part of the local trust boundary; the database is not encrypted at rest.

The data directory also contains the owner-only login token, task worktrees, read-only snapshots, disposable staging/scratch directories, and locks. It is operational state, not source to commit. Backup must include the original repositories because task worktrees refer to their Git metadata.

Explicit `prune` cleanup considers only `COMPLETED` tasks whose last update predates the configured retention cutoff. The default is a dry run. With `-confirm`, it deletes their raw run/check artifacts and replaces duplicated check stdout/stderr with an expiration notice while preserving exit codes and snapshot hashes. It records an audit event and keeps approved artifacts, decisions, events, final results/diffs, MR drafts, and worktrees. No background purge runs.

## GitLab transport

The client accepts only the configured HTTPS origin, with HTTP allowed for loopback fixture servers. It rejects redirects and ambiguous project/URL combinations. Issue/MR bodies and discussion notes form a bounded source snapshot; note changes alter its version even if the issue timestamp stays the same. Unsupported external attachments remain links.

The workflow owns comment preview approval and a durable at-most-once operation claim. The client makes one POST attempt and does not replay a timeout. An uncertain result requires reconciliation against GitLab. No GitLab MR creation, push, merge, label change, or deployment endpoint is implemented.

The adapter follows GitLab's [issues](https://docs.gitlab.com/api/issues/), [merge requests](https://docs.gitlab.com/api/merge_requests/), [discussions](https://docs.gitlab.com/api/discussions/), and [notes](https://docs.gitlab.com/api/notes/) API contracts; runtime permissions and server limits still determine which operations are available.

## Extension boundaries

The current provider and check interfaces support deterministic test doubles without weakening production permissions. Adding another OS requires a tested whole-process sandbox implementation; changing prompts alone is insufficient. Parallel scheduling, broader retention/deletion, remote MR creation, and scheduled work are separate additions and must preserve the same approval and audit contracts.
