# Per-run usage

How to get tokens, wall time and the trace of one factory run, without metered APIs.
Tested 2026-12-16. All read-only.

## Per-run table: `collect.mjs`

`node factory/usage/collect.mjs <name> [--since ISO] [--until ISO] [--channel chan_...] [--prefixes 'TES|TRI']`
prints a markdown table of every run in `~/.factory/factory-<name>.log` in the window (default: last 24h),
one row per Codex review, Gemini build/fix and (with `--channel`) Claude session of that project channel:
ticket, PR, role, vendor, linked run id, wall time, tokens in/out/cached, steps, cost, result. `--json` for raw rows.

It needs no agent. It starts Chrome headless (`--show` for a window) on its own profile
`~/.factory/chrome-usage`, runs `page/<vendor>.js` in a tab of each site over CDP, and closes it.
Once, and again whenever a site signs it out: `node factory/usage/collect.mjs --login`, sign in to
chatgpt.com, antigravity.google.com and claude.ai in the window that opens, quit it. A site that is signed
out shows up as a note under the table; the other vendors still fill in.

claude.ai now blocks the automated profile with a bot check, so Claude rows come from your own Chrome:
the desktop scheduled task "Factory: Claude usage via Chrome" (08:00) runs `daily.sh claude-plan` in a
claude.ai tab, which saves `factory-usage-claude-<date>.json` to Downloads, then moves it into
~/.factory/usage/claude-<date>.json (launchd jobs cannot read Downloads). `daily.sh` uses it for the Claude rows. No file: the post has Codex and Gemini only.
The same file carries the account's weekly limit under `_limits.claude` (`weekly_pct`, `resets_at`), from
`page/claude-limit.js`: claude.ai `GET /api/organizations/<org>/usage` `seven_day`, the call behind Settings → Usage
(org from the `lastActiveOrg` cookie, else `/api/organizations`). Unverified in a browser; null when missing.

Without that profile, an agent with Claude in Chrome can do the same: `--plan` prints each vendor's
origin and expression for `javascript_tool`; save the three results as `{antigravity, codex, claude}` and
pass `--results file.json`.

### Claude rows from telemetry (preferred)

Cloud sessions send their own OpenTelemetry events when their environment sets the `OTEL_*` variables
(see `research-claude-usage.md`). `otel.mjs install` makes a token in `~/.factory/otel-token` (mode 600,
never printed) and adds launchd job `com.factory.otel`: an OTLP/HTTP receiver on `127.0.0.1:4318`
(JSON or protobuf, gzip ok) that needs `Authorization: Bearer <token>` and appends each log event to
`~/.factory/usage/otel/<UTC date>.jsonl`. It keeps the attributes but not prompt text or `user.email`:
from a `user_prompt` it keeps only the `Ticket:` line ids, other ticket ids and PR numbers. Metrics are accepted and dropped.

collect.mjs reads these files first (`otel.mjs sessions` prints the same sums). Per `ccr.session.id`
(else `session.id`): `api_request` tokens and `cost_usd` summed (deduped by `request_id`, since the exporter
resends batches), steps = prompts, wall = first to last event, ticket from the `Ticket:` line, else a
`factory.ticket` attribute, else any id in the prompts; URL `claude.ai/code/session_…`. A session belongs to
repo `<name>` if its `factory.project` resource attribute is `<name>`, or, without one, if its ticket matches
`USAGE_PREFIXES`; others are counted in a note. The Chrome file still fills titles and sessions telemetry
lacks (noted), so it doubles as a cross-check; `--no-otel` skips telemetry. Nothing is kept while the Mac
sleeps or the receiver is down: the exporter does not retry for long. Test: `node --test factory/usage/otel.test.mjs`.

Setup: cloud VMs reach the receiver through Tailscale Funnel (`tailscale funnel --bg 4318`, free personal
account, stable `https://<mac>.<tailnet>.ts.net`). Each project's cloud environment gets
`CLAUDE_CODE_ENABLE_TELEMETRY=1`, `OTEL_LOGS_EXPORTER=otlp`, `OTEL_EXPORTER_OTLP_PROTOCOL=http/json`,
`OTEL_EXPORTER_OTLP_ENDPOINT=https://<mac>.<tailnet>.ts.net`, `OTEL_EXPORTER_OTLP_HEADERS=Authorization=Bearer <token>`,
`OTEL_LOG_USER_PROMPTS=1`, `OTEL_RESOURCE_ATTRIBUTES=factory.project=<repo name>`, and the funnel host in its
allowed domains. Anyone who can use the environment can read the token; it only lets them append usage lines.

| | Source | Gives |
|---|---|---|
| Codex review | gate log `review end` + `thread=`; `thread_usage/query_v2` | wall time, verdict; weekly-limit share once processed (`pending` until then, often more than 6h) |
| Gemini build/fix | `ListConversations` + `GetConversation` on aicode.clients6 | tokens per model call, steps, commands, wall time, web link |
| Claude session | `/v1/code/channels/<chan>/timeline`, `/v1/code/sessions/<id>`, `/v1/code/sessions/<id>/events` | sums of each turn's `result.usage` (equal to the channel `usage` totals), API-equivalent cost (last `total_cost_usd`), ticket (`Ticket:` line first) and PR from the transcript |

