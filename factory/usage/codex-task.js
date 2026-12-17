// Per-run wall time + full trace (+ plan-usage share) for a Codex cloud thread.
// Run with javascript_tool on a signed-in https://chatgpt.com/local/<any cloud thread id> tab.
// Set ID to the thread id (factory log: thread=<id>). Codex exposes no per-run token counts.
// The trace comes over the page's own app-server WebSocket (wss://codex-cloud-backend.chatgpt.com);
// we borrow that socket on its next send. Only read methods are called.
const ID = "6b233644-4b38-83e9-9fe2-962ab3aa20ff";
if (!window.__cxSock || window.__cxSock.readyState !== 1) {
  window.__cxSock = null;
  const send = WebSocket.prototype.send;
  WebSocket.prototype.send = function (d) {
    if (this.url.startsWith("wss://codex-cloud-backend.")) window.__cxSock = this;
    return send.call(this, d);
  };
  for (let i = 0; i < 60 && !window.__cxSock; i++) await new Promise(r => setTimeout(r, 1000));
}
if (!window.__cxSock) throw new Error("no codex-cloud-backend socket in 60s; open a chatgpt.com/local/<thread> page");
const sock = window.__cxSock;
const rpc = (method, params) => new Promise((ok, bad) => {
  const id = "usage_" + Math.random().toString(36).slice(2);
  const on = ev => {
    if (typeof ev.data !== "string" || !ev.data.includes(id)) return;
    sock.removeEventListener("message", on);
    const j = JSON.parse(ev.data); j.error ? bad(new Error(method + ": " + j.error.message)) : ok(j.result);
  };
  sock.addEventListener("message", on);
  sock.send(JSON.stringify({ id, method, params }));
  setTimeout(() => bad(new Error(method + ": timeout")), 20000);
});
const { thread } = await rpc("thread/read", { threadId: ID });
const turns = []; let cursor = null;
do { const r = await rpc("thread/turns/list", { threadId: ID, itemsView: "full", cursor }); turns.push(...r.data); cursor = r.nextCursor; } while (cursor);
const iso = s => s ? new Date(s * 1000).toISOString() : null;
const steps = turns.flatMap(t => t.items.map(i => ({
  turn: t.id, type: i.type, ms: i.durationMs ?? (i.completedAtMs && i.startedAtMs ? i.completedAtMs - i.startedAtMs : null),
  ...(i.type === "commandExecution" ? { cmd: String(i.command).slice(0, 120), exit: i.exitCode } : {}),
  ...(i.type === "agentMessage" ? { phase: i.phase, text: String(i.text).slice(0, 120) } : {}),
})));
// Share of the weekly plan limit; lags by hours ("unavailable" until processed).
const s = await (await fetch("/api/auth/session")).json();
const u = await (await fetch("/backend-api/wham/usage/thread_usage/query_v2", {
  method: "POST", headers: { Authorization: "Bearer " + s.accessToken, "Content-Type": "application/json" },
  body: JSON.stringify({ threads: [{ thread_id: ID }] }),
})).json();
const tu = u.threads?.[0] || {};
({
  id: ID, model: thread.model, effort: thread.reasoningEffort,
  tokens_in: null, tokens_out: null, cached: null, reasoning: null, // not exposed for cloud threads
  weekly_limit_percent: tu.weekly_limit_percent, usage_status: tu.data_status, usage_as_of: u.data_as_of,
  started: iso(turns[0]?.startedAt), ended: iso(turns.at(-1)?.completedAt),
  seconds: turns.reduce((a, t) => a + (t.durationMs || 0), 0) / 1000,
  turns: turns.length, n_steps: steps.length, steps,
});
