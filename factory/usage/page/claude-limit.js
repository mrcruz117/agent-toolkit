async () => {
  const get = async p => { const r = await fetch(p, { credentials: "include" }); return r.ok ? r.json() : null; };
  const active = document.cookie.match(/(?:^|; )lastActiveOrg=([^;]+)/)?.[1];
  const orgs = [active, ...((await get("/api/organizations").catch(() => null)) || []).map(o => o.uuid)].filter(Boolean);
  for (const org of new Set(orgs)) {
    const w = (await get(`/api/organizations/${org}/usage`).catch(() => null))?.seven_day;
    if (typeof w?.utilization === "number") return { weekly_pct: w.utilization, resets_at: w.resets_at || null };
  }
  return { weekly_pct: null, resets_at: null };
}
