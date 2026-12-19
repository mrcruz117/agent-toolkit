async ({ channel, since, until, prefixes = "[A-Z][A-Z0-9]+" }) => {
  const H = { headers: { "anthropic-version": "2023-06-01" }, credentials: "include" };
  const get = async p => { const r = await fetch(p, H); if (!r.ok) throw new Error(p.split("?")[0] + ": " + r.status); return r.json(); };
  const lo = Date.parse(since), hi = Date.parse(until);
  const sessions = new Map(); let cur = null, pages = 0, oldest = Infinity;
  do {
    const j = await get(`/v1/code/channels/${channel}/timeline` + (cur ? "?cursor=" + encodeURIComponent(cur) : ""));
    for (const m of j.data || []) {
      oldest = Math.min(oldest, Date.parse(m.created_at));
      let b; try { b = JSON.parse(m.body); } catch { continue; }
      if (b?.kind === "thread_started" && b.session_id) sessions.set(b.session_id, { title: b.title, thread: b.thread_root_id });
    }
    cur = j.next_cursor; pages++;
  } while (cur && pages < 50 && oldest > lo);
  const out = {}, queue = [...sessions];
  const one = async ([id, info]) => {
    const s = (await get(`/v1/code/sessions/${id}`)).response_shape || {};
    const created = Date.parse(s.created_at);
    if (created < lo || created > hi) return;
    const ev = []; let c = null, p = 0;
    do { const j = await get(`/v1/code/sessions/${id}/events` + (c ? "?cursor=" + encodeURIComponent(c) : "")); ev.push(...j.data); c = j.next_cursor; p++; } while (c && p < 200);
    const res = ev.filter(e => e.event_type === "result").map(e => e.payload);
    const sum = k => res.reduce((a, r) => a + (r.usage?.[k] || 0), 0);
    const times = ev.map(e => Date.parse(e.created_at)).sort((a, b) => a - b);
    const text = JSON.stringify(ev);
    const count = re => { const m = {}; for (const x of text.matchAll(re)) m[x[1]] = (m[x[1]] || 0) + 1; return Object.entries(m).sort((a, b) => b[1] - a[1]).map(e => e[0]); };
    out[id] = {
      title: s.title || info.title, status: s.status, model: s.config?.model, created: s.created_at,
      seconds: times.length ? (times.at(-1) - times[0]) / 1000 : null,
      active_seconds: res.reduce((a, r) => a + (r.duration_ms || 0), 0) / 1000,
      in: sum("input_tokens"), out: sum("output_tokens"), cached: sum("cache_read_input_tokens"), cache_write: sum("cache_creation_input_tokens"),
      cost_usd: Math.max(0, ...res.map(r => r.total_cost_usd || 0)), turns: res.length, events: ev.length,
      tickets: [...new Set([...count(new RegExp(`Ticket: ((?:${prefixes})-\\d+)`, "g")), ...count(new RegExp(`\\b((?:${prefixes})-\\d+)\\b`, "g"))])].slice(0, 3), prs: count(/github\.com\/[\w.-]+\/[\w.-]+\/pull\/(\d+)/g).slice(0, 3),
      url: s.session_url || null,
    };
  };
  await Promise.all(Array.from({ length: 8 }, async () => { while (queue.length) await one(queue.shift()); }));
  return out;
}
