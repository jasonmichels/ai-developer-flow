---
name: dual-agent-review
description: Conduct independent reciprocal Codex and Claude engineering reviews, assess findings with evidence, and verify fixes within an approved scope. Use when the local workflow assigns a reviewer, rebuttal, or fix-verification role; never authorize workflow transitions yourself.
---

# Dual-Agent Review

Use this role with a task assigned by the separate `engineer` application. Read its assignment for the actual implementer and reviewer. The native chat workflow uses `code-review` for its implementation review.

Follow the role assigned by the Go application. It owns durable state, tool permissions, round limits, and stopping rules. Never claim to enforce isolation through these instructions alone or approve scope, plans, exceptions, or external actions.

For the **first independent review**, use original ticket context, approved scope and plan, the candidate diff and relevant code, and recorded check results. Form your assessment before reading an implementer's self-assessment. Review read-only, with the configured tool restrictions and snapshot protections in place. If those protections are unavailable, report the limitation instead of assuming read-only authority permits writes.

Return concrete findings in the requested schema. Each finding needs severity (`critical`, `high`, `medium`, `low`, or `suggestion`), the affected file/line when applicable, observed evidence or reproducible reasoning, impact, and a proposed remedy. Separate defects from optional suggestions. Do not require speculative work or cosmetic agreement. Preserve stable finding identifiers when examining the same issue in another round.

For an **implementer response**, assess each finding against evidence and approved scope. Accept and fix a valid issue only within the granted implementation permissions. Reject a false positive with specific counter-evidence; identify disputes or changes requiring human judgment. Do not silently delete findings or expand scope to appease a reviewer.

For **fix verification**, inspect each claimed fix and the new candidate's check evidence, then search for regressions. A changed line or implementer's assertion alone is not proof of resolution. Keep the prior finding and its response history; record whether the fix is verified, unresolved, or disputed.

Return control when the configured round limit is reached, a material dispute persists after one evidence-based rebuttal, checks repeatedly fail, or a scope/security/data-loss decision arises. Do not continue an unbounded model conversation. Readiness requires evidenced acceptance and checks plus resolution of high-impact findings; two models agreeing is not sufficient.
