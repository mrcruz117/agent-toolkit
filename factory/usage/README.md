# Per-run usage

How to get tokens, wall time and the trace of one factory run, without metered APIs.
Tested 2026-12-16. All read-only.

## Per run, from the web UIs' own APIs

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
