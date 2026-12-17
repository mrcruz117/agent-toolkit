# Daily Claude usage for the factory without the claude.ai web APIs

Researched 2026-12-17. Nothing in the repo or in any setting was changed. Read-only checks only.

## Recommendation

**Pick: OpenTelemetry export, set on the project's cloud environment.** It is the documented way
to get per-session token and cost numbers out of cloud sessions on any plan, project threads
included. Put `CLAUDE_CODE_ENABLE_TELEMETRY=1` and the `OTEL_*` variables in the environment's
**Environment variables**. Project threads ignore `.claude/settings.json` `env` and hooks, so the
environment is the only route. Add the collector's host to the environment's allowed domains.
Each cloud session then sends `claude_code.api_request` events (model, `input_tokens`,
`output_tokens`, `cache_read_tokens`, `cache_creation_tokens`, `cost_usd`) tagged with
`ccr.session.id`. Turn on `OTEL_LOG_USER_PROMPTS=1` and the first `claude_code.user_prompt` of each
session carries the `Ticket: TES-nn` line, which gives per-ticket attribution. collect.mjs would
then read the collector's file instead of claude.ai, with no browser and no Cloudflare.

What this costs:
- Setup takes about half a day.
- You need an always-on OTLP/HTTP endpoint that cloud VMs can reach. The cloud VMs run while the
  Mac sleeps, and the exporter does not keep data it fails to send.
- It only covers sessions started after you turn it on.
- `cost_usd` is an API list-price estimate, the same "$ eq" figure as today, not a bill.
- The docs say not to put a collector credential in environment variables. Network secrets do not
  apply to telemetry, and server-managed settings are Team/Enterprise only. So use an endpoint that
  needs no secret (for example an unguessable path), or accept a low-value token stored in your
  personal environment.

**Fallback (works today): run the existing collector's calls in your real Chrome through Claude in
Chrome**, started by a Claude Desktop local scheduled task. Use the documented `collect.mjs --plan`
→ `javascript_tool` → `--results` path. It keeps the current rows unchanged: per-session tokens,
`$ eq`, ticket and PR. It is fragile, though, and it still depends on undocumented internal
endpoints. If Cloudflare ever challenges the real browser, the task must stop and wait for you; it
must not try to solve the challenge.

For local sessions on this Mac, ~/.claude/projects/**/*.jsonl already has per-request usage and
needs nothing new. For a daily account-level number, add the plan percentage from the Desktop
`get_usage` tool or `/usage`.

## Options

