#!/usr/bin/env node
import { readFileSync, readdirSync, existsSync, mkdirSync, rmSync } from "node:fs";
import { spawn } from "node:child_process";
import { homedir } from "node:os";
import { join, dirname } from "node:path";
import { fileURLToPath } from "node:url";
import { sessions as otelSessions } from "./otel.mjs";

const HERE = dirname(fileURLToPath(import.meta.url));
const DIR = process.env.FACTORY_DIR || join(homedir(), ".factory");
const PROFILE = process.env.USAGE_PROFILE || join(DIR, "chrome-usage");
const CHROME = process.env.CHROME || "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome";
const ORIGINS = { antigravity: "https://antigravity.google.com/remote", codex: "https://chatgpt.com/codex", claude: "https://claude.ai/code" };

const USAGE = `usage: collect.mjs <name> [--since ISO] [--until ISO] [--channel chan_...] [--prefixes 'TES|TRI'] [--json] [--show]
         [--plan | --results file.json] [--claude file.json] [--no-otel]
       collect.mjs --login`;

const argv = process.argv.slice(2), opt = {}, pos = [];
for (let i = 0; i < argv.length; i++) {
  const a = argv[i];
  if (!a.startsWith("--")) pos.push(a);
  else if (["--json", "--show", "--login", "--plan", "--no-otel"].includes(a)) opt[a.slice(2)] = true;
  else opt[a.slice(2)] = argv[++i];
}
const page = name => readFileSync(join(HERE, "page", name + ".js"), "utf8").trim();

if (opt.login) {
  mkdirSync(PROFILE, { recursive: true });
  spawn(CHROME, [`--user-data-dir=${PROFILE}`, "--no-first-run", ...Object.values(ORIGINS)], { detached: true, stdio: "ignore" }).unref();
  console.log(`Sign in on the three tabs, then quit that Chrome window. Profile: ${PROFILE}`);
  process.exit(0);
}
if (pos.length !== 1) { console.error(USAGE); process.exit(2); }

const NAME = pos[0];
const until = opt.until ? new Date(opt.until) : new Date();
const since = opt.since ? new Date(opt.since) : new Date(until - 24 * 3600e3);
const inWin = t => t >= since && t <= until;

