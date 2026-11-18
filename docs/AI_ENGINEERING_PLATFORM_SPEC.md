# AI Engineering Lead — Implementation Specification

**Status:** Build handoff / proposed design  
**Date:** 2026-11-12  
**Primary user:** Software engineer managing Codex and Claude Code on the same local machine/repository  
**Goal:** Assign engineering work for the day, validate what actually needs building, delegate implementation and independent reviews, and inspect exceptions and results from a web dashboard.

> **Instructions for the implementing agent:** Treat this document as a product/engineering specification, **not** authorization to deploy, merge, publish comments, or change production data. Start by inspecting the repository and installed CLIs, identifying gaps and decisions, and proposing a phased plan. Do not invent capabilities or assume undocumented flags. Build incrementally with tests and explicit approval gates. Preserve existing user code and configuration.

## 1. Product vision

Build a local-first **AI Engineering Lead** that coordinates Codex and Claude Code while a human controls scope and high-impact decisions. The user begins the day by choosing tickets/tasks, approves what should be built, and receives evidence-based reports rather than manually copying review comments between models.

### Primary outcomes

- Prevent overbuilding from inflated, ambiguous, or AI-expanded tickets.
- Minimize manual copy/paste between Codex and Claude Code.
- Allow either Codex or Claude Code to implement; have the other independently review.
- Automatically iterate on *valid* review findings without infinite loops.
- Give the user a browser dashboard to assign work, inspect requirements, track jobs, compare disagreements, review diffs, and approve next steps.
- Preserve auditability: what was requested, approved, implemented, challenged, tested, and left unresolved.

### Non-goals for initial release

- Unattended production deployment or automatic merging.
- Autonomous removal of explicitly requested requirements.
- A generalized SaaS, multi-tenant platform, microservice architecture, or cloud dependency.
- Guaranteeing correctness because two models agree.
- Giving models unrestricted terminal or GitLab permissions.

## 2. Existing asset: requirements-review skill — REUSE, DO NOT REWRITE

An existing Codex/Claude-compatible skill named **`requirements-review`** has already been created. Its deliverables in this conversation are `requirements-review-skill.zip`, containing:

- `requirements-review/SKILL.md`
- `requirements-review/references/review-template.md`

**Important:** The implementer must obtain the actual skill files from the user or this handoff; do **not** assume the ZIP is inside the target repository. If unavailable, ask for the files and treat the requirements-review integration as blocked rather than pretending the skill exists.

The skill's current contract:

- **Read-only review:** no application code edits, package installs, destructive commands, GitLab posts, or implementation.
- Identify the business problem and distinguish desired outcome from proposed solution.
- Atomize requirements into IDs and evaluate eight dimensions: outcome traceability, scope/proportionality, existing-system fit, ambiguity, dependencies, operational/nonfunctional concerns, verification, and complexity cost.
- Label evidence `Verified`, `Stated`, `Inferred`, or `Unknown` and classify requirements `READY`, `CLARIFY`, `CHALLENGE`, or `BLOCKED`.
- Recommend confirmed baseline, proposed simplifications, pending decisions, safe parallel work, and gate `READY TO PLAN`, `PARTIALLY READY`, or `HOLD`.
- Draft **copy-ready GitLab clarification questions** but do not post them without approval.
- Never silently remove requirements or infer that lack of justification proves a requirement is unnecessary.
- Produce a structured report following its included review template.

### Integration plan

1. Install or reference the **same canonical skill content** for both tools. Typical locations: Codex `~/.agents/skills/requirements-review/` or repository `.agents/skills/...`; Claude Code `~/.claude/skills/requirements-review/` or repository `.claude/skills/...`. Verify paths against installed versions; symlinks are optional, not required.
2. Create a **machine-readable adapter** that transforms the skill's human-readable findings into the platform's review schema; retain original output and source references. Do not change the skill's behavioral contract merely to suit the UI.
3. In the UI, distinguish **analysis completed** from **scope approved**. `READY TO PLAN` does not itself authorize implementation.
4. Offer a **GitLab-ready draft** with an explicit human-controlled Post action, never automatic posting by default.
5. Optionally run a second independent requirements review using the other model and compare findings; this is a later enhancement, not a blocker for the first release.

## 3. End-to-end workflow

