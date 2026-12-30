---
schema_version: 2
name: visual
max_rounds: 3
steps:
  - name: implement
    change: {runner: claude, timeout: 30m}
  - name: test
    check:
      - id: go-test
        run: ["go", "test", "./..."]
        timeout: 10m
      - id: go-vet
        run: ["go", "vet", "./..."]
        timeout: 5m
      - id: gofmt
        run: ["sh", "-c", "out=$(gofmt -l .); test -z \"$out\" || { echo \"$out\"; exit 1; }"]
        timeout: 2m
    on_reject: implement
  - name: screenshot
    check:
      - id: screenshot
        run: ["./tools/screenshot.sh"]
        timeout: 5m
    on_reject: implement
  - name: visual_review
    check:
      - runner: claude
        timeout: 15m
    on_reject: implement
  - name: review
    check:
      - runner: codex
        timeout: 15m
    on_reject: implement
---

## implement
Implement the ticket cleanly, follow VISION.md, AGENTS.md and specs/001-v1/spec.md, and add or update tests. Build only what the ticket asks for.
The status page must stay previewable: `tools/screenshot.sh` builds `jss`, runs it on a temporary database with seeded example data, and takes 390x844 phone screenshots of the status page in light and dark mode.

## visual_review
Look at the screenshots. The `screenshot` step saved 390x844 phone screenshots of the status page, light and dark. Your own GM_ARTIFACTS_DIR (see Run Context) is a folder inside the run's artifacts directory, so the screenshots are one directory above it, named `status-light-screenshot-r<round>-a<attempt>.png` and `status-dark-screenshot-r<round>-a<attempt>.png`. Find them with the Glob tool, for example pattern `status-*-screenshot-*.png` in that parent directory, or pattern `screenshot-*/status-*.png` if the parent shows nothing. Open every match with the Read tool, which shows you the image. Judge the newest round.
Compare them with the approved mockup in `specs/001-v1/status-mockup/`: `single-light-top.png` and `single-dark-top.png` (top of the page), `single-light.png` and `single-dark.png` (full page), `lamp-states.png` (the J lamp states), and `index.html` with `style.css`. The screenshots show only the top 844 pixels; judge the sections below from the template and CSS against the full-page mockups.
Fail if there is no screenshot, or if a screenshot shows a broken screen: a blank or empty page, an error message, broken styling, overlapping or cut-off elements, unreadable text, or a layout that plainly does not fit a phone screen. Also fail if the page plainly does not match the mockup or specs/001-v1/spec.md section 8, for example a missing or wrong header row, J lamp, section order, or dark mode. The seeded example data differs from the mockup's data, so compare layout and styling, not the exact values. Do not fail on taste.
Review only what is visible; the `review` step reviews the code.

## review
Run the `owasp-security-check` skill (`~/.claude/skills/owasp-security-check/SKILL.md`) against the diff, and treat genuine security blockers it finds as review failures.
Review the diff against the ticket, specs/001-v1/spec.md and AGENTS.md.
The `test`, `screenshot` and `visual_review` steps have already run and passed; do not re-run the test suite.
Fail only on genuine blockers: spec or contract violations, broken behavior, security issues, or missing tests for new logic. Do not fail on style nits or optional refactors.
