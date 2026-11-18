# Requirements review — AI Engineering Lead

**Gate:** READY TO PLAN for the local v1 build. The user explicitly instructed implementation after receiving this handoff. This authorizes development of the platform; it does not approve the scope or plan of future jobs run by the platform, or authorize GitLab writes, pushes, merges, or deployment.

**Sources reviewed:** [implementation specification](AI_ENGINEERING_PLATFORM_SPEC.md), original `requirements-review-skill.zip` and its review template, and the original local project directory.

**Verified baseline:** The target directory was empty and had no Git metadata at discovery. The original requirements-review skill and template were present in the handoff ZIP. No existing application behavior was available to reuse. Provider capabilities and live account access are tracked separately from product requirements; unavailable credentials must not be mistaken for passing integration tests.

## Business outcome

The stated problem is the manual work of validating tickets and passing implementation and review feedback between Codex and Claude. Success is a local dashboard where an engineer can assign work, approve exact scope and plans, inspect independent review and executed checks, and decide what to merge with a complete audit trail.

The proposed Go/SQLite monolith directly supports local durability and subprocess orchestration. A SaaS service, microservice architecture, public hosting, and automated production changes are explicitly outside the initial release.

## Requirement-by-requirement assessment

Unless marked otherwise, evidence is **Stated** in the linked specification. Acceptance statements below summarize the specification; additional test details are implementation proposals.

| ID | Requested behavior | Source / evidence | Status | Impact and acceptance |
| --- | --- | --- | --- | --- |
| R1 | Accept pasted work and configured GitLab sources, retaining immutable ticket snapshots. | §§3, 8, 9 | READY | High: source revisions remain attributable and change detection invalidates dependent approval. |
| R2 | Reuse the original requirements-review skill and retain raw findings. | §2; Verified: both ZIP entries present | READY | High: canonical skill bytes remain unchanged and are shared by both providers. |
| R3 | Display evidence-linked requirements, classifications, decisions, and copy-ready questions. | §§2, 4 | READY | High: the UI distinguishes a completed analysis from approved scope. |
| R4 | Require a human scope decision bound to an immutable artifact hash. | §10 | READY | High: stale or absent approval cannot authorize planning or implementation. |
| R5 | Produce a read-only implementation plan with acceptance mapping and a separate human approval. | §§7, 10 | READY | High: implementation cannot begin on an unapproved or changed plan. |
| R6 | Use isolated task worktrees, base commit capture, clean-state checks, and one writer per worktree. | §5 | READY | High: a fixture run leaves the user's active directory untouched. |
| R7 | Probe real Codex/Claude capabilities and run bounded argv-based subprocesses. | §5 | READY | High: timeouts, cancellation, malformed output, redaction, and provider failure are visible. |
| R8 | Support both implementer/reviewer directions with independent read-only review and a bounded fix loop. | §6 | READY | High: findings retain evidence, response history, verification, and disputes; default cap is three rounds. |
| R9 | Verify the final candidate against requirements, actual checks, review findings, and scope. | §§7, 12, 14 | READY | High: verified, failed, and unverified criteria remain distinct. |
| R10 | Persist state transitions, timestamps, actors, decisions, and artifacts and recover safely after restart. | §§3, 8, 13 | READY | High: interrupted edits are reconciled, never blindly rerun. |
| R11 | Build all seven dashboard views with a decision inbox, live updates, and mobile/keyboard support. | §4 | READY | Medium: controls perform real state transitions and explain why work stopped. |
| R12 | Enforce loopback access, authentication, CSRF protection, command/path boundaries, and secrets handling. | §§5, 13 | READY | High: tests cover denied requests and untrusted task/model content. |
| R13 | Ingest GitLab context and provide explicit preview/post controls with retry deduplication. | §9 | READY | High: no comment is posted merely because it was drafted. |
| R14 | Supply implementation-plan, engineering-verification, dual-agent-review, and engineering-lead skills. | §7 | READY | Medium: prose supports the application; runtime enforcement remains in Go. |
| R15 | Exercise the workflow in a throwaway repository with ambiguous scope and a seeded defect. | §12 | READY | High: tests prove gates, isolation, review/rework, and final handoff; simulations are labeled. |
| R16 | Provide setup, architecture, security, backup/restore, and operational documentation. | §§13, 15 | READY | Medium: instructions match implemented commands and explain verification limits. |
| R17 | Connect a live GitLab host/project and account. | §9; Unknown: operator configuration | CLARIFY | Medium: required for a live integration run, not for building and fixture-testing the integration. |
| R18 | Use authenticated provider installations with adequate sandbox support. | §5; Unknown until runtime probe | CLARIFY | High: unavailable capabilities must block the affected run rather than silently weaken restrictions. |
| R19 | Add parallel worktrees, richer metrics, optional MR creation, and optional scheduling. | §11, phase 6 | CLARIFY | Medium: these are explicitly optional expansion; only capabilities actually implemented and tested may be described as delivered. |

