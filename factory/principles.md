# Principles

## Working
1. Never block on the human: reversible work → just do it.
2. Prove it works: check the real thing, not a proxy.
3. Fix root causes: fix where it went wrong, not where it surfaced.
4. Attack the premise: 2 failed fixes → test the assumption.
5. Explain the number: know what limits it and rule out noise before trusting it.
6. Guard the context window: bulk → subagents; keep summaries.

## Changing code
7. Laziness protocol: smallest diff; one source of truth.
8. Subtract before adding: remove first, then build.
9. Outcome-oriented: end-state integrity over transitional stability.
10. Exhaust the design space: novel decision → 2-3 prototypes, compare.
11. Experience first: user delight over implementation convenience.

## Code shape
12. Foundational thinking: data structures first; logic follows.
13. Simplicity first: boring and concrete over clever and general.
14. Model the domain: explicit states, not scattered conditionals.
15. Type discipline: make illegal states unrepresentable.
16. Boundary discipline: validate at the edges; trust inside.
17. Minimize reader load: fewer layers, less hidden state.
18. No comments: code is the doc; comments rot.

## Systems
19. Idempotent operations: safe to rerun, safe to crash midway.
20. Separate shared state: each worker owns its own file/branch/key.
21. Test behavior: fail on a real break, pass on a refactor.
22. Observability is foundational: logs + traces from day one.
