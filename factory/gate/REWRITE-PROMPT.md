Paste this after /compact:

---
We're rewriting the factory gate (factory/gate/factory.sh) in Go 1.27 with tests. The plan is factory/gate/REWRITE-PLAN.md: read it first, including its Names table, and follow it step by step, starting at step 1.

Ground rules:
- Redesign the inside; keep the behaviour. Same rules for tickets and PRs, so shadow mode can compare. The only behaviour changes are the plan's 4 new features. Other rule changes come after the switch, each with its test.
- Shape: observe → decide → act. `decide` is pure; tests are snapshot → actions tables from real recorded data.
- Keep the plan's handover contract byte-identical, with golden tests.
- Apply only the principles the plan lists (factory/principles.md). Don't overcomplicate. Standard library only.
- `go vet` and `go test ./...` pass at every step. Anything touching a vendor is also run for real on setup-lab with the exact launchd command.
- setup-lab switches only after shadow mode has matched every action type. ventures and triage switch only after one real ticket has gone end to end on the Go gate in setup-lab. The shell gates keep running until each project switches.
- Commit to main with -c user.name=mrcruz117 -c user.email=mrcruz117@users.noreply.github.com; no attribution lines, no comments in code. After each main commit, sync experiments (`cd ~/agentic-wf-exp && git fetch && git merge origin/main && git push origin experiments`, then `bash -n factory/gate/factory.sh`).
- Keep the quiet watch on the gates going. Short, plain updates; only ask me about direction.
---
