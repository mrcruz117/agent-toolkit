# Gate inventory (step 1)

Source: `factory.sh` at a508c6b (main) plus `gemini_waiting` from `experiments`. Every row is a test.
`T` = ticket ref, `N` = PR number, `S` = head sha, `s7` = first 7 of S, `I` = INTEGRATION, `D` = DEFAULT, `BOT` = `$APP_SLUG[bot]`, `OWNER` = repo owner login, `LIM` = BUILDER_TIMEOUT (3600).

## Config
- Env file `~/.factory/<name>.env`: `KEY=value` lines, values may be quoted. Required: REPO, INTEGRATION, DEFAULT, APP_ID, CODEX_ENV, APP_SLUG. LINEAR_API_KEY required when TRACKER=linear.
- Defaults: MAX_ROUNDS 3, CODEX `codex`, REVIEW_TIMEOUT 1800, REVIEW_RETRY_TIMEOUT 1800 (the limit after a review was cut off; cut off again: parked with a comment, not counted as a failed round), REVIEWS_AT_ONCE 1 (above 1: that many Codex reviews run side by side, everything else stays one at a time, and a PR behind `I` is updated and reviewed again instead of merged), STALE_PENDING 3600, ERROR_RETRY 600, TRACKER github, BUILDER_TIMEOUT 3600, GEMINI_LOCAL_MAX 2, TMUX_BIN `/opt/homebrew/bin/tmux`, GEMINI_MODEL `gemini-4-neon-high`, UPKEEP_REPORT_WAIT 14400, GEMINI_WATCH_EVERY 600, CATCH_UP off (`1`: row 46a; needs CHECK), ONE_REVIEW off (`1`: row 46b; needs CHECK), KEEP off (row 46c; needs KEEP_KEY).
- Unknown TRACKER → log `unknown tracker X`, exit 1.
- PROTECTED `^(\.claude/skills/|\.agents/skills/)`, WORKFLOWS `^\.github/workflows/`.
- Ticket ref regex: github `#[0-9]+`, linear `[A-Z][A-Z0-9]*-[0-9]+`. `ref_after(P, text)` = first match of `P\s*REF` (case-insensitive), upper-cased.

## Pass order
lock → token → upkeep_to_linear → upkeep_report_check → pickup → build_watch → each open PR → archive_sessions → gemini_waiting (experiments).

## Rules

### Lock and token
1. Lock dir exists, its pid alive, and dir younger than 90 min → exit 0 silently. A pass renews the dir's time, and `pass-done-<name>`, whenever it is done with a PR.
2. Lock dir exists and (pid file empty/dead, or dir older than 90 min) → log `stale lock removed (pid P|unknown)`, take it.
3. Holding the lock → write own pid to `lock/pid`; remove both on exit.
4. Token older than 3000 s → mint a new one (JWT RS256, iat now-60, exp now+540, iss APP_ID → installation of REPO → access token). Fails → log `token refresh failed`; at start exit 1, per PR stop the PR loop.
5. Token refresh happens before each PR and after each review.

### Upkeep (linear tracker with LINEAR_TEAM only)
6. GitHub open issues titled `upkeep` (first = the upkeep issue) or labelled `health` (each = a health issue); new comments on the upkeep issue = id > `upkeep-<name>.last`.
7. None of either → nothing.
8. Linear team lookup fails → log `upkeep: no Linear team K`.
9. Health issue already has a `Moved to Linear` comment → close it (completed); close fails → log `upkeep: #N close failed`.
10. Otherwise → Linear issue in team (title same, description `body\n\nFrom GitHub: url`, health label if team has one); comment `Moved to Linear: [ID](url)`; close; log `upkeep: #N moved to ID`. Failures: `upkeep: #N Linear create failed` (skip), `upkeep: #N link comment failed` (continue), `upkeep: #N moved to ID but close failed`.
11. New upkeep comments but no Linear issue titled `upkeep` → log `upkeep: no Linear issue titled upkeep`.
12. Each new upkeep comment → Linear comment on it `body\n\nFrom GitHub: url`; write id to `upkeep-<name>.last`; log `upkeep: comment ID copied`. Failure → log `upkeep: comment ID Linear copy failed`, stop.
13. After copying ≥1 comment → rotate: new GitHub issue `upkeep`, body `Upkeep report for the next run goes here as one comment. Previous run: <old url>`; unpin old, pin new; close old; log `upkeep: #N closed, fresh issue opened`. Failures: `upkeep: new issue failed`, `upkeep: pin swap failed`, `upkeep: #N close failed`.
14. `upkeep/<name>.started` = t, `.checked` ≠ t, now − t > UPKEEP_REPORT_WAIT → count comments on the Linear `upkeep` issue after t. 0 → Linear issue `upkeep: no report from the ISO run` (health label), description fixed text; log `upkeep: no report from the ISO run, alert filed`. Then write t to `.checked`. Query fails → log `upkeep: report check failed` (no `.checked`). Create fails → log `upkeep: missing-report alert failed` (no `.checked`).