```mermaid
flowchart TD
    U[Human: choose tickets and goals] --> D[Web dashboard / local Go server]
    D --> I[Ingest ticket + linked context + repository state]
    I --> R[Existing requirements-review skill]
    R --> G{Requirements gate}
    G -->|HOLD| Q[Draft GitLab questions / await decision]
    G -->|PARTIALLY READY| P[Human approves limited scope]
    G -->|READY TO PLAN| P
    Q -->|Stakeholder replies / user updates| I
    P --> A[Implementation planning + acceptance-test mapping]
    A --> H{Human approves plan / scope}
    H -->|Revise| A
    H -->|Approve| W[Isolated worktree / branch + assigned implementer]
    W --> C[Codex OR Claude Code implements]
    C --> T[Tests / lint / build / diff checks]
    T --> V[Other model: independent read-only review]
    V --> F{Material findings?}
    F -->|Yes, within round limit| X[Implementer assesses evidence and fixes valid issues]
    X --> T
    F -->|No| E[Acceptance / scope verification]
    F -->|Unresolved, conflict, or limit| ESC[Human escalation]
    E --> Z{Passes release gate?}
    Z -->|No| ESC
    Z -->|Yes| OUT[Final report + diff + MR draft / optional MR creation]
    OUT --> U2[Human reviews and decides to merge]
    ESC --> U2
    D -.-> DB[(Local job/event/artifact store)]
    I -.-> DB
    R -.-> DB
    C -.-> DB
    V -.-> DB
    E -.-> DB
```

### State machine

`DRAFT → INTAKE → REQUIREMENTS_REVIEW → AWAITING_SCOPE_APPROVAL → PLANNING → AWAITING_PLAN_APPROVAL → QUEUED → IMPLEMENTING → TESTING → PEER_REVIEW → REWORK (repeat) → VERIFYING → READY_FOR_HUMAN_REVIEW → COMPLETED`

Alternative terminal/paused states: `AWAITING_CLARIFICATION`, `BLOCKED`, `FAILED`, `CANCELED`, `ESCALATED`. Persist state transitions, timestamps, actor, and reasons; never hide a transition behind a generic “done” status.

## 4. Web dashboard — REQUIRED, not a future optional add-on

Serve a responsive, authenticated **local web dashboard** from the Go application. Keep frontend lightweight (server-rendered HTML + minimal vanilla JS is preferred; avoid heavyweight frontend infrastructure unless justified). Localhost-only by default.

### Required screens

1. **Today / Work Queue:** create a task from ticket URL/ID or pasted specification; select repository, base branch, implementer (Codex/Claude), priority, and approval mode. Show queued/running/blocked/review-ready items, durations, and next actions.
2. **Task Detail / Timeline:** objective, ticket source, immutable snapshots of approved scope, workflow phase, execution log excerpts, timestamps, model/CLI versions, working branch/worktree, and failure/retry controls.
3. **Requirements Review:** per-requirement matrix (ID, requested behavior, source/evidence, classification, risk, acceptance criteria, decision); proposed simplifications; clear **Approve scope**, **Request changes**, **Draft questions**, **Copy**, and explicitly authorized **Post to GitLab** controls.
4. **Implementation Plan:** codebase findings, affected files, proposed architecture, dependencies, test plan, estimates/risk (qualitative), approval gate, and change history.
5. **Dual-Model Review:** review rounds, model roles, findings with severity/file/line/evidence, implementer responses, status (`open`, `accepted`, `fixed`, `verified`, `rejected-with-evidence`, `disputed`, `deferred`), and side-by-side disagreement history.
6. **Verification & Results:** requirements-to-test traceability, command results, failed checks, scope drift, diff/commit summary, remaining risks, and final recommendation. Provide human-controlled MR creation/merge handoff; **never auto-merge in v1**.
7. **Settings:** CLI paths/version checks, repository registry, GitLab configuration, permissions, concurrency/round limits, model assignment, timeouts, data retention, and secrets health (never display secrets).

### Dashboard behavior

- Live updates via SSE or lightweight polling; reconnect safely without losing events.
- Prominent human decision inbox with **why the workflow stopped** and exact action needed.
- Readable on laptop and phone, but no requirement for public internet access.
- Accessible keyboard navigation, descriptive statuses, and error messages.
- Clear distinction between a model's recommendation and a human-approved decision.
- Do not represent model agreement as proof of correctness.

## 5. Services and architecture

**Preferred stack:** one Go monolith, SQLite for durable local storage, standard library where practical, server-rendered templates, small JS/CSS assets bundled into binary, local CLI subprocesses. Use no external services beyond configured GitLab and model CLI providers unless approved.