function gateRuns() {
  const f = join(DIR, `factory-${NAME}.log`);
  if (!existsSync(f)) throw new Error(`no gate log ${f}`);
  const runs = [], open = new Map();
  for (const line of readFileSync(f, "utf8").split("\n")) {
    let m;
    const at = new Date(line.slice(0, 20));
    if (!inWin(at)) continue;
    if ((m = line.match(/^\S+ #(\d+) review start round (\d+) (\w+) ticket (\S+)/))) {
      open.set(m[1] + m[3], { at, vendor: "codex", role: `review r${m[2]}`, pr: m[1], ticket: m[4] });
    } else if ((m = line.match(/^\S+ #(\d+) review end (\w+) (\d+)s (.*)$/))) {
      const r = open.get(m[1] + m[2]); if (r) { r.seconds = +m[3]; r.result = m[4].replace("VERDICT: ", ""); }
    } else if ((m = line.match(/^\S+ #(\d+) review (?:meta|tokens) (\w+) thread=(\S+)/))) {
      const r = open.get(m[1] + m[2]); if (r) { r.id = m[3]; if (line.endsWith(" by=gemini")) r.vendor = "gemini"; runs.push(r); open.delete(m[1] + m[2]); }
    } else if ((m = line.match(/^\S+ (\S+) (build|#(\d+) fix): (codex|gemini) dispatched run=(\S+)(?: log=(\S+))?/))) {
      runs.push({ at, vendor: m[4], role: m[3] ? "fix" : "build", pr: m[3] || "", ticket: m[1], id: m[5], log: m[6] });
    }
  }
  return runs;
}

function cliAnchor(run) {
  const runsDir = join(DIR, "runs");
  const files = run.log ? [run.log + (run.log.endsWith(".log") ? "" : ".log")] : existsSync(runsDir) ? readdirSync(runsDir).filter(f => f.endsWith(".log")) : [];
  for (const f of files) {
    const p = join(runsDir, f);
    if (!existsSync(p)) continue;
    const s = readFileSync(p, "utf8");
    if (!s.includes(`Created conversation ${run.id}`)) continue;
    const year = (f.match(/-(\d{4})\d{4}-\d{6}\.log$/) || [])[1] || String(run.at.getUTCFullYear());
    const t = s.match(/^I(\d\d)(\d\d) (\d\d):(\d\d):(\d\d)\.(\d{3})\d*\s+\d+ cascade\.go:\d+\] cloudproxy: starting/m)
      || s.match(new RegExp(`^I(\\d\\d)(\\d\\d) (\\d\\d):(\\d\\d):(\\d\\d)\\.(\\d{3})\\d*\\s.*Created conversation ${run.id}`, "m"));
    const proj = s.match(/Using cloud project "[^"]*" \(id=([0-9a-f-]+)\)/);
    if (!t) return null;
    const [, mo, d, h, mi, se, ms] = t.map(Number);
    return { cli: run.id, at: new Date(+year, mo - 1, d, h, mi, se, ms).getTime(), project: proj?.[1] };
  }
  return null;
}

async function browser() {
  mkdirSync(PROFILE, { recursive: true });
  rmSync(join(PROFILE, "DevToolsActivePort"), { force: true });
  const args = [`--user-data-dir=${PROFILE}`, "--remote-debugging-port=0", "--no-first-run", "--no-default-browser-check", "--window-size=900,700", "about:blank"];
  if (!opt.show) args.unshift("--headless=new");
  const proc = spawn(CHROME, args, { stdio: "ignore" });
  let port;
  for (let i = 0; i < 100 && !port; i++) {
    await new Promise(r => setTimeout(r, 200));
    try { port = readFileSync(join(PROFILE, "DevToolsActivePort"), "utf8").split("\n"); } catch {}
  }
  if (!port) { proc.kill(); throw new Error("Chrome did not start (is the usage profile open in another Chrome? quit it)"); }
  const ws = new WebSocket(`ws://127.0.0.1:${port[0]}${port[1]}`);
  await new Promise((ok, bad) => { ws.onopen = ok; ws.onerror = bad; });
  let seq = 0; const pending = new Map(), waiters = [];
  ws.onmessage = ev => {
    const m = JSON.parse(ev.data);
    if (m.id && pending.has(m.id)) { const [ok, bad] = pending.get(m.id); pending.delete(m.id); m.error ? bad(new Error(m.error.message)) : ok(m.result); }
    else if (m.method) for (const w of [...waiters]) if (w.method === m.method && w.sessionId === m.sessionId) { waiters.splice(waiters.indexOf(w), 1); w.ok(m.params); }
  };
  const send = (method, params = {}, sessionId) => new Promise((ok, bad) => { const id = ++seq; pending.set(id, [ok, bad]); ws.send(JSON.stringify({ id, method, params, sessionId })); });
  const once = (method, sessionId, ms = 45000) => new Promise((ok, bad) => {
    const t = setTimeout(() => bad(new Error(method + " timeout")), ms);
    waiters.push({ method, sessionId, ok: v => { clearTimeout(t); ok(v); } });
  });
  return {
    async eval(url, fn, arg) {
      const { targetId } = await send("Target.createTarget", { url: "about:blank" });
      const { sessionId } = await send("Target.attachToTarget", { targetId, flatten: true });
      await send("Page.enable", {}, sessionId);
      const loaded = once("Page.loadEventFired", sessionId);
      await send("Page.navigate", { url }, sessionId);
      await loaded.catch(() => {});
      const r = await send("Runtime.evaluate", { expression: `(${fn})(${JSON.stringify(arg)})`, awaitPromise: true, returnByValue: true, timeout: 600000 }, sessionId);
      await send("Target.closeTarget", { targetId });
      if (r.exceptionDetails) throw new Error(r.exceptionDetails.exception?.description?.split("\n")[0] || r.exceptionDetails.text);
      return r.result.value;
    },
    async close() { await send("Browser.close").catch(() => {}); ws.close(); proc.kill(); },
  };
}

const fmtS = s => s == null ? "" : s >= 3600 ? `${(s / 3600).toFixed(1)}h` : s >= 60 ? `${Math.floor(s / 60)}m${String(Math.round(s % 60)).padStart(2, "0")}s` : `${Math.round(s)}s`;
const fmtK = n => n == null ? "" : n >= 1e6 ? `${(n / 1e6).toFixed(1)}M` : n >= 1e3 ? `${Math.round(n / 1e3)}k` : String(n);
const hhmm = d => d.toISOString().slice(11, 16);

async function main() {
  const runs = gateRuns();
  const gem = runs.filter(r => r.vendor === "gemini").map(r => ({ r, a: cliAnchor(r) }));
  const cx = runs.filter(r => r.vendor === "codex");
  const notes = [];
  const args = {};
  if (gem.some(g => g.a)) args.antigravity = { runs: gem.filter(g => g.a).map(g => g.a) };
  if (cx.length) args.codex = { threads: cx.map(r => r.id) };
  if (opt.channel) args.claude = { channel: opt.channel, since: since.toISOString(), until: until.toISOString(), prefixes: opt.prefixes };
  if (opt.plan) { console.log(JSON.stringify(Object.fromEntries(Object.entries(args).map(([v, a]) => [v, { origin: ORIGINS[v], expression: `(${page(v)})(${JSON.stringify(a)})` }])), null, 1)); return; }
  const got = {};
  if (opt.claude) { got.claude = JSON.parse(readFileSync(opt.claude, "utf8")); delete args.claude; }
  // Claude: telemetry from ~/.factory/usage/otel first; the Chrome file (or page) fills sessions it lacks and titles
  const tel = opt["no-otel"] ? { sessions: {} } : otelSessions({ since, until, prefixes: opt.prefixes, project: NAME });
  const nTel = Object.keys(tel.sessions).length;
  if (nTel) delete args.claude;
  if (tel.unmatched) notes.push(`claude telemetry: ${tel.unmatched} sessions with no factory.project or ticket for ${NAME}`);
  if (opt.results) Object.assign(got, JSON.parse(readFileSync(opt.results, "utf8")));
  else if (Object.keys(args).length) {
    const b = await browser();
    try {
      for (const [v, a] of Object.entries(args)) {
        try { got[v] = await b.eval(ORIGINS[v], page(v), a); } catch (e) { notes.push(`${v}: ${e.message}`); }
      }
    } finally { await b.close(); }
  }
  const ag = got.antigravity || {}, cu = got.codex || {}, chromeCl = got.claude || {};
  const cl = { ...chromeCl };
  for (const [id, s] of Object.entries(tel.sessions)) cl[id] = { ...s, title: chromeCl[id]?.title || s.title, url: s.url || chromeCl[id]?.url };
  const chromeOnly = nTel ? Object.keys(chromeCl).filter(id => !tel.sessions[id] && inWin(new Date(chromeCl[id].created))).length : 0;
  if (chromeOnly) notes.push(`claude: ${chromeOnly} sessions from the Chrome file only (no telemetry)`);
  const rows = [];
  const prOf = Object.fromEntries(runs.filter(r => r.pr && r.ticket).map(r => [r.ticket, r.pr]));
  for (const r of runs) r.pr ||= prOf[r.ticket] || "";
  for (const r of cx) {
    const u = cu[r.id] || {};
    rows.push({ ...r, cost: u.weekly_pct != null ? `${u.weekly_pct}% wk` : u.status ? "pending" : "", url: `https://chatgpt.com/local/${r.id}` });
  }
  for (const { r, a } of gem) {
    const u = ag[r.id];
    if (!a && !r.role.startsWith("review")) notes.push(`gemini ${r.id.slice(0, 8)}: no CLI log in ${DIR}/runs`);
    else if (a && !u && got.antigravity) notes.push(`gemini ${r.id.slice(0, 8)}: no web conversation matched`);
    rows.push({ ...r, at: u?.started ? new Date(u.started) : r.at, web: u?.web, seconds: u?.seconds ?? r.seconds, in: u?.in, out: u?.out, cached: u?.cached, steps: u?.steps, url: u?.url || (u?.web && `https://antigravity.google.com/remote/${u.web}?project=${a.project}`), result: u?.title || r.result || "" });
  }
  for (const [id, s] of Object.entries(cl)) {
    if (!inWin(new Date(s.created))) continue;
    const ticket = s.tickets?.[0] || "";
    rows.push({ at: new Date(s.created), vendor: "claude", role: "session", ticket, pr: s.prs?.[0] || prOf[ticket] || "", id, seconds: s.seconds,
      in: s.in, out: s.out, cached: s.cached, steps: s.turns, cost: `$${s.cost_usd.toFixed(2)} eq`, url: s.url, result: s.title });
  }
  rows.sort((x, y) => x.at - y.at);
  if (opt.json) { console.log(JSON.stringify({ name: NAME, since, until, rows, notes }, null, 1)); return; }
  const out = [`### Runs: ${NAME}, ${since.toISOString().slice(0, 16)}Z to ${until.toISOString().slice(0, 16)}Z`, "",
    "| UTC | ticket | PR | role | vendor | run | wall | in / out / cached | steps | cost | result |", "|---|---|---|---|---|---|---|---|---|---|---|"];
  for (const r of rows) {
    const tok = r.in == null ? "n/a" : `${fmtK(r.in)} / ${fmtK(r.out)} / ${fmtK(r.cached)}`;
    const short = r.vendor === "claude" ? r.id.slice(-8) : (r.web || r.id).slice(0, 8);
    const run = r.url ? `[${short}](${r.url})` : short;
    out.push(`| ${hhmm(r.at)} | ${r.ticket} | ${r.pr ? "#" + r.pr : ""} | ${r.role} | ${r.vendor} | ${run} | ${fmtS(r.seconds)} | ${tok} | ${r.steps ?? ""} | ${r.cost || ""} | ${String(r.result || "").replace(/\|/g, "/").slice(0, 40)} |`);
  }
  const by = {};
  for (const r of rows) { const k = r.vendor; by[k] ||= { n: 0, s: 0, out: 0 }; by[k].n++; by[k].s += r.seconds || 0; by[k].out += r.out || 0; }
  out.push("", Object.entries(by).map(([k, v]) => `${k}: ${v.n} runs, ${fmtS(v.s)}${v.out ? `, ${fmtK(v.out)} out` : ""}`).join("; "));
  if (notes.length) out.push("", ...notes.map(n => `- ${n}`));
  console.log(out.join("\n"));
}

main().catch(e => { console.error(e.message); process.exit(1); });