Gemini ids: the CLI id the gate logs (`run=`) is local to agy and is not stored anywhere in the cloud
conversation. The web conversation is the one in the same cloud project created when agy logs
`cloudproxy: starting` (within 0.4s on all of 2026-12-16's runs). The gate logs `log=<file>` so the
collector reads that CLI log from `~/.factory/runs`; it finds it by id when `log=` is missing.

Channels: game-exp `chan_01MfTavFD6FUL8w1HQjE1TeE`, test-proj `chan_0132kGPuKjWgPUCsvxQ94xJe` (its sessions work setup-lab).

## Daily: `daily.sh`

`daily.sh install` adds launchd job `com.factory.usage` (08:30). Each run, for every `~/.factory/<name>.env`
with `USAGE_CHANNEL` (also `USAGE_PREFIXES`), it runs `collect.mjs --show --json` over the
last 48h (Codex numbers lag about a day, so each run re-collects the day before), keeps the rows in
`~/.factory/usage/<name>-<date>.json`, and comments on that repo's Linear issue `usage` (setup.sh creates it):
the usage card as an image, then the rows as a ```json block folded under `+++ Raw data` … `+++`. Windows overlap:
readers keep the newest copy of each run `id`. The usage dashboard reads these comments through the Linear
connector; retro reads them too. A Chrome window shows for about a minute while it runs.
`daily.sh <name>` runs one repo now. Logs: `~/.factory/usage/daily.{out,err}`.

The card (`card.mjs <out.png> <repo-name>...`, dark, 372px wide at 2x, headless Chrome) is the same on every repo:
a headline ("You're fine this week", or "<Vendor> runs out <Day>" when the linear pace over the vendor's own window
passes 100% before its reset); per vendor, a bar of the weekly limit used (solid), projected at reset (faint) and how
far into the window today is (tick); and "Where it went", each repo's share of each vendor's run seconds over the
last 2 days, from every repo's `<name>-<date>.json`. Weekly limits: Codex `codex app-server` `account/rateLimits/read`
`primary`; Gemini `agy usage --json` bucket `gemini-weekly`; Claude the Chrome file above. A limit it cannot read
shows `?`, and the footer names what is missing or untimed. It keeps `~/.factory/usage/card-<date>.{html,png}`.

Review rounds: `review rN` counts failed rounds since the PR was last parked, so a PR the coordinator
unparks starts again at r1.

## One run's full trace, by hand

Paste a snippet into `javascript_tool` (Claude in Chrome, where the user is signed in) on the
named origin, after setting `ID`. Auth is the page's session; the snippets borrow it and never print it.

| | Codex cloud: `codex-task.js` | Antigravity remote: `antigravity-run.js` |
|---|---|---|
| Run on | `https://chatgpt.com/local/<any cloud thread>` | `https://antigravity.google.com/remote/...` |
| ID | factory log `thread=<id>` | uuid in `/remote/c/<id>` |
| Trace source | app-server JSON-RPC on the page's WebSocket `wss://codex-cloud-backend.chatgpt.com`: `thread/read`, `thread/turns/list {itemsView:"full"}` | grpc-web `aicode.clients6.google.com/$rpc/google.gca.aicode.v1alpha.JetskiRemoteAgentProxyService/GetConversation` (JSPB arrays, paged by response `[2]`) |
| Tokens in/out/cached/reasoning | none | yes, per model call |
| Cost | `weekly_limit_percent` per thread from `POST /backend-api/wham/usage/thread_usage/query_v2 {threads:[{thread_id}]}`; lags hours (`unavailable` until processed) | none (use weekly quota delta) |
| Model, effort | yes | yes (model name) |
| Started / ended / duration | per turn `startedAt`, `completedAt`, `durationMs` | per step timestamps |
| Steps | items: userMessage, agentMessage, reasoning, commandExecution (command, exitCode, output, durationMs) | user_input, model (tool calls), run_command (cmd, exit), view_file, code_edit, skill, message |

Caveats:
- Codex: opening a `/local/` page makes the page connect the thread's cloud environment and run
  git status commands there. Close the tab when done.
- Codex: `/backend-api/wham/usage/thread-estimates/query` (needs `turn_ids`) and
  `thread_usage/query` (v1) answer 403 from the browser.
- Antigravity: subagent tasks (`message` steps, `.../task-N`) may carry usage that is not in the
  parent conversation's steps.
- Both: private, undocumented APIs; field positions (Antigravity) can change without notice.

## Account level, from the CLIs

Codex (`codex` = `/Applications/ChatGPT.app/Contents/Resources/codex-cli/CodexCLI.app/Contents/MacOS/codex`),
through `codex app-server` JSON-RPC:
- `account/rateLimits/read`: weekly window `usedPercent`, `resetsAt`. Do not call
  `account/rateLimitResetCredit/consume`.
- `account/usage/read`: `dailyUsageBuckets`, lifetime tokens.
- Cloud threads have no local rollout: `thread/read` and `thread/turns/list` fail locally, and
  `codex exec --cloud --json` reports usage 0. Use `codex-task.js`.

Antigravity (`~/.local/bin/agy`):
- `agy usage --json`: weekly and 5h buckets, `remaining_fraction`, `reset_time`.
- Local conversations keep a full step log with tokens:
  `~/.gemini/antigravity/brain/<conv>/.system_generated/logs/transcript_full.jsonl`
  (sum `input_tokens`, `cache_read_tokens`, `output_tokens` over `PLANNER_RESPONSE`).
- `agy -p ... --output-format json` reports `duration_seconds`, `num_turns`, `usage` per run
  (untested with `--remote-agent`).
- Remote-agent conversations store nothing locally. Use `antigravity-run.js`.

Codex analytics page (chatgpt.com/settings/usage?tab=analytics): per-thread "% of weekly limit" (Top chats, same `thread_usage/query_v2`) lags about a day; collect Codex rows the next day. `GET /backend-api/wham/usage/daily-token-usage-breakdown?start_date&end_date&group_by=day` gives daily % of limit by surface/trigger/model; gate reviews are `surface=cli, turn_trigger=exec`. No token counts anywhere.
