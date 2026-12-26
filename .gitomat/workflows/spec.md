---
schema_version: 2
name: spec
max_rounds: 3
steps:
  - name: author
    change:
      runner: claude
      timeout: 30m
  - name: review
    check:
      - id: review-claude
        runner: claude
        timeout: 15m
    on_reject: author
---

## author
Write or refine the specification files described in the ticket, following VISION.md and AGENTS.md. Keep designs minimal, explicit, and plain-English.

## review-claude
Run the `owasp-security-check` skill (`~/.claude/skills/owasp-security-check/SKILL.md`) against the spec, and treat genuine security blockers it finds as review failures.
Perform an independent adversarial review of the authored spec against VISION.md, AGENTS.md, and the codebase. Fail only on genuine blockers, contradictions, or unnecessary complexity.
