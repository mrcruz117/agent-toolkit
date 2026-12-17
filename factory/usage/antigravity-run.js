// Per-run usage + trace for an Antigravity remote-agent conversation.
// Run with javascript_tool on a signed-in https://antigravity.google.com/remote/... tab.
// Set ID to the conversation id (the uuid in /remote/c/<id>). Returns totals and steps.
// Auth: borrows the headers of the page's own next $rpc call (kept in memory, never printed).
const ID = "56ab5844-7984-445a-88be-87c806d4bb52";
const RPC = "https://aicode.clients6.google.com/$rpc/google.gca.aicode.v1alpha.JetskiRemoteAgentProxyService/";
if (!window.__agH) {
  const set = XMLHttpRequest.prototype.setRequestHeader, open = XMLHttpRequest.prototype.open;
  XMLHttpRequest.prototype.open = function (m, u) { this.__u = u; return open.apply(this, arguments); };
  XMLHttpRequest.prototype.setRequestHeader = function (k, v) {
    (this.__h ||= {})[k] = v;
    if (/\$rpc/.test(this.__u || "") && this.__h.Authorization) window.__agH = this.__h;
    return set.apply(this, arguments);
  };
  for (let i = 0; i < 60 && !window.__agH; i++) await new Promise(r => setTimeout(r, 1000));
}
if (!window.__agH) throw new Error("no $rpc call seen in 60s; click around the page and rerun");
const name = "v1/default/jetski_remote_agents_3p_devbox/" + ID;
const byIdx = new Map(); let tok = null, pages = 0;
do { // GetConversation returns the newest ~30 steps; j[2] is the page token for older ones
  const r = await fetch(RPC + "GetConversation", { method: "POST", headers: window.__agH, credentials: "include", body: JSON.stringify(tok ? [name, tok] : [name]) });
  const j = await r.json(); if (!r.ok) throw new Error(JSON.stringify(j).slice(0, 200));
  const [ix, st] = j[1][6][0]; ix.forEach((i, k) => byIdx.set(i, st[k])); tok = j[2]; pages++;
} while (tok && pages < 100);
const TYPE = { 14: "user_input", 15: "model", 21: "run_command", 8: "view_file", 5: "code_edit", 132: "skill", 101: "message" };
const ts = t => t ? new Date(Number(t[0]) * 1000 + Math.round((t[1] || 0) / 1e6)).toISOString() : null;
const n = x => Number(x || 0);
const tot = { tokens_in: 0, tokens_out: 0, cached: 0, reasoning: 0 };
const steps = [...byIdx.entries()].sort((a, b) => a[0] - b[0]).map(([i, s]) => {
  const m = s[4] || [], u = m[8], step = { i, type: TYPE[s[0]] || "type" + s[0], at: ts(m[0]) };
  if (Array.isArray(u)) { // usage: [1]=input, [2]=output (= [8] thinking + [9] response), [4]=cache read
    Object.assign(step, { in: n(u[1]), out: n(u[2]), cached: n(u[4]), reasoning: n(u[8]) });
    tot.tokens_in += n(u[1]); tot.tokens_out += n(u[2]); tot.cached += n(u[4]); tot.reasoning += n(u[8]);
  }
  if (s[0] === 15) step.tools = (s[19]?.[6] || []).map(c => c[1]);
  if (s[0] === 21) { step.cmd = String(s[27]?.[22] || "").slice(0, 120); step.exit = s[27]?.[5]; }
  if (s[0] === 8) step.file = String(s[13]?.[0] || "").replace("file://", "");
  return step;
});
const ends = [...byIdx.values()].map(s => (s[4] || [])[6] || (s[4] || [])[0]).filter(Boolean).map(ts).sort();
({ id: ID, ...tot, started: steps[0]?.at, ended: ends.at(-1), seconds: (Date.parse(ends.at(-1)) - Date.parse(steps[0]?.at)) / 1000, n_steps: steps.length, steps });