### Pickup (linear + LINEAR_TEAM)
15. First 20 Linear issues in team, state type `unstarted`, label gemini or codex. Builder = first of those labels.
16. Description `Blocked by:` line names refs; any not completed/canceled → skip.
17. Gemini and held (cloud held and local not free) → skip.
18. Move to the team's first `started` state (by position). Fails → log `T: cannot move to started`, skip.
19. Dispatch build with task `Task: build this ticket. Branch V/t from origin/I, push it, and open one PR into I.` (t lower-case).
20. Dispatched → write `<now> <id>` to `runs/<name>-build-T`; Linear comment `The gate started a V build, run ID.`
21. Failed and gemini now held → move back to its previous state (fail → log `T: cannot move back to ready`); comment `Gemini's daily cloud machine time is used up. This stays in the queue; the gate starts it after the reset at midnight Pacific.`
22. Failed otherwise → comment `The gate could not start a V build: <last line of newest .err, ≤300 chars> Move this back to the ready state to retry.`
23. Comment fails → log `T: comment failed`.

### Dispatch
24. Prompt written to `runs/<name>-T-V-YYYYmmdd-HHMMSS.prompt`; empty → log `T WHAT: no prompt (ticket unreadable)`, fail.
25. Codex: `codex exec --skip-git-repo-check --cloud --env CODEX_ENV --json -` without GH_TOKEN; wait ≤60 s for `"turn.started"` in `.log`, then kill; id = first `thread.started` thread_id.
26. Gemini: cloud not held → `agy-remote.sh REPO prompt log` (GEMINI_MODEL, no GH_TOKEN). No id and `.err` has `resource_exhausted` → hold (`gemini-held-until` = next 00:05 America/Los_Angeles; log `gemini: daily cloud time used up; holding Gemini work until HH:MM TZ`). No id, held, local free → `agy-local.sh`.
27. Local free = GEMINI_LOCAL=1 and tmux `-L factory-local ls` lines < GEMINI_LOCAL_MAX.
28. No id → log `T WHAT: V dispatch failed, see <err path>`. Id → log `T WHAT: V dispatched run=ID log=<file>` (the run file name without `.log`; archive.sh uses it as the remote session title).

### Build watch
29. Each `runs/<name>-build-T` older than LIM: any PR (state all, first 100, unpaginated) whose head ref ends `/t` → delete the file.
30. Otherwise Linear comment `The gate build run ID opened no PR within 60 minutes. It may have stopped with STUCK; check the run in Antigravity. Move this back to the ready state to retry.`; success → log `T build: no PR after 60m, ticket told`, delete file; failure → keep file (retry next pass).