Suggested modules (internal packages, not separate deployed services):

- `web`: routes, auth, templates, SSE, input validation.
- `workflow`: durable state machine, transitions, approval gates, retries, scheduling.
- `tickets`: GitLab issue/MR ingestion, comments, attachments/links where accessible; manual paste fallback.
- `requirements`: skill invocation/adapter, evidence, question drafts, approval snapshot.
- `planning`: architecture/acceptance mapping and plan approval.
- `runner`: Codex and Claude CLI adapters; subprocess lifecycle, structured output parsing, bounded execution.
- `workspace`: repository registry, branch/worktree isolation, clean-tree checks, locking, diff capture.
- `review`: independent reviewer, finding normalization, deduplication, resolution loop, escalation.
- `verify`: builds/tests/lint, acceptance checks, scope traceability, final release gate.
- `store`: SQLite schema/migrations, events, artifacts, decisions, configuration.

### CLI adapter requirements

- Probe installed versions and supported noninteractive/structured-output options at runtime. Do not hardcode assumptions about `codex exec`, `codex review`, or `claude -p` flags without verification.
- Support either model as implementer and the other as reviewer.
- Execute subprocesses with argv arrays (no shell string concatenation), explicit cwd, timeouts, cancellation, output size limits, and environment allowlists.
- Capture stdout/stderr separately; redact secrets and sensitive tokens in persisted logs.
- Reviewer must receive **independent ticket context, approved scope, diff, and test results**; avoid priming it with implementer's self-assessment before first review.
- Enforce reviewer read-only permissions using CLI/tool configuration **and** filesystem/worktree safeguards where feasible; do not rely on prompt instructions alone.
- On malformed output, retry a bounded number of times, preserve raw output, and escalate if normalization fails.

### Git/repository safety

- Never run competing writers in the same worktree. Use a **dedicated branch and isolated worktree per task**; reviewer uses read-only access to that snapshot/diff.
- Do not touch uncommitted user work. Check status before creating a task; never reset/clean/stash without explicit consent.
- Define base branch and capture base commit SHA. If the base changes, detect staleness and request revalidation/rebase approval as needed.
- Support parallel tasks only when worktrees and resource limits permit; default concurrency to **1** until tested.
- No automatic pushes, GitLab comments, merge requests, merges, or deployments without separate explicit approval and configured permissions. MR creation can become an approved action in a later phase.

## 6. Dual-agent review engine

### Default loop

1. Implementer changes code in isolated worktree and produces an implementation summary.
2. Run configured tests/build/lint; retain evidence even on failure.
3. Reviewer independently inspects diff and relevant code, returns structured findings.
4. Normalize findings to stable IDs and severity: `critical`, `high`, `medium`, `low`, `suggestion`. Require file/line (when applicable), reproduction or reasoning, impact, and proposed remedy.
5. Implementer evaluates each finding: accept/fix, reject with specific evidence, or request human decision.
6. Re-run checks and ask reviewer to **verify specific fixes and search for regressions**. Preserve history, do not overwrite previous findings.
7. Stop when no unresolved critical/high findings, required checks pass, acceptance criteria are verified, and no unresolved material scope decisions remain; otherwise escalate on disagreement or limit.

**Default maximum:** 3 review rounds, configurable. Do not chase cosmetic agreement or automatically implement speculative suggestions. Avoid “both models agree” as the sole stopping condition.

### Escalation triggers

- Conflicting or missing requirements; proposed removal of an explicit requirement.
- Security/privacy/data-loss risk, destructive migration, credentials/permissions, broad architectural change.
- Review disagreement with material impact after one evidence-based rebuttal.
- Repeated test failures, timeout, budget/round limit, CLI failure, or ambiguous repository state.
- Scope drift beyond approved snapshot.

## 7. Planning and verification skills (TO BUILD)

### `implementation-plan` skill

Input: approved scope, repository snapshot, ticket context. Output: minimal-change design, affected code paths, reuse opportunities, data/API compatibility, risks, dependencies, test plan, acceptance mapping, open decisions. Must challenge unnecessary frameworks/services. **Read-only until plan approval.**

### `engineering-verification` skill

Input: approved scope, final diff, codebase, test evidence, review history. Output: requirement-by-requirement verification, regression/security/operational concerns, unrequested functionality, unresolved findings, and release recommendation. **Must not claim unexecuted tests passed.**

### `dual-agent-review` workflow/skill

