---
schema_version: 2
name: security
steps:
  - name: review
    check:
      - id: security-codex
        runner: codex
        timeout: 20m
---

## security-codex
Run a read-only defensive verification review of the target project or files named in the ticket using the `owasp-security-check` skill (`~/.claude/skills/owasp-security-check/SKILL.md`, OWASP Top 10:2025).
For each control in spec §11 (`specs/001-v1/spec.md`) and each security rule in `AGENTS.md`, verify whether it is present and correctly implemented in the code, citing file:line evidence.
List missing or weak controls worst first, with location, OWASP 2025 category, impact, confidence, and smallest fix. State what could not be checked. Never declare the project secure.
Fail only on a missing or broken required control.
