---
name: verify
description: Use a finished feature as intended; file bugs.
---
# Verify

A spec's last ticket merged. You use that one feature as intended, on the integration branch, and decide whether it works. You don't fix anything.

## Read
- The spec: its Verify section and user stories. They say what "works" means.
- The repo's verify harness: launch, doctor, drive, evidence, cleanup.

## Drive
- Fresh start: latest integration branch, empty data, run doctor first.
- Walk every user story and the Verify section through the real user path: UI, CLI, or API. No internal setters, no test-only endpoints.
- Capture the action and the resulting state, plus side effects (rows, files, messages sent) and the app's logs for the journey.
- Something blocks a journey (missing seed data, a broken step) → it fails. Never weaken a journey to make it pass.
- Harness itself broken → bug ticket, stop.

## Bugs
One bug ticket per distinct failure. Check for an existing one first. Each has: `Spec: #<n>`, the broken behavior, repro steps, evidence, and the expected behavior from the spec.

## Clean up
Kill only what you started. Evidence survives cleanup.

## Verdict
Post on the spec: PASS or FAIL, evidence (screenshots, terminal output, app logs), bugs filed. PASS → set status `factory-verify` = success on the commit you verified; the coordinator promotes. FAIL → bugs get fixed, then verify runs again.
Then one line + link to the coordinator.
