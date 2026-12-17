#!/usr/bin/env node
import { readFileSync, writeFileSync, existsSync, mkdtempSync, rmSync } from "node:fs";
import { spawn, execFileSync } from "node:child_process";
import { homedir, tmpdir } from "node:os";
import { join } from "node:path";

const DIR = process.env.FACTORY_DIR || join(homedir(), ".factory");
const OUT = join(DIR, "usage");
const CHROME = process.env.CHROME || "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome";
const CODEX = process.env.CODEX || "/Applications/ChatGPT.app/Contents/Resources/codex-cli/CodexCLI.app/Contents/MacOS/codex";
const AGY = process.env.AGY || join(homedir(), ".local/bin/agy");
const WEEK = 7 * 864e5, WIDTH = 372;
const VENDORS = [["claude", "Claude", "#D85A30"], ["codex", "Codex", "#378ADD"], ["gemini", "Gemini", "#1D9E75"]];

const [png, ...names] = process.argv.slice(2);
if (!png?.endsWith(".png")) { console.error("usage: card.mjs <out.png> [<repo-name>...]  (prints the weekly limits it read as JSON)"); process.exit(2); }
const now = new Date();
const stamp = `${now.getFullYear()}${String(now.getMonth() + 1).padStart(2, "0")}${String(now.getDate()).padStart(2, "0")}`;
const esc = s => String(s).replace(/[&<>"]/g, c => `&#${c.charCodeAt(0)};`);
const day = d => d.toLocaleDateString("en-US", { weekday: "short" });

function codexLimit() {
  return new Promise((ok, bad) => {
    const p = spawn(CODEX, ["app-server"], { stdio: ["pipe", "pipe", "ignore"] });
    const done = (f, v) => { clearTimeout(t); p.kill(); f(v); };
    const t = setTimeout(() => done(bad, new Error("app-server timeout")), 60000);
    const send = o => p.stdin.write(JSON.stringify(o) + "\n");
    let buf = "";
    p.on("error", e => done(bad, e));
    p.stdout.on("data", d => {
      buf += d;
      for (let i; (i = buf.indexOf("\n")) >= 0;) {
        const line = buf.slice(0, i); buf = buf.slice(i + 1);
        let m; try { m = JSON.parse(line); } catch { continue; }
        if (m.id === 0) { send({ method: "initialized" }); send({ id: 1, method: "account/rateLimits/read" }); }
        else if (m.id === 1) {
          const w = m.result?.rateLimits?.primary;
          if (typeof w?.usedPercent !== "number" || !w.resetsAt) return done(bad, new Error(m.error?.message || "no weekly window"));
          done(ok, { used: w.usedPercent, resets: new Date(w.resetsAt * 1000), window: (w.windowDurationMins || 10080) * 6e4 });
        }
      }
    });
    send({ id: 0, method: "initialize", params: { clientInfo: { name: "factory-usage", version: "1" } } });
  });
}

function geminiLimit() {
  const j = JSON.parse(execFileSync(AGY, ["usage", "--json"], { encoding: "utf8", timeout: 60000, stdio: ["ignore", "pipe", "ignore"] }));
  const b = j.command.data.groups.flatMap(g => g.buckets).find(b => b.id === "gemini-weekly");
  if (typeof b?.remaining_fraction !== "number" || !b.reset_time) throw new Error("no gemini-weekly bucket");
  return { used: (1 - b.remaining_fraction) * 100, resets: new Date(b.reset_time), window: WEEK };
}

function claudeLimit() {
  const f = join(OUT, `claude-${stamp}.json`);
  if (!existsSync(f)) throw new Error("no Chrome file today");
  const l = JSON.parse(readFileSync(f, "utf8"))._limits?.claude;
  if (typeof l?.weekly_pct !== "number" || !l.resets_at) throw new Error("no weekly % in the Chrome file");
  return { used: l.weekly_pct, resets: new Date(l.resets_at), window: WEEK };
}

function pace(l) {
  if (!l) return null;
  const start = l.resets - l.window, f = Math.min(1, Math.max(0, (now - start) / l.window));
  const proj = f >= 0.05 ? l.used / f : null;
  return { ...l, f, proj, out: proj > 100 ? new Date(start + (now - start) * 100 / l.used) : null };
}

const limits = {}, notes = [];
const get = async (v, fn) => { try { limits[v] = pace(await fn()); } catch (e) { limits[v] = null; notes.push(`${v}: ${e.message}`); } };
await get("claude", claudeLimit);
await get("codex", codexLimit);
await get("gemini", geminiLimit);

const since = now - 2 * 864e5, projects = [];
for (const a of names) {
  const [n, label] = a.split("=");
  const f = join(OUT, `${n}-${stamp}.json`);
  const rows = existsSync(f) ? JSON.parse(readFileSync(f, "utf8")).rows.filter(r => Date.parse(r.at) >= since) : null;
  projects.push({ name: label || n, rows });
}
const total = {}, untimed = {};
for (const p of projects) for (const r of p.rows || []) {
  total[r.vendor] = (total[r.vendor] || 0) + (r.seconds || 0);
  if (r.seconds == null) untimed[r.vendor] = (untimed[r.vendor] || 0) + 1;
}

const pct = x => `${Math.round(x)}%`;
const runsOut = VENDORS.filter(([v]) => limits[v]?.out).sort((a, b) => limits[a[0]].out - limits[b[0]].out);
const missing = VENDORS.filter(([v]) => !limits[v]).map(([, n]) => n);
const head = runsOut.length ? `${runsOut[0][1]} runs out ${day(limits[runsOut[0][0]].out)}` : "You're fine this week";
const sub = runsOut.length ? `At this pace, before its ${day(limits[runsOut[0][0]].resets)} reset`
  : missing.length ? `<span class="est">${missing.join(", ")} limit not read today</span>` : "All three finish under their limit at this pace";

const bars = VENDORS.map(([v, n, c]) => {
  const l = limits[v];
  if (!l) return `<div class="v"><div class="vh"><b style="color:${c}">${n}</b><span class="est">? &middot; not read</span></div><div class="bar"></div></div>`;
  const p = l.proj == null ? `<span class="est">~?</span>` : l.proj > 100 ? `<span class="warn">~${pct(l.proj)}</span>` : `~${pct(l.proj)}`;
  return `<div class="v"><div class="vh"><b style="color:${c}">${n}</b><span>${pct(l.used)} &rarr; ${p} &middot; resets ${day(l.resets)}</span></div>
<div class="bar"><div class="proj" style="width:${Math.min(100, l.proj ?? l.used)}%;background:${c}"></div><div class="used" style="width:${Math.min(100, l.used)}%;background:${c}"></div><div class="now" style="left:${(l.f * 100).toFixed(1)}%"></div></div></div>`;
}).join("\n");

const cells = projects.map(p => `<div class="p">${esc(p.name)}</div>` + VENDORS.map(([v, , c]) => {
  if (!p.rows) return `<div class="c est">?</div>`;
  const s = p.rows.filter(r => r.vendor === v).reduce((a, r) => a + (r.seconds || 0), 0);
  if (!total[v] || !s) return `<div class="c dim">&ndash;</div>`;
  const share = Math.round(s / total[v] * 100);
  return `<div class="c" style="background:color-mix(in srgb,${c} ${Math.max(4, share)}%,transparent)${share >= 50 ? ";color:#fff" : ""}">${share < 1 ? "&lt;1" : share}%</div>`;
}).join("")).join("\n");

const foot = [
  ...missing.map(n => `${n} % missing`),
  ...projects.filter(p => !p.rows).map(p => `${esc(p.name)} not collected`),
  ...Object.entries(untimed).map(([v, k]) => `${k} ${v} run${k > 1 ? "s" : ""} untimed`),
].join(" &middot; ");

const html = `<!doctype html><html><head><meta charset="utf-8"><style>
:root{--text-primary:#ececec;--text-secondary:#9a9a9a;--text-warning:#f0b860;--text-danger:#ff7a6b;--surface-2:#1f1f1f;--border:rgba(255,255,255,.12)}
body{margin:0;padding:16px;background:#141414;font-family:-apple-system,system-ui,sans-serif;width:${WIDTH - 32}px}
.uc{padding:16px;border:1px solid var(--border);border-radius:16px;background:var(--surface-2);font-family:system-ui,-apple-system,sans-serif;color:var(--text-primary);box-sizing:border-box}
.uc *{box-sizing:border-box}
.uc .top{display:flex;align-items:center;gap:10px;margin-bottom:14px}
.uc .ok{width:34px;height:34px;border-radius:50%;background:#1D9E75;color:#fff;display:flex;align-items:center;justify-content:center;font-size:19px;font-weight:700;flex:none}
.uc .ok.bad{background:#D85A30}
.uc h1{font-size:19px;line-height:1.15;margin:0;font-weight:650}
.uc .sub{font-size:12px;color:var(--text-secondary);margin-top:2px}
.uc .lbl{font-size:11px;letter-spacing:.04em;text-transform:uppercase;color:var(--text-secondary);margin:0 0 8px;display:flex;justify-content:space-between}
.uc .v{margin-bottom:12px}
.uc .vh{display:flex;justify-content:space-between;align-items:baseline;font-size:13px;margin-bottom:5px}
.uc .vh b{font-weight:600}
.uc .vh span{color:var(--text-secondary);font-size:12px}
.uc .bar{position:relative;height:12px;border-radius:6px;background:var(--border)}
.uc .used{position:absolute;left:0;top:0;bottom:0;border-radius:6px}
.uc .proj{position:absolute;left:0;top:0;bottom:0;border-radius:6px;opacity:.28}
.uc .now{position:absolute;top:-3px;bottom:-3px;width:2px;background:var(--text-primary);border-radius:1px}
.uc .key{display:flex;gap:12px;font-size:11px;color:var(--text-secondary);margin:-2px 0 16px}
.uc .key i{display:inline-block;vertical-align:-1px;margin-right:4px}
.uc .grid{display:grid;grid-template-columns:78px repeat(3,1fr);gap:4px;font-size:12px}
.uc .grid .h{font-size:11px;color:var(--text-secondary);text-align:center;padding-bottom:2px}
.uc .grid .p{color:var(--text-primary);display:flex;align-items:center;overflow:hidden;white-space:nowrap}
.uc .c{height:34px;border-radius:7px;display:flex;align-items:center;justify-content:center;font-weight:600;font-size:12px;border:1px solid var(--border)}
.uc .c.dim{color:var(--text-secondary)}
.uc .foot{margin-top:12px;font-size:11px;color:var(--text-secondary);display:flex;justify-content:space-between;gap:8px}
.uc .foot span:last-child{text-align:right}
.uc .est{color:var(--text-warning)!important}
.uc .warn{color:var(--text-danger)}
</style></head><body><div class="uc">
<div class="top"><div class="ok${runsOut.length ? " bad" : ""}">${runsOut.length ? "!" : "&#10003;"}</div><div><h1>${head}</h1><div class="sub">${sub}</div></div></div>
<div class="lbl"><span>Weekly limit</span><span>used &rarr; by reset</span></div>
${bars}
<div class="key"><span><i style="width:10px;height:8px;border-radius:2px;background:var(--text-secondary)"></i>used</span><span><i style="width:10px;height:8px;border-radius:2px;background:var(--text-secondary);opacity:.3"></i>by reset</span><span><i style="width:2px;height:10px;background:var(--text-primary)"></i>today</span></div>
<div class="lbl"><span>Where it went</span><span>last 2 days</span></div>
<div class="grid"><div></div>${VENDORS.map(([, n]) => `<div class="h">${n}</div>`).join("")}
${cells}</div>
<div class="foot"><span>${now.toLocaleDateString("en-US", { weekday: "short", month: "short", day: "numeric" })}</span><span class="est">${foot}</span></div>
</div><script>document.title = Math.ceil(document.body.getBoundingClientRect().height)</script></body></html>`;

const html_ = png.replace(/\.png$/, ".html");
writeFileSync(html_, html);
const profile = mkdtempSync(join(tmpdir(), "usage-card-"));
const chrome = (...a) => execFileSync(CHROME, ["--headless=new", `--user-data-dir=${profile}`, "--no-first-run", "--hide-scrollbars", ...a, "file://" + html_], { encoding: "utf8", timeout: 60000, stdio: ["ignore", "pipe", "ignore"] });
try {
  const h = +(chrome(`--window-size=${WIDTH},1200`, "--dump-dom").match(/<title>(\d+)<\/title>/) || [])[1] || 520;
  chrome(`--window-size=${WIDTH},${h}`, "--force-device-scale-factor=2", `--screenshot=${png}`);
} finally { rmSync(profile, { recursive: true, force: true }); }
if (!existsSync(png)) throw new Error("Chrome wrote no screenshot");
console.log(JSON.stringify({ limits: Object.fromEntries(VENDORS.map(([v]) => [v, limits[v] && { used: +limits[v].used.toFixed(1), projected: limits[v].proj && +limits[v].proj.toFixed(1), resets: limits[v].resets }])), notes }));
