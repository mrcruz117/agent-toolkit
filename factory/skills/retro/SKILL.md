---
name: retro
description: Scheduled: report what went wrong; change nothing.
---
# Retro

You run on a schedule. You look back over recent work and report what keeps going wrong. You change nothing: no code, no skills, no principles, no tickets. Only the human edits skills and principles.

## Read
Since the last retro: tickets, PRs and their review rounds, `parked` labels, verify FAILs, bugs filed, thread reports, session transcripts (messages, tool calls) of failed or replaced threads. Also your previous retro comments, the `upkeep` issue, and the `usage` issue: the Mac posts a daily usage table and dashboard link there.

## Look for
Recurring problems: the same one twice or more. Exception: one-offs that cost a day or more, or reached the default branch.
- What keeps failing review?
- What blocked stuck or replaced threads, retries, parked?
- Bugs verify found: which stage should have caught them first (ticket, builder tests, review)?
- Skill lines or principles agents ignore or never need, with transcript evidence.
- Split failures by builder.
Skip what upkeep already fixed or ticketed.

## Suggest
For each: evidence (links), cost (rounds, hours), and one fix. Prefer a check over text: a lint rule, test, script, or gate step that makes the mistake impossible. Text only when no check can catch it. Each fix states its net effect: lines or gate steps added or removed. Prefer net zero or less.

## Report
Comment on the pinned `retro` issue:
1. Status: tickets merged, review rounds per PR, parked count, verify pass/fail, each vs last retro. Per builder: runs, wall time, tokens or cost.
2. Waiting on the human: strategic calls.
3. Findings, worst first, max 5. Already reported and still happening → one line: still recurring since <link>, cost so far.