### Each open PR (non-draft, not labelled parked)
30a. Label `hold-tests` on any open PR, draft or parked too → no CHECK starts in this repository, so nothing merges that still needs one; reviews go on, and a CHECK that is running finishes. Read from GitHub before each CHECK. It ends when the label is off, or 60 minutes after it was last added (the time is GitHub's); then the gate takes the label off, log `#N label hold-tests removed: it was on for 60 minutes`. If the label can't be read, nothing is held; if it can't be taken off, it holds nothing any more. Held PRs keep their status, stamp and `fixed`, and are tested afterwards. Log `merge tests held by #N until HH:MM UTC`, once per pass. A pass with only held PRs left ends, so reviews are not kept waiting.
31. Label `rereview` → delete it (fail → skip PR); status error `Re-review requested`; log `#N re-review requested`. A review that was cut off is asked for its late answer first, as after ERROR_RETRY.
32. Base I → feature rules; base D → promotion rules; else nothing.

### Feature (base I). St = latest `codex-review` status by BOT
33. St success → land (no ask). With CATCH_UP=1 landing merges only what CHECK passed here (St `PASS: tests…`); after a review PASS alone, CHECK runs first as in 46a, with PASS on S itself. Could not run → status error, tried again after ERROR_RETRY without a new review.
34. St failure `FAIL` → park if spent (stop); else stalled-fix check.
35. St failure other desc (`Touches protected paths`, `Changes the factory block`) → stalled-fix check.
36. St error `Merge conflict` → stalled-fix check.
37. St error `Re-review requested` → log `#N retry after error`, review path.
38. St error `No linked ticket` → still no ticket → nothing; ticket now → log `#N retry after error`, review path.
39. St error other (`No verdict on the last line`, `Cannot update from I; see the gate log`) → after ERROR_RETRY: log `#N retry after error`, review path.
40. St pending → after STALE_PENDING: log `#N stale pending`, review path.
41. No status → review path.

Review path:
42. Files touch PROTECTED → status failure `Touches protected paths`; comment `**Codex review** skipped: this PR touches skills. Only the owner changes those, through setup.sh.`; log `#N protected paths`.
43. AGENTS.md or CLAUDE.md factory block (`<!-- factory:start -->`…`<!-- factory:end -->`) differs between merge base and S → status failure `Changes the factory block`; comment `**Codex review** skipped: this PR changes the factory block in F. Only setup.sh changes the factory block.`; log `#N factory block changed`.
44. No ticket (ref after `closes|fixes|resolves|ticket:` that the tracker can read; every ref on further `Ticket:` lines or listed after it must be readable too, and all of them with their specs go to the reviewer) → if desc already `No linked ticket` nothing; else status error `No linked ticket`; comment ``**Codex review** skipped: no linked ticket. Add `Ticket: <issue>` to the PR body.``; log `#N no ticket`.
45. Behind I → update-branch (expected_head_sha S): ok → clear `factory-<name>.update-N`, log `#N updated from I (was K behind)`; conflict text or mergeable false → clear, conflict; else count per sha in `.update-N`, log `#N update from I failed (k): <err one line>`, at k≥3 status error `Cannot update from I; see the gate log`. Stop.
46. Up to date → clear `.update-N`; park if spent (stop); review round = fail_rounds+1.
46a. With CATCH_UP=1, and unless a re-review was requested: follow first parents from S while each commit is a two-parent merge. The first commit (S included) whose newest BOT success or failure is a `PASS…` success → catch-up; a failure, a requested re-review, a non-merge commit or an unreadable status → full review. Pending and no-answer statuses are skipped, they are not verdicts.
    Catch-up: status pending `Running the tests after a merge from I`; fetch I and S into the kept local copy `catchup/<name>.git` (at most 5 min, 20 for the first time; safe to delete, it is made again; git tidies the copy before the clone, never beside it), clone that into `catchup/<name>-prN` (deleted afterwards); every merge since the pass must bring in a commit that is on I, and its tree must equal `git merge-tree` of its parents without conflicts (if git itself fails, the run is tried again and `fixed` stays); then run CHECK with an empty HOME and no keys, one at a time, output in `runs/<name>-prN-s7.tests`.
    Tests pass → status success `PASS: tests only, after a clean merge from I on p7`; land (ask), so a PR behind I again is updated and caught up again. Tests fail → PR review `**Codex review** (round R, tests only, commit `s7`)…VERDICT: FAIL`, status failure `FAIL`, redispatch as row 57. Any other end (hand-made merge, clone failed, tests over 15 min) → log `#N catch-up end s7 Ks needs a review: WHY`, full review.
46b. With ONE_REVIEW=1 a PR gets one completed review (a BOT review ending `VERDICT: PASS` or `FAIL`; no answer, skipped or a conflict is not one). Afterwards row 46a still applies to clean merges after a PASS. A valid label `fixed` goes before that, so a passed PR whose merge from I was solved by hand can still land. Anything else waits with status error `Reviewed once; fix it, then add the label fixed` (a FAIL status stays); `rereview` does not buy a second review; nothing is parked for failed rounds.
    Label `fixed`: must be newer than the last verdict, and no push by anyone but BOT may be as new or newer (repo activity log). Otherwise the label is removed with a comment. Then rows 42-45, and CHECK runs as in 46a on the PR combined with I; every commit since the label must be a clean merge from I. Pass → recheck the label, status success `PASS: tests only, labelled fixed on l7`, land. Fail, or over 15 min → PR review as in 46a, label removed. Could not run → status error, tried again after ERROR_RETRY. Order: bumped, `fixed`, `next`, the rest; an updated `fixed` PR is tested in the same pass.
46c. KEEP names folders (space-separated, relative) that CHECK takes over from the last CHECK that passed, for example converted pictures. KEEP_KEY is a shell command, run in the clone, that prints one line for each thing the kept files depend on and their own checksums don't cover, such as the version of the tool and the settings it reads. The kept files are used only if every line from when they were made is still there, so a changed or deleted setting starts from empty and a new one doesn't. The tool itself must notice changed sources.
    Kept in `catchup/<name>-kept` (`files/`, `key`, `since`; safe to delete). Copied into the clone before CHECK, as a clone where the disk can (`cp -c`). After a pass the clone's folders replace them (built beside, then renamed); a failed, hung or unstarted CHECK changes nothing. Seven days after the last start from empty they are no longer used. Start from empty, with a log line `#N tests start from empty: WHY`: nothing kept, too old, a KEEP_KEY line gone, a folder missing or not copied. Refused with `#N KEEP refused P: WHY`: a path that is absolute, leaves the repository, or that git tracks or doesn't ignore.

fail_rounds:
47. Since = latest PR comment starting `**Codex review** stopped after` (none → all). Count BOT reviews after since, body starts `**Codex review**`, trimmed body not ending `VERDICT: PASS` nor `Codex ended without an answer.`.

Park if spent:
48. fail_rounds ≥ MAX_ROUNDS → add label parked; comment `**Codex review** stopped after R failed rounds. Labelled parked. Stop working on this PR and report to the coordinator, who resolves it and removes the label.`; log `#N parked after R`.

Review:
49. Status pending `Codex is reviewing`; log `#N review start round R s7 ticket T`.
50. Run `codex exec --skip-git-repo-check --cloud --env CODEX_ENV --json -` (no GH_TOKEN, timeout REVIEW_TIMEOUT). Id = first thread.started; answer = last item.completed final_answer.
51. No answer but id → recover: `codex exec resume --skip-git-repo-check --cloud --json ID -` with the fixed re-ask text; retry every 30 s while err says `already has an active turn`, until REVIEW_TIMEOUT since start.
52. Still none → answer `Codex ended without an answer.`
53. Refresh token (fail → stop).
54. Verdict = last non-blank line. Post PR review COMMENT `**Codex review** (round R, [session](https://chatgpt.com/local/ID), commit `s7`)\n\nANSWER`.
55. Log `#N review end s7 Ks VERDICT|no verdict` and `#N review meta s7 thread=ID skill=<hash of skills/review/SKILL.md>[+dirty]`.
56. `VERDICT: PASS` → status success `PASS`; land (ask).
57. `VERDICT: FAIL` → status failure `FAIL`; round < MAX_ROUNDS → redispatch with task `It failed review round R. Fix each finding, or dismiss it with proof in a PR comment. The review:\nANSWER`.
58. Else → status error `No verdict on the last line`.

Land:
59. Files touch WORKFLOWS and OWNER's latest non-COMMENTED review on S isn't APPROVED → without ask: nothing. With ask: create label owner-approve if missing (desc `Workflow change: owner approves before merge`), add it, comment `**Codex review** passed. Workflow changes need the owner's approval: @OWNER, approve this PR to merge it.`, log `#N awaiting owner approval`.
60. Else squash-merge at S → log `#N merged (squash) s7`, touch `archive-due`, then, if the head branch is in the same repo and not I/D: point every open PR based on it at I (log `#M now based on I (was BRANCH)`) and delete it. If listing or moving any fails, keep it and log `#N branch BRANCH kept: moving the PRs based on it failed`.
61. Merge fails → log `#N merge failed s7`; mergeable false → conflict.

Conflict:
62. Status error `Merge conflict`; comment ``**Codex review** waiting: this branch conflicts with `I`. Merge `I` into it, resolve the conflicts, and push.``; log `#N merge conflict with I`; redispatch `It conflicts with I. Merge origin/I into it, resolve the conflicts, and re-run the checks.`

Stalled fix (stamp = status time):
63. Head not `gemini/*` or `codex/*`, or no ticket/builder → nothing.
64. Gemini and held → nothing.
65. PR comment since stamp starting (after spaces) `STUCK:` → label parked; comment `**Codex review** stopped: the V builder says only a human can unblock it (URL). Labelled parked for the coordinator.`; log `#N parked: V builder stuck`; delete `.wait`.
66. Status younger than LIM, or fail_rounds ≥ MAX_ROUNDS → nothing.
67. `.wait` sha ≠ S → write `S now`; log `#N V fix run did not push in time, re-dispatching`; redispatch `The previous fix run did not push within the time limit. If the branch conflicts with I, merge origin/I and resolve it. Fix each finding in the latest Codex review. Avoid commands that wait on stdin; give long checks a timeout.`
68. `.wait` sha = S and older than LIM → label parked; comment `**Codex review** stopped: the V fix run did not push within 60 minutes, twice. Labelled parked for the coordinator.`; log `#N parked: V fix run never pushed`; delete `.wait`.

Redispatch:
69. No ticket/builder → nothing. Gemini held → log `#N gemini fix waits for the daily cloud time reset`.
70. `.fix` = S and younger than LIM → log `#N V fix run already started on s7; not starting another`.
71. Else dispatch with task `Task: PR #N on branch H. TASK Push to H; do not open a new PR.`; success → write `S now` to `runs/<name>-prN.fix`.

### Promotion (base D)
72. Head ≠ I → nothing.
73. `factory-verify` status success, or the spec's owner comments (first 5 lines of each) have a line matching `^(#+ +|\*\*)?Verify: PASS` with s7 (spec = ref after `(spec|ticket)[^#A-Za-z]{0,3}` in PR body; log `#N verified via spec SPEC comment`) → else nothing.
74. BOT codex-review not success → status success `Verified feature; promoting`.
75. Merge (merge method) → log `#N merged (merge) s7`, touch `archive-due`; fast-forward I to D's sha: log `I fast-forwarded to D d7` or `I fast-forward failed`.

### Archive
76. `archive-stopped` exists → nothing. `archive-due` exists or `archive-last` older than 60 min → start `archive.sh` in tmux `-L factory-archive` session `archive` with a clean env; started → delete `archive-due`, touch `archive-last`.

### Gemini waiting (experiments; GEMINI_WATCH=1 and linear)
77. `gemini-waiting-<name>.last` older than GEMINI_WATCH_EVERY → stamp now, run `gemini-waiting.sh <name>` (it owns `.seen` and its own log lines).

## Prompts (byte-identical)
- Builder: paragraphs joined by blank lines: intro (`You are the builder for ticket T in REPO, working unattended…`), task, factory rules (gemini adds the shell-only line), `The ticket, from the tracker:`, ticket text, `Its spec:`, spec text or `none`. Golden: `runs/*.prompt`.
- Review: checkout line, follow-only line, SKILL.md body without frontmatter, ticket, spec, prior BOT rounds (`---\n<body minus first line>\n`), non-BOT PR comments (`---\nlogin: body\n`, minus `---\n_Generated by…` tails), each `none` when empty.
- Ticket text: linear `ID title\n\ndescription`; github `#N title\n\nbody`.

## Handover contract
- **Log line format:** `YYYY-mm-ddTHH:MM:SSZ <text>`, UTC, appended to `factory-<name>.log`. Every log text above is frozen. Parsed by others: `review start`, `review end`, `review meta`, `dispatched run=… log=…` (collect.mjs, archive.sh); the watcher greps `Cannot|syntax|unbound|no PR after|stuck|failed|Server Error|alert|merged \(merge\)`.
- **Statuses (context `codex-review`):** pending `Codex is reviewing`; success `PASS`, `Verified feature; promoting`; failure `FAIL`, `Touches protected paths`, `Changes the factory block`; error `No verdict on the last line`, `Merge conflict`, `Re-review requested`, `No linked ticket`, `Cannot update from I; see the gate log`. Context `factory-verify` read only.
- **GitHub labels:** `parked`, `hold-tests` (row 30a), `rereview`, `owner-approve`, `health`, `next` (front of each pass, higher number first; if one is updated from `I`, the pass starts no unlabelled PR after it, so the next pass reviews it first). With REVIEWS_AT_ONCE above 1, a PR updated from `I` is handled again at once, and while reviews run the open PRs are listed again every minute, so new pushes and labels fill the free slots; a PR that didn't change is looked at again after ERROR_RETRY and a minute, and upkeep, pickup and build watch run every 2 minutes when a slot is free, so nothing waits for the slowest review. A pass ends when it has nothing left to do. After 3 hours it starts no review, only the tests and merges of stamped and `fixed` PRs, and after 3.5 hours nothing. A pass that finished nothing for 90 minutes counts as hung. A `fixed` PR that turns out to need its review gets status error `Re-review requested` and is reviewed by the next pass. A PR that passed but was behind `I` is stamped in `runs/<name>-prN.bumped`, reviewed again at once and first in later passes; while that review runs, no other PR merges (log `#M merge waits for #N, …`). Any end of that review removes the stamp. With CATCH_UP or ONE_REVIEW as well, stamped and `fixed` PRs go through one test line of their own, beside the review slots: update from `I`, CHECK, merge, and only then the next PR. While a PR is in the line nothing else merges; a PR that passes its review meanwhile is stamped and joins the line (log `#M merge waits for #N, which is being tested`). A PR in the line that needs a review goes to a review slot. **Linear labels:** `gemini`, `codex`, `health`.
- **GitHub comments/reviews:** rows 10, 42, 43, 44, 48, 54, 59, 62, 65, 68; `Codex ended without an answer.`; upkeep issue body (13).
- **Linear comments/issues:** rows 10, 12, 14, 20, 21, 22, 30.
- **State files** (in `~/.factory`): `factory-<name>.lock/pid`, `factory-<name>.log`, `factory-<name>.update-N` (`S k`), `runs/<name>-build-T` (`epoch id`), `runs/<name>-prN.wait` and `.fix` (`S epoch`), `runs/<name>-T-V-TS.{prompt,log,err}`, `runs/<name>-recover.err`, `gemini-held-until` (epoch, shared), `upkeep-<name>.last` (comment id), `upkeep/<name>.started`, `.checked` (epoch), `archive-due`, `archive-last`, `archive-stopped` (shared), `gemini-waiting-<name>.last`.
- **Outside the gate:** `agy-remote.sh`, `agy-local.sh`, `archive.sh`, `gemini-waiting.sh` stay shell and are called with the same arguments. `agy-local.sh` clones without file contents and takes them from `catchup/<repo>.git` if that is there; what is missing is fetched when needed. The clone may take GEMINI_DOWNLOAD_LIMIT (1200 s), and after it the run GEMINI_LOCAL_LIMIT (3600 s).

## Findings that change the plan
- **STUCK in run logs:** remote run logs (77) hold only the Antigravity CLI log, where `STUCK:` appears only inside the prompt. Local run logs (14) hold the agent's output and can carry it; none has so far. So the rerun's STUCK check reads local run logs only (a line starting `STUCK:`); remote runs can't be checked, and the gate logs that.
- **Build watch looks at the newest 100 PRs only** (no paging). A build's PR is always among the newest, so this holds. Kept.
- **Protected-path / factory-block failures go through the stalled-fix check** (rows 35, 67): on a `gemini/*` branch the builder is re-dispatched after 60 min. Kept as is.
- **Dead log lines:** `review tokens` (68 in logs) is no longer written. Nothing reads it.
