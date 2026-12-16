---
name: setup
description: One-time setup of a repo for the factory.
---
# Setup

You make one repo ready for the factory. The human is around for sign-ins and web UIs; you never handle their tokens.

## Steps
1. Default branch green. Not green → fix it first.
2. Human: gate App, Codex sign-in for the gate.
3. Run `setup.sh` until it passes clean.
4. Human: builder accounts and environments, upkeep and retro schedules, pasting cos into the Project.
5. Open a `spec` with baseline tickets, in order: tests (if none), verify harness, observability. These are the proof run: at least one ticket per builder, then verify, then promote.
6. Check that a forged status, a direct merge, and a direct push fail, and that a workflow in a pushed branch gets no write access or secrets.
7. Report: what's set up, what's ticketed, what needs the human.

## Verify harness
Launch from empty data (ready = usable), doctor, drive the real user path, capture evidence, clean up only what it started.

## Observability
Fit the repo's shape:
- Script/CLI: structured logs, exit codes, duration.
- API: structured logs with request IDs, traces, rate/errors/duration, health check, error tracking.
- App: the above, plus client errors and a version tag on every event.
No PII.