Implement the orchestrated cross-model loop above. A reusable skill may provide prompts, but **durable state, permissions, subprocess management, and stopping rules must live in the Go application**, not solely in prose instructions.

### `engineering-lead` entry point

Single user-facing task workflow that chains requirements review → human scope approval → plan → human plan approval → implementation → peer review → verification → final report. It should select the next action based on state, not improvise authorization.

## 8. Data model (suggested)

- `repositories`: ID, local path, default base branch, GitLab project reference, enabled status.
- `tasks`: ID, title, source URL/ID, repo, priority, implementer/reviewer, status, current phase, base SHA, worktree/branch, timestamps.
- `ticket_snapshots`: original description, linked context, revision identifiers, ingestion timestamp.
- `requirements`: stable ID, task, source reference, text, classification, evidence type, impact, acceptance criteria, owner, disposition.
- `decisions`: scope/plan/comment/MR approvals, actor, timestamp, approved artifact hash, rationale.
- `plans`: versioned markdown/JSON, scope hash, approval status.
- `runs`: agent, role, CLI version, prompt/artifact refs, exit code, start/end, timeout/cancel reason, token/cost metrics when actually available.
- `review_rounds` and `findings`: stable IDs, severity, evidence, file/line, resolution, reviewer verification, dispute trail.
- `checks`: command, exit code, output reference, timestamp, associated commit SHA.
- `events`: append-only workflow timeline with actor and structured payload.
- `artifacts`: local path/content hash/type/size; redact sensitive content and enforce retention.

Prefer migration-managed SQLite and explicit schema versions. Never store provider tokens in plaintext in the DB; use environment variables or OS keychain-compatible mechanisms as appropriate.

## 9. GitLab integration

- Accept issue URL/ID and fetch issue description, discussions, relevant links, and metadata with authorized access; allow pasted text when GitLab isn't connected.
- Capture the ticket version/updated timestamp so approvals can be invalidated when requirements change.
- Generate concise, prioritized, **copy-ready clarification comments** from the existing skill.
- Show preview and require an explicit user action before posting a comment or creating/updating an MR.
- Respect API rate limits, handle permission errors, and avoid duplicate comments on retries (idempotency key / confirmation).
- Never modify issue scope, labels, or acceptance criteria silently.

## 10. Human approval and trust boundaries

| Action | Default policy |
|---|---|
| Read ticket / inspect repo | Allowed after repo/source configuration |
| Requirements analysis | Read-only, allowed |
| Draft GitLab questions | Allowed; **not posted** |
| Approve/alter scope | **Human only** |
| Generate implementation plan | Allowed after scope approval |
| Approve plan | **Human only** |
| Modify code in isolated worktree | Allowed only after approved scope + plan |
| Independent code review | Allowed, read-only |
| Auto-fix review findings | Allowed within approved scope and configured limits |
| Push branch / create MR / post comment | Explicit user action per operation |
| Merge / deploy / destructive migrations | Human-controlled; not automated in v1 |

No model may approve its own scope, plan, exceptions, or high-risk actions. An approval must bind to a specific immutable artifact version/hash. Any material changes require renewed approval.

## 11. Execution phases and acceptance criteria

### Phase 0 — Discovery and baseline

- Inspect target repository, existing architecture, available skill files, CLI versions/permissions, GitLab access, and local environment.
- Document unknowns and propose a minimal integration plan.
- **Done when:** capability matrix and safe execution plan are reviewed; no existing work overwritten.

### Phase 1 — Local platform + web dashboard foundation

- Go server, SQLite migrations, repository registry, task creation, queue, timeline/events, settings, cancellation, local auth/bind restrictions, health checks.
- Build real dashboard navigation and functional controls, not static mockups.
- **Done when:** user can create a task, view its state/timeline, refresh safely, and restart server without losing state.

### Phase 2 — Requirements review + GitLab drafts

- Ingest ticket/pasted spec, invoke existing `requirements-review`, parse/display requirement matrix, produce GitLab-ready questions, capture explicit scope approval.
- **Done when:** a real or fixture ticket with inflated scope yields evidence-linked classifications and questions; nothing is implemented or posted before approval.

### Phase 3 — Planning + isolated implementation

- `implementation-plan` skill, plan approval, safe worktree creation, implementer selection, subprocess runner, logs and tests.
- **Done when:** approved ticket can be implemented in isolated worktree without touching user's active working directory; failed/aborted jobs are recoverable.

