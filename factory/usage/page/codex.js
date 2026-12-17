async ({ threads = [] }) => {
  const s = await (await fetch("/api/auth/session")).json();
  if (!s.accessToken) throw new Error("chatgpt: not signed in");
  const out = {};
  for (let i = 0; i < threads.length; i += 50) {
    const r = await fetch("/backend-api/wham/usage/thread_usage/query_v2", {
      method: "POST", headers: { Authorization: "Bearer " + s.accessToken, "Content-Type": "application/json" },
      body: JSON.stringify({ threads: threads.slice(i, i + 50).map(thread_id => ({ thread_id })) }),
    });
    if (!r.ok) throw new Error("thread_usage: " + r.status);
    for (const t of (await r.json()).threads || [])
      out[t.thread_id] = { weekly_pct: t.weekly_limit_percent, five_hour_pct: t.five_hour_limit_percent, status: t.data_status };
  }
  return out;
}
