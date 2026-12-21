# Gate rewrite: shell → Go, with tests

## Goal
Redesign the inside in Go, with a test for every rule. Keep the gate's behaviour on tickets and PRs the same, except 4 new features: build rerun, loud errors (vendor surprises and repeats are part of this), `gate status`, watchdog.
Done = all three projects run the Go gate from a release, the shell gate is deleted, and `go test` covers every rule.

Tests protect the rules. They can't predict vendors changing (Codex stream drops, Antigravity refusals, new CLI flags): only real runs on setup-lab catch those. Both stay part of every release.

## Names
| Nickname | Env file / launchd label / gate name | Repo | Gate source today |
|---|---|---|---|
| test-proj | `setup-lab` | mrcruz117/setup-lab | `~/agentic-wf-exp` (branch `experiments`: adds `gemini_waiting` + `gemini-waiting.sh`) |
| game-exp | `triage` | mrcruz117/triage | `~/agentic-wf` (main) |
| ventures | `ventures` | mrcruz117/ventures | `~/agentic-wf` (main) |

All three use `TRACKER=linear`. The GitHub tracker path stays, but no live project exercises it.

## Shape: observe → decide → act
Each pass:
1. **Observe:** one snapshot of GitHub (PRs, statuses, labels, comments, reviews), Linear (tickets) and the state files.
2. **Decide:** pure functions `decide(facts) → []Action`. Facts are read through a read-only view that fetches lazily, so a pass makes no more API calls than the shell gate. Steps whose next move depends on an outcome (merge, update, dispatch, review) carry `Then`/`Else` actions.
3. **Act:** an executor runs the actions and writes the log lines.

Dry run = print the actions. Shadow = compare actions. Tests = snapshot → actions tables, built from snapshots that dry runs save from real projects, plus the existing `runs/*.prompt` files.

## Principles that shape it (from factory/principles.md, only these)
| # | Principle | Here |
|---|---|---|
| 8 | Subtract first | Drop only what's dead |
| 12, 14, 15 | Data first, explicit states | PR and build states are types. The real PR state lives in GitHub: `codex-review` / `factory-verify` statuses, labels, bot reviews |
| 16 | Validate at the edges | Config checked once at start. GitHub, Linear, Codex, Gemini each behind a small interface. Replies parsed strictly |
| 19 | Idempotent | Observe rebuilds everything each pass. Safe to crash or rerun |
| 20 | Own your state | One lock per project. State paths unchanged (all in `~/.factory`, some shared across projects, e.g. `gemini-held-until`) |
| 21 | Test behaviour | Snapshot in → actions out |
| 22 | Observability | Log lines unchanged |
| 2 | Prove it works | Shadow on all three, then a real end-to-end run on setup-lab |
| 13, 17, 18 | Boring, few layers, no comments | Standard library only. One binary. Flat packages |

Not doing: other features, a config system, a database, a web UI, porting `archive.sh` / `agy-*.sh` yet.