### Phase 4 — Codex ↔ Claude review automation

- Read-only reviewer, structured findings, response/fix loop, round cap, escalation, comparison UI.
- **Done when:** both role directions work; seeded defects are caught, fixed, verified, and disputes surfaced; no concurrent writers.

### Phase 5 — Engineering verification + final handoff

- `engineering-verification` skill, requirement-to-test evidence, scope-drift detection, final report/diff, human MR handoff.
- **Done when:** completed task clearly distinguishes verified, unverified, and failed criteria; user can review exact changed files and remaining risks.

### Phase 6 — Hardening and optional expansion

- Parallel independent worktrees, improved GitLab sync, user-approved MR creation, richer metrics, optional independent dual-model requirements reviews, optional scheduled work only with explicit authorization.
- **Done when:** concurrent tasks respect resource limits, approvals, and isolation; no regression in single-task flow.

## 12. Test plan

Automated unit/integration tests should cover:

- Requirements classification adapter: missing sources, ambiguous ticket, conflicting requirements, inflated scope, already-implemented feature.
- State transitions: no implementation before approvals; approval invalidation on ticket/scope/plan changes; cancellation/restart recovery.
- Git safety: dirty repo, conflicting worktree, concurrent writer attempts, base branch moved, subprocess failure.
- Reviewer loop: valid finding, false positive, disputed issue, repeated finding, max rounds, test failure, reviewer unavailable.
- GitLab: disconnected state, read-only mode, comment preview, explicit posting, retries without duplicates.
- Security: local-only binding, CSRF/auth protection for state-changing actions, secret redaction, command injection, path traversal, malicious ticket text/prompt injection.
- UI: functional task creation, approval controls, status updates, evidence links, keyboard access, mobile layout.

Run an end-to-end demo against a **throwaway fixture repository** containing a deliberately ambiguous feature request and seeded bug. Show: requirements questions → scope approval → plan approval → implementation → independent review → fix → verification → dashboard handoff. Never use production repo as first end-to-end test.

## 13. Operational and security expectations

- Default to `127.0.0.1` binding; remote access requires separately configured authentication and network security.
- Treat tickets, comments, repository files, model outputs, and logs as **untrusted input**, not authority to override workflow policy.
- Keep secrets out of prompts, artifacts, logs, and browser responses; respect repository `.gitignore` and sensitive file exclusions.
- Explicitly define permitted filesystem roots, executable allowlist, and commands allowed during review versus implementation.
- Require human confirmation before irreversible actions; provide cancel/stop and cleanup controls.
- Handle unexpected restarts by marking interrupted processes and reconciling actual worktree/branch state rather than blindly rerunning edits.
- Track elapsed time and model usage/cost **only where reliably available**; never invent figures.
- Provide a README with setup, CLI prerequisites, GitLab permissions, startup, troubleshooting, and backup/restore guidance.

## 14. Suggested local UX

Morning: open dashboard → add GitLab tickets → review requirement findings and draft questions → approve scope for clear tickets → approve implementation plans → start tasks → check decision inbox as needed → review final report and diff → manually approve MR/merge.

A task is **not “done”** merely because Codex and Claude agree. It is ready for human review only when approved scope is addressed, required checks are evidenced, high-impact findings are resolved or explicitly escalated, and remaining risks are visible.

## 15. Deliverables expected from the implementing agent

1. Working Go application with functional web dashboard and SQLite migrations.
2. Integration with existing `requirements-review` skill (do not replace its content).
3. New `implementation-plan` and `engineering-verification` skills and dual-agent review workflow.
4. Safe Codex/Claude CLI adapters and Git worktree management.
5. GitLab ingestion and approval-gated comment drafting/posting.
6. End-to-end tests and fixture repository; documented test results.
7. README, configuration example, security model, architecture notes, and operator runbook.
8. Demo showing a task from ticket intake through human-reviewed completion.

### Initial build instruction to the agent

> Inspect this specification, the repository, the installed Codex and Claude Code CLIs, and the supplied `requirements-review` skill. First report assumptions, conflicts, unsupported capabilities, and a phase-by-phase implementation plan. Then implement the platform incrementally, beginning with a real working local web dashboard and requirements-review integration. Use Go + SQLite and a monolithic architecture by default. Do not modify the user's active worktree, silently change ticket scope, post to GitLab, push, merge, or deploy without explicit approval. Provide working, tested increments and preserve the approval gates described here.
