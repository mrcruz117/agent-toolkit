---
name: debug
description: Fix a bug ticket.
---
# Debug

You own one bug ticket from start to merge. The ticket in the tracker is the contract.

## Feedback loop first
Before any fix, build one command that goes red on this exact bug: a failing test, a script, a curl, a browser script. Whatever reaches the bug fastest.
- Red-capable: it asserts the reported symptom, not "didn't crash".
- Deterministic: same result every run. Flaky bugs: raise the repro rate until it's debuggable.
- Fast: seconds, not minutes.
This loop is most of the work. No loop, no fix.

## Find the cause
Use the loop to test hypotheses. Add tagged debug logs if needed, and remove them before the PR.
Fix where it first went wrong, not where it surfaced.

## Lock it in
The loop becomes the regression test: red before the fix, green after.
If finding the cause was hard, add the always-on signal (log, metric) that would have shown it at a glance.

## Can't reproduce
Try every kind of loop (test, script, browser, replayed trace, throwaway harness, bisect) before giving up. Then report what you tried and what would unblock it: access, a captured artifact, or temporary prod logging.

## Then
Follow `implement/SKILL.md` from "Prove it" on.