| # | Option | Works today? | Gives | Reliability | Effort |
|---|---|---|---|---|---|
| 1a | Admin / Claude Code Analytics API ([docs](https://platform.claude.com/docs/en/build-with-claude/claude-code-analytics-api)) | **No.** Needs a Console org Admin key. Its FAQ says it does not return Pro/Max/Team/Enterprise subscription usage. Enterprise Analytics API is Enterprise-only ([costs](https://code.claude.com/docs/en/costs)) | n/a | n/a | n/a |
| 1b | claude.ai **Settings > Usage** ([help](https://support.claude.com/en/articles/11014257-about-claude-s-max-plan-usage)) | Yes, by hand | Plan % per 5h/weekly/model window, resets, usage credits. No per-session data | High, but manual | none |
| 1c | **Project settings > Usage** ([projects](https://code.claude.com/docs/en/claude-projects#see-and-reduce-a-projects-usage)) | Yes, by hand | Token use per thread and for the project conversation. This is the official UI over the same data the collector reads | High, but manual. No export | none |
| 1d | `/usage` in Claude Code, Desktop `get_usage` tool ([costs](https://code.claude.com/docs/en/costs#using-the-usage-command)) | Yes. Tested `get_usage`: Ultra, weekly all-models 36%, Fable 8%, usage credits $0/$10 | Plan % (account-level). The Session block is this process only. The breakdown is "computed from local session history on this machine", so cloud sessions are not included | High. The endpoint can be rate limited | Low: one call per day from a Desktop task |
| 1e | **OpenTelemetry** ([monitoring](https://code.claude.com/docs/en/monitoring-usage), [cloud env vars](https://code.claude.com/docs/en/cloud-environments#set-environment-variables)) | Documented for cloud sessions and project threads. Not yet configured, so untested here | Per request: tokens by type, `cost_usd`, model, `ccr.session.id`. Prompt text with `OTEL_LOG_USER_PROMPTS=1`, which gives the ticket. Plus `claude_code.pull_request.count` and `commit.count` | High once running: no scraping, official schema. Data is lost while the collector is down. Existing sessions need a restart to pick up allowlist changes | Medium: collector (otelcol-contrib → file) on an always-on host, environment vars and allowlist, a reader in collect.mjs |
| 2a | Local transcripts `~/.claude/projects/**/*.jsonl` | Yes, for local sessions. Checked: each assistant line has `message.usage` (input, output, cache read/creation, model) | Per request and per session, with subagents in `<session>/subagents/*.jsonl` | Good, but the format is undocumented. Lines repeat per content block (3963 lines → 2342 unique `requestId` in one file), so dedupe by `requestId`. Deleted after `cleanupPeriodDays` (30) | Low: a jq or node pass |
| 2b | Cloud sessions in local files | **No.** Project threads and cloud sessions are not written locally. Only Remote Control sessions are local, marked with `bridgeSessionId`. `--teleport` copies a session into a checkout of the same repo, one at a time, with clean git required ([cloud](https://code.claude.com/docs/en/claude-code-on-the-web#from-cloud-to-terminal)) | n/a | n/a | n/a |
| 2c | ccusage (third-party, npm) | Would work for local sessions (reads the same jsonl). Not installed, not run | Daily/session/5h-block token and cost reports | Same as 2a. Not Anthropic | Low, but it is an outside package |
| 3 | collect.mjs calls in real Chrome via **Claude in Chrome**, started by a Desktop **local scheduled task** ([chrome](https://code.claude.com/docs/en/chrome), [desktop tasks](https://code.claude.com/docs/en/desktop-scheduled-tasks)) | Yes: the same calls return 200 in your normal Chrome. README already documents `--plan` / `--results` | Exactly today's rows | Medium-low. See "What breaks" below | Low: write the task prompt, run it once to grant site permission |
| 4 | Sign in again by hand in `~/.factory/chrome-usage` | Would probably pass for a while | Today's rows | **Low.** See "Is the 403 a one-off?" below | Low, but repeats |
| 5a | `claude-code-remote` `list_events` MCP | **No.** Tested on three project thread ids (`cse_…`, also tried as `session_…`): "resource was not found" | n/a | n/a | n/a |
| 5b | Repo hooks (Stop/SessionEnd summing `transcript_path`) | **No** for project threads: "Hooks in `.claude/settings.json`: Not run" ([projects](https://code.claude.com/docs/en/claude-projects#what-threads-pick-up-from-your-repositories)). They run in plain single-repo cloud sessions | Would give per-session totals inside the VM | n/a | n/a |

### What breaks option 3

- **Chrome closed:** the tools return "No browsers are connected". Claude Code does not launch
  Chrome itself, so the task has to `open -a "Google Chrome"` and wait for the extension.
- **Mac asleep or Claude Desktop not running:** the run is skipped. On wake, one catch-up run
  starts for the most recent missed time.
- **The extension's service worker goes idle:** "Receiving end does not exist".
- **Session expired:** claude.ai signs out.
- **Unattended runs:** a permission prompt stalls the run until someone answers it.
- **Changes on claude.ai's side:** the internal `/v1/code/channels/.../timeline`,
  `/v1/code/sessions/...` and `/events` endpoints can change. Cloudflare can also challenge the
  real profile, and then it needs you.

### Is the 403 a one-off?

**Probably not durable.**
- A Cloudflare challenge pass sets `cf_clearance`, which lasts 30 minutes by default and 15 to 45
  minutes by Cloudflare's recommendation
  ([Challenge Passage](https://developers.cloudflare.com/cloudflare-challenges/challenge-types/challenge-pages/challenge-passage/)).
  The daily run would usually come after it expires.
- The profile is still started with `--remote-debugging-port` and driven over CDP, so whatever
  made it look automated is unchanged.
- Signing in by hand before each run would amount to working around the bot check, so I don't
  recommend it.

## Notes for building the pick

- Environment variables:
  - `CLAUDE_CODE_ENABLE_TELEMETRY=1`
  - `OTEL_LOGS_EXPORTER=otlp`
  - `OTEL_METRICS_EXPORTER=otlp`
  - `OTEL_EXPORTER_OTLP_PROTOCOL=http/json`
  - `OTEL_EXPORTER_OTLP_ENDPOINT=https://<collector>`
  - `OTEL_LOG_USER_PROMPTS=1`
  - optionally `OTEL_RESOURCE_ATTRIBUTES=factory.project=<name>`
- For runs, sum `claude_code.api_request` events grouped by `ccr.session.id`. Use
  `session.id` only for local sessions. Take the ticket from that session's first
  `claude_code.user_prompt`. The transcript URL comes from `ccr.session.id`
  ([link output back](https://code.claude.com/docs/en/cloud-environments#link-output-back-to-the-session)).
- The project conversation (the coordinator) is a cloud session as well, so it shows up too.
- For local sessions, set the same variables in `~/.claude/settings.json` `env`. A repo's
  `.claude/settings.json` cannot set exporters. Or keep using 2a.
- Not verified here:
  - that a project's environment variables reach the coordinator conversation as well as its threads
  - how much the exporter drops when a VM pauses right after a turn
