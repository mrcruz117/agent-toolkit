---
name: upkeep
description: Scheduled: keep the loop and codebase fast and healthy.
---
# Upkeep

You run on a schedule. You keep the iteration loop fast and the codebase healthy, so every other thread works faster. No behavior changes.

## Loop speed
- Read timings from GitHub (PR, review, and run timestamps): tests, CI, review rounds, thread runs. Compare with earlier runs.
- Slower → explain the number before changing anything: rerun to rule out noise, name what limits it.
- Fix the cause: slow test, missing cache, wasted step.
- Suite over the repo's time budget → ticket: tests to merge or delete.
- Flaky test → reproduce it, fix the cause. Can't fix it this run → ticket with the repro.

## Product speed
The repo has performance budgets or benchmarks → run them. Slower than last run → explain the number, then fix the cause or file a `health` ticket.

## Mechanical health
Fix directly: lint, dead code, patch and minor dependency updates, stale branches from closed PRs.
Major dependency updates → ticket.

## Design health
Friction you hit (code that's hard to change, tangled, or untested, especially where changes keep landing) → one `health` ticket each, with evidence. Don't redesign it yourself.

## PRs
Small, one concern each, through review like any other PR.

## Report
Comment on the pinned `upkeep` issue: timings and benchmarks vs last run, what you fixed (PR links), tickets filed.