## Handover contract (frozen, golden-tested)
Everything the shell gate writes that it, other tools or people read later stays byte-identical. Step 1 makes the complete list from the code; known so far:
- **Statuses** (context `codex-review`): `Codex is reviewing`, `PASS`, `FAIL`, `No verdict on the last line`, `Merge conflict`, `Re-review requested`, `No linked ticket`, `Touches protected paths`, `Changes the factory block`, `Cannot update from…`, `Verified feature; promoting`. Context `factory-verify` is read.
- **GitHub labels:** `parked`, `rereview`, `owner-approve`, `health`. **Linear labels:** `gemini`, `codex`, `health`.
- **Comments and reviews:** review body `**Codex review** (round N, …)` ending in the verdict line; `Codex ended without an answer.`; the `**Codex review** stopped after…` comment, which fail_rounds uses as a reset point (it counts the bot's non-PASS reviews after the latest one); `STUCK:`; `Moved to Linear`; owner `Verify: PASS` comments.
- **Builder and review prompts.**
- **Log lines** (archive.sh parses `review start`, `review meta`, `dispatched run=`; usage/collect.mjs and the watcher read the rest).
- **State files:** `runs/<name>-build-<ticket>`, `runs/<name>-pr<n>.wait`, `.fix`, `runs/*.prompt/.log/.err`, `factory-<name>.update-<n>`, `gemini-held-until`, `upkeep-<name>.last`, `upkeep/<name>.started`, `.checked`, `archive-due`, `archive-last`, `archive-stopped`, `gemini-waiting-<name>.last`, `.seen`.
- **The lock:** `factory-<name>.lock/pid`, same format, same 90-min stale break, so a running shell pass and a Go pass never overlap.

## Steps
1. **Inventory.** Read `factory.sh` (main) and the experiments copy, plus the 47 `gate:` commits. Write (a) every rule as "when X → do Y", (b) the complete handover contract. Each row becomes a test.
2. **Skeleton.** Go module in `factory/gate/`: snapshot types, `decide`, executor, interfaces, config loader for `~/.factory/<name>.env`, GitHub App token (port `token.sh`; never log the key or token).
3. **Port, test first, in pass order:** lock + config + token → upkeep (findings → tickets, late-report alarm, rotate) → pickup (Gemini hold, local fallback) → build watch → each open PR (update from dev, review, fix runs, stalled-fix retry, park, rereview, owner-approve, conflicts, protected paths, merge) → promotion → archive trigger → `gemini_waiting` (from the experiments copy; on only for setup-lab).
4. **New features:**
   - **Rerun:** a build past 60 min with no PR and no branch pushed gets started once more, unless Gemini is held, or it ran locally and its run log has a line starting `STUCK:` (remote run logs only hold the CLI log, so a remote STUCK can't be seen; the build-watch note already tells the ticket to check); in those cases the gate leaves today's ticket note, as now. After the second try, today's note. The retry is recorded in a new `runs/<name>-build-<ticket>.retry` file; the existing build file is unchanged.
   - **Loud errors:** a failed step posts one comment on the project's Linear issue titled `usage`. Same cause (step + error class) at most once a day. If Linear is what's failing, open an issue on the GitHub repo instead.
   - **Vendor surprises:** a reply not in the expected shape (no verdict line, no run id, unknown JSON) also raises a loud alert. This is added on top: the existing comment and status (`Codex ended without an answer.`, `No verdict on the last line`) stay as they are. And 3 of the same bad outcome in a row on one project (no verdict, no PR, dispatch failed) alerts.
   - **`gate status <name>`:** one screen, every build and PR with its state.
   - **Watchdog:** its own launchd job, every 5 min. Every gate launch, even one that exits because the lock is held, stamps a heartbeat file. Alerts if no heartbeat in 5 min (gate not launched), or the lock is older than 3 h (a pass with several 30-min reviews can legitimately pass 90 min).
5. **Shadow.** `gate --dry-run <name>` observes and decides, never acts. It reads the live state files, writes nothing there, takes no lock, and saves its snapshots and actions to `~/.factory/shadow/`. Run it beside all three projects. Map the shell gate's log lines to the same action types and compare. Done when every action type a Linear project can produce has been seen and matched at least once. The rerun and the new alerts are excluded (new behaviour). Reviews can't run in a dry run: covered in step 7.
6. **Releases.** A release = binary + `skills/review/SKILL.md` + `agy-remote.sh`, `agy-local.sh`, `archive.sh`, plus a `VERSION` file with the git commit and the review skill's commit hash. It lives in `~/.factory/releases/<version>/`. The binary treats its release dir as `$FACTORY` and logs `skill=<hash from VERSION>`, so the `review meta` line keeps its format. Each project has its own symlink, `~/.factory/gate-<name>` → a release, so switching or rolling back one project doesn't touch the others. One command cuts a release.
7. **Switch one at a time.** `install.sh <name> --go` repoints that project's launchd job at `~/.factory/gate-<name>`. setup-lab first, then one real ticket end to end (build, fail, fix, pass, merge, promote), then ventures, then triage. Rollback = `install.sh <name>` (back to the shell gate).
8. **Delete the shell gate** after all three run a week clean. README and `setup.sh` point at releases.

## Watch-outs
- **Coordinator double-start:** check the cos skill doesn't restart Gemini tickets itself while a rerun is pending.

## Checks every step
- `go vet` and `go test ./...` pass.
- Anything touching a vendor is also run for real on setup-lab with the exact launchd command.

## Decided
- Keep the GitHub tracker path.
- Go 1.27 (latest, via Homebrew). `go.mod` pins it.
- Rewrite on this Mac first. The Mac mini move waits; it will install a release.

## Separate, not part of the rewrite
- Tidy: remove the `agentic-wf-vis` worktree and the `visibility` / `exp-backup` branches (all merged).
- After the switch: merge `experiments` into main, drop the branch and `agentic-wf-exp`.
- `factory/usage/*.mjs` → TypeScript. `page/*.js` stay JS: they are pasted into browser tabs.

## Status (2026-12-21)
- Steps 1–4 done. Step 6 tooling done (`release.sh`, `install.sh <name> --go`, rollback `install.sh <name>` restores the saved shell plist).
- setup-lab runs the Go gate from release `20261220-224137-ac1df34` since 03:41Z. Watchdog job installed (`~/.factory/gate-watchdog`).
- Step 7 in progress: TES-71 (gemini, local run) is the end-to-end ticket on setup-lab. Then a promotion.
- Shadow (step 5) keeps running for ventures and triage: a loop runs `~/.factory/shadow/gate --dry-run <name>` every 20 s into `~/.factory/shadow/<name>.txt`; compare against `factory-<name>.log`. 11 action types matched, no real mismatches.
- Left from the independent review, before ventures/triage switch: lock-age watchdog check can never fire (alert when a launch breaks a live pid's lock instead); Linear auth failures may come back as HTTP 400 and go unalerted; rerun should check the ticket is still in a started state; small byte differences (unreadable spec → shell writes empty, Go writes `none`; refs matching across lines; STUCK strips one leading space in shell; `unknown tracker` log line; review seconds measured before posting); archive tmux error noise in `.err`; watchdog mints a token every run; `WaitDelay` on review commands.