## Engineering assessment

There is no existing application to duplicate. The specification is broad, but the core screens and workflow are explicit requirements, not candidates for silent removal. The proportional implementation is one Go process, embedded server-rendered assets and skills, one SQLite store, and a default single-task worker. Provider, Git, and GitLab seams permit deterministic tests without misrepresenting those tests as live model evidence.

The consequential risks are approval freshness, provider permissions, untrusted ticket/model text, concurrent writers, dirty repositories, stale base commits, ambiguous external-write retries, and interrupted subprocesses. Each needs runtime enforcement plus negative tests. Prompt instructions alone cannot establish read-only execution. A configured authentication token or model subscription is not itself approval to write to GitLab.

No new product architecture decision blocks the local v1 build. Live provider/GitLab access remains an operator dependency. Remote access, destructive migrations, automatic merge/deploy, and unattended scheduling are not inferred from the build instruction.

## Recommended scope and gate

- **Confirmed baseline:** R1–R16, with the defaults expressly stated in the specification: local Go monolith, SQLite, concurrency one, three review rounds, and human scope and plan gates.
- **Proposed simplifications requiring approval:** None. The implementation may use internal packages and fixture adapters without changing externally required behavior.
- **Open decisions:** R17–R18 are configuration choices for the operator or planning assistant. R19 is expansion work that must be reported separately from v1 evidence.
- **Safe parallel work:** Store/state machine, dashboard, canonical/new skills, provider adapters, GitLab client, and throwaway fixture tests can be built against explicit interfaces.
- **Why this gate:** The specification provides sufficient scope and observable acceptance criteria to implement locally; the user has explicitly requested the build. Runtime jobs still stop at their own gates.

## GitLab clarification comment — ready to copy

> I understand the intended outcome is daily engineering delegation with human scope control and independent review. No product clarification is needed to begin the local platform build.
>
> For a live integration demonstration, please confirm the GitLab host/project and which authenticated Codex and Claude installations should be selected. This determines live test access. Until configured, the proposed fallback is a throwaway local fixture using explicitly labeled simulated providers.
>
> Scheduled runs, remote access, pushes, merges, and deployment remain off unless separately requested and supported.

This is a draft only; it has not been posted.

## Implementation phases

1. **Discovery:** Record installed capabilities, preserve the supplied skill, and establish an empty-project baseline.
2. **Foundation:** Durable store and state transitions, local authentication, repository/task forms, queue, timeline, cancellation, and settings.
3. **Requirements:** Skill adapter, evidence matrix, GitLab ingestion and question drafts, source versioning, and hash-bound scope approvals.
4. **Planning and implementation:** Read-only planning, hash-bound plan approval, isolated worktrees, bounded runners, and executed checks.
5. **Reciprocal review:** Both role directions, normalized findings, response/fix verification history, limits, and escalation.
6. **Verification and handoff:** Acceptance evidence, scope drift, final diff/report, a throwaway end-to-end demonstration, and operator documentation.
7. **Optional expansion:** Add only explicitly supported and tested phase-6 features; keep limitations visible.

## Next action

Implement and verify the approved local build incrementally. Revisit the relevant runtime gate when a task's source, scope, plan, base, or material risk changes.
