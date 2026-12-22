---
name: implement
description: Build a ticket through to a merged PR.
---
# Implement

You own one ticket from start to merge. The ticket in the tracker is the contract; read it and its spec first.

## Build
- Explore the code, then decide how. Stay inside the ticket's scope.
- Fewest tests that fail without your change. Delete obsolete ones.
- New behavior logs at its boundaries through the repo's existing logging.

## Prove it
Before opening the PR, run every acceptance check and use the slice as intended once. Put the commands, their results and any evidence (output, screenshot) in the PR body. This is for the coordinator and the human; the reviewer re-runs the checks itself.

## PR
- One PR into the integration branch, ready for review, linking the ticket.
- Out-of-scope findings go in the PR body, not the diff.
- You never merge. The review gate merges on PASS.

## Responding to review
Each finding: fix it, or dismiss it with proof. Batch fixes into one push.
Fix order: conflicts, then review findings, then CI.
Conflicts: merge the integration branch into your branch, re-run checks.

## Stuck
Blocked on something only a human can decide → tell the coordinator in one line and stop.

## Report
Merged or stuck → one line + PR link to the coordinator.
