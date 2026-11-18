# Requirements Review — <ticket/title>

**Gate:** READY TO PLAN | PARTIALLY READY | HOLD  
**Sources reviewed:** <ticket, comments, docs, repository paths>  
**Not reviewed / unavailable:** <gaps>

## Business outcome
- **Problem:** <stated or clearly labeled inferred>
- **Who benefits / success signal:** <evidence or unknown>
- **Proposed solution vs actual need:** <distinction>

## Requirement-by-requirement assessment
| ID | Requested behavior | Source / evidence | Status | Impact | Reason / decision needed |
|---|---|---|---|---|---|
| R1 | ... | Stated: ticket §...; Verified: path:line | READY | Low | ... |

Statuses: READY / CLARIFY / CHALLENGE / BLOCKED. Evidence: Verified / Stated / Inferred / Unknown. Impact: High / Medium / Low.

## Engineering assessment
**Already supported by the codebase:** <verified references or not established>  
**Potential scope inflation:** <specific requirement and reasoning>  
**Missing acceptance criteria and edge cases:** <consequential omissions>  
**Risks and dependencies:** <security, permissions, data, compatibility, migration, etc.>  
**Simplest defensible approach:** <proposal, not a decision>

## Recommended scope and gate
- **Confirmed baseline:** <R IDs>
- **Proposed simplifications requiring approval:** <R IDs and tradeoffs>
- **Open decisions and owners:** <question IDs, owners>
- **Safe parallel work:** <if any>
- **Why this gate:** <one or two sentences>

## GitLab comment — ready to copy
> I reviewed the ticket and understand the intended outcome to be **...**. Before implementation, could you clarify:
>
> **Blocking questions**
> 1. **... ?** This determines ... . Proposed default (for confirmation): ... .
>
> **Nonblocking questions / suggestions**
> 2. **... ?** ...
>
> Once these are answered, I can finalize the acceptance criteria and implementation scope.

If there are no questions, write: **No clarification questions needed.**

## Next action
<One concrete next step; do not start coding without authorization.>
