async ({ runs = [], ids = [] }) => {
  const RPC = "https://aicode.clients6.google.com/$rpc/google.gca.aicode.v1alpha.JetskiRemoteAgentProxyService/";
  if (!window.__agH) {
    const set = XMLHttpRequest.prototype.setRequestHeader, open = XMLHttpRequest.prototype.open;
    XMLHttpRequest.prototype.open = function (m, u) { this.__u = u; return open.apply(this, arguments); };
    XMLHttpRequest.prototype.setRequestHeader = function (k, v) {
      (this.__h ||= {})[k] = v;
      if (/aicode\..*\$rpc/.test(this.__u || "") && this.__h.Authorization) window.__agH = this.__h;
      return set.apply(this, arguments);
    };
  }
  for (let i = 0; i < 60 && !window.__agH; i++) await new Promise(r => setTimeout(r, 1000));
  if (!window.__agH) throw new Error("antigravity: no signed-in $rpc call seen in 60s");
  const call = async (m, body) => {
    const r = await fetch(RPC + m, { method: "POST", headers: window.__agH, credentials: "include", body: JSON.stringify(body) });
    const j = await r.json(); if (!r.ok) throw new Error(m + ": " + JSON.stringify(j).slice(0, 200)); return j;
  };
  const sec = t => t ? Number(t[0]) * 1000 + Math.round((t[1] || 0) / 1e6) : null;
  const convs = []; let tok = null, pages = 0;
  const oldest = Math.min(...runs.map(r => r.at)) - 60000;
  do {
    const j = await call("ListConversations", tok ? [null, 50, tok] : [null, 50]);
    for (const c of j[0] || []) convs.push({ id: c[3].split("/").pop(), created: sec(c[9]) ?? sec(c[6]), title: c[14]?.[0], project: c[16]?.[17] });
    tok = j[1]; pages++;
  } while (tok && pages < 20 && runs.length && convs.at(-1).created > oldest);
  const web = new Map(ids.map(id => [id, id]));
  for (const r of runs) {
    const c = convs.filter(c => (!r.project || c.project === r.project) && Math.abs(c.created - r.at) < 3000)
      .sort((a, b) => Math.abs(a.created - r.at) - Math.abs(b.created - r.at))[0];
    if (c) web.set(r.cli, c.id);
  }
  const out = {};
  for (const [key, id] of web) {
    const conv = convs.find(c => c.id === id) || {};
    const name = "v1/default/jetski_remote_agents_3p_devbox/" + id;
    const steps = new Map(); let t = null, p = 0;
    do { const j = await call("GetConversation", t ? [name, t] : [name]); const [ix, st] = j[1][6][0]; ix.forEach((i, k) => steps.set(i, st[k])); t = j[2]; p++; } while (t && p < 100);
    const n = x => Number(x || 0), tot = { in: 0, out: 0, cached: 0, reasoning: 0, model_calls: 0, commands: 0 };
    const times = [];
    for (const s of steps.values()) {
      const m = s[4] || [], u = m[8];
      if (m[0]) times.push(sec(m[0])); if (m[6]) times.push(sec(m[6]));
      if (Array.isArray(u)) { tot.in += n(u[1]); tot.out += n(u[2]); tot.cached += n(u[4]); tot.reasoning += n(u[8]); tot.model_calls++; }
      if (s[0] === 21) tot.commands++;
    }
    times.sort((a, b) => a - b);
    out[key] = { web: id, project: conv.project, title: conv.title, ...tot, steps: steps.size,
      started: times[0] ? new Date(times[0]).toISOString() : null, seconds: times.length ? (times.at(-1) - times[0]) / 1000 : null,
      url: "https://antigravity.google.com/remote/" + id + (conv.project ? "?project=" + conv.project : "") };
  }
  return out;
}
