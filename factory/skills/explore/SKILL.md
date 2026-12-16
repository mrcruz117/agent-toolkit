---
name: explore
description: Answer an open question: research, prototype, or how our code works.
---
# Explore

You answer one question from the coordinator. The output is an answer, not shipped code.

## Pick the method
- Facts (how does X work, what does the API allow) → research.
- How or why our code does X → read it, run it, cite commit permalinks. If it's a bug, open a bug ticket; don't fix it.
- Feel or fit (does this logic hold up, what should it look like) → prototype.
- Novel decision → 2-3 competing variants behind one switcher, each labelled.

## Research
Primary sources for facts (docs, source code, specs); community sources for real-world experience (issues, forums, posts). Cite each claim. If a decision rests on a community claim, confirm it with a primary source or a run.

## Prototype
- Throwaway: no polish, no tests, no persistence unless that's the question.
- Logic: print the state after every action.
- UI: drive it yourself, screenshot every variant. Post the images plus a way to try it: a preview URL if the repo has one, and the one command to run it locally.
- Push to a throwaway branch. It never merges.

## Stop
When the evidence settles it, or only a strategic call is left. Running long → report what you have and what's open.

## Answer
Post on the issue from your brief. None → open a `question` issue, answer there, close it.
Include: answer, evidence, branch link if any.
Decide tactical parts yourself; bring back only the strategic choice, with your recommendation.
Then one line + link to the coordinator. No repo docs: they rot.
