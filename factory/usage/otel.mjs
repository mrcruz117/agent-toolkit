#!/usr/bin/env node
// OTLP/HTTP logs receiver for Claude Code telemetry, and the per-session sums collect.mjs reads.
//   otel.mjs serve [--port 4318]   listen on 127.0.0.1; needs "Authorization: Bearer <~/.factory/otel-token>"
//   otel.mjs install               make the token if missing (never printed), add launchd job com.factory.otel
//   otel.mjs sessions [--since ISO] [--until ISO] [--prefixes 'TES|TRI'] [--project name]   print the sums as JSON
import { createServer } from "node:http";
import { readFileSync, writeFileSync, appendFileSync, existsSync, mkdirSync, readdirSync, chmodSync } from "node:fs";
import { execFileSync } from "node:child_process";
import { randomBytes, timingSafeEqual } from "node:crypto";
import { gunzipSync } from "node:zlib";
import { homedir } from "node:os";
import { join } from "node:path";
import { fileURLToPath } from "node:url";

const DIR = () => process.env.FACTORY_DIR || join(homedir(), ".factory");
export const otelDir = () => join(DIR(), "usage", "otel");
const tokenFile = () => join(DIR(), "otel-token");

// --- protobuf: just enough of opentelemetry.proto.collector.logs.v1.ExportLogsServiceRequest, decoded to the OTLP/JSON shape
function fields(buf) {
  const out = []; let i = 0;
  const varint = () => { let r = 0n, s = 0n, b; do { b = buf[i++]; r |= BigInt(b & 0x7f) << s; s += 7n; } while (b & 0x80); return r; };
  while (i < buf.length) {
    const tag = Number(varint()), f = tag >> 3, w = tag & 7;
    if (w === 0) out.push([f, varint()]);
    else if (w === 1) { out.push([f, buf.subarray(i, i + 8)]); i += 8; }
    else if (w === 2) { const n = Number(varint()); out.push([f, buf.subarray(i, i + n)]); i += n; }
    else if (w === 5) { out.push([f, buf.subarray(i, i + 4)]); i += 4; }
    else throw new Error("bad protobuf wire type " + w);
  }
  return out;
}
const str = b => Buffer.from(b).toString("utf8");
const u64 = b => Buffer.from(b).readBigUInt64LE(0).toString();
function anyValue(buf) {
  for (const [f, v] of fields(buf)) {
    if (f === 1) return { stringValue: str(v) };
    if (f === 2) return { boolValue: v !== 0n };
    if (f === 3) return { intValue: BigInt.asIntN(64, v).toString() };
    if (f === 4) return { doubleValue: Buffer.from(v).readDoubleLE(0) };
    if (f === 5) return { arrayValue: { values: fields(v).filter(x => x[0] === 1).map(x => anyValue(x[1])) } };
    if (f === 6) return { kvlistValue: { values: fields(v).filter(x => x[0] === 1).map(x => keyValue(x[1])) } };
    if (f === 7) return { bytesValue: Buffer.from(v).toString("base64") };
  }
  return {};
}
function keyValue(buf) { const kv = {}; for (const [f, v] of fields(buf)) { if (f === 1) kv.key = str(v); if (f === 2) kv.value = anyValue(v); } return kv; }
const attrsOf = buf => fields(buf).filter(x => x[0] === 1).map(x => keyValue(x[1]));
export function decodeLogsProto(buf) {
  return { resourceLogs: fields(buf).filter(x => x[0] === 1).map(([, rl]) => {
    const o = { resource: { attributes: [] }, scopeLogs: [] };
    for (const [f, v] of fields(rl)) {
      if (f === 1) o.resource.attributes = attrsOf(v);
      if (f === 2) {
        const sl = { scope: {}, logRecords: [] };
        for (const [g, w] of fields(v)) {
          if (g === 1) for (const [h, x] of fields(w)) { if (h === 1) sl.scope.name = str(x); if (h === 3) sl.scope.attributes = attrsOf(x); }
          if (g === 2) {
            const r = { attributes: [] };
            for (const [h, x] of fields(w)) {
              if (h === 1) r.timeUnixNano = u64(x);
              else if (h === 11) r.observedTimeUnixNano = u64(x);
              else if (h === 5) r.body = anyValue(x);
              else if (h === 6) r.attributes.push(keyValue(x));
              else if (h === 12) r.eventName = str(x);
            }
            sl.logRecords.push(r);
          }
        }
        o.scopeLogs.push(sl);
      }
    }
    return o;
  }) };
}

// --- OTLP/JSON shape -> one flat line per event, minus prompt text and other content
function plain(v) {
  if (!v) return null;
  if ("stringValue" in v) return v.stringValue;
  if ("intValue" in v) return Number(v.intValue);
  if ("doubleValue" in v) return Number(v.doubleValue);
  if ("boolValue" in v) return v.boolValue;
  if ("arrayValue" in v) return (v.arrayValue.values || []).map(plain);
  if ("kvlistValue" in v) return Object.fromEntries((v.kvlistValue.values || []).map(kv => [kv.key, plain(kv.value)]));
  return null;
}
const flat = list => Object.fromEntries((list || []).map(kv => [kv.key, plain(kv.value)]));
const CONTENT = new Set(["prompt", "prompt_text", "body", "tool_input", "tool_parameters", "tool_output", "output", "content", "user.email"]);
export function flatten(req) {
  const lines = [];
  for (const rl of req.resourceLogs || []) {
    const res = flat(rl.resource?.attributes);
    for (const sl of rl.scopeLogs || []) for (const r of sl.logRecords || []) {
      const a = { ...res, ...flat(r.attributes) };
      const body = plain(r.body);
      let event = r.eventName || (typeof body === "string" && body.startsWith("claude_code.") ? body : "") || (a["event.name"] ? "claude_code." + a["event.name"] : "");
      event = event.replace(/^claude_code\./, "");
      const ns = r.timeUnixNano && r.timeUnixNano !== "0" ? r.timeUnixNano : r.observedTimeUnixNano;
      const t = a["event.timestamp"] || (ns ? new Date(Number(BigInt(ns) / 1000000n)).toISOString() : new Date().toISOString());
      const line = { t, event, sid: a["ccr.session.id"] || a["session.id"] || "" };
      const prompt = a.prompt_text ?? a.prompt;
      if (typeof prompt === "string" && prompt !== "<REDACTED>") {
        line.ticket_line = [...prompt.matchAll(/^\s*Ticket:\s*([A-Z][A-Z0-9]+-\d+)/gm)].map(m => m[1]);
        line.ids = [...new Set(prompt.match(/\b[A-Z][A-Z0-9]+-\d+\b/g) || [])].slice(0, 10);
        line.prs = [...new Set([...prompt.matchAll(/github\.com\/[\w.-]+\/[\w.-]+\/pull\/(\d+)/g)].map(m => m[1]))];
      }
      for (const k of Object.keys(a)) {
        if (CONTENT.has(k)) delete a[k];
        else if (typeof a[k] === "string" && a[k].length > 300) a[k] = a[k].slice(0, 300) + "…";
      }
      line.attrs = a;
      lines.push(line);
    }
  }
  return lines;
}

// --- receiver
export function serve({ port = 4318, host = "127.0.0.1" } = {}) {
  const want = Buffer.from(readFileSync(tokenFile(), "utf8").trim());
  if (want.length < 16) throw new Error(`token in ${tokenFile()} is too short`);
  mkdirSync(otelDir(), { recursive: true });
  const authed = h => { const got = Buffer.from(String(h || "").replace(/^Bearer\s+/i, "")); return got.length === want.length && timingSafeEqual(got, want); };
  const server = createServer((req, res) => {
    const done = (code, msg) => { res.writeHead(code, { "content-type": "application/json" }); res.end(msg ? JSON.stringify({ message: msg }) : "{}"); };
    if (req.method === "GET" && req.url === "/health") return done(200);
    if (req.method !== "POST") return done(405, "POST only");
    if (!authed(req.headers.authorization)) { req.resume(); return done(401, "unauthorized"); }
    const chunks = []; let size = 0;
    req.on("data", c => { size += c.length; if (size > 16e6) { req.destroy(); } else chunks.push(c); });
    req.on("end", () => {
      const path = req.url.split("?")[0];
      if (!path.endsWith("/v1/logs")) return done(200); // metrics/traces: accepted and dropped
      try {
        let buf = Buffer.concat(chunks);
        if (/gzip/i.test(req.headers["content-encoding"] || "")) buf = gunzipSync(buf);
        const proto = /protobuf/i.test(req.headers["content-type"] || "");
        const lines = flatten(proto ? decodeLogsProto(buf) : JSON.parse(buf.toString("utf8")));
        if (lines.length) appendFileSync(join(otelDir(), new Date().toISOString().slice(0, 10) + ".jsonl"), lines.map(l => JSON.stringify(l)).join("\n") + "\n");
        if (proto) { res.writeHead(200, { "content-type": "application/x-protobuf" }); return res.end(); }
        done(200);
      } catch (e) { console.error(new Date().toISOString(), "bad request:", e.message); done(400, "bad request"); }
    });
  });
  server.listen(port, host, () => console.log(`${new Date().toISOString()} otel receiver on ${host}:${server.address().port}`));
  return server;
}

function install() {
  if (!existsSync(tokenFile())) {
    mkdirSync(DIR(), { recursive: true });
    writeFileSync(tokenFile(), randomBytes(32).toString("base64url") + "\n", { mode: 0o600 });
    console.log(`made a new token in ${tokenFile()} (not shown)`);
  }
  chmodSync(tokenFile(), 0o600);
  mkdirSync(otelDir(), { recursive: true });
  const label = "com.factory.otel", plist = join(homedir(), "Library", "LaunchAgents", label + ".plist");
  const xml = s => s.replace(/&/g, "&amp;").replace(/</g, "&lt;");
  writeFileSync(plist, `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>${label}</string>
  <key>ProgramArguments</key><array><string>${xml(process.execPath)}</string><string>${xml(fileURLToPath(import.meta.url))}</string><string>serve</string></array>
  <key>RunAtLoad</key><true/>
  <key>KeepAlive</key><true/>
  <key>StandardOutPath</key><string>${xml(join(otelDir(), "receiver.out"))}</string>
  <key>StandardErrorPath</key><string>${xml(join(otelDir(), "receiver.err"))}</string>
</dict>
</plist>
`);
  const uid = String(process.getuid());
  try { execFileSync("launchctl", ["bootout", `gui/${uid}/${label}`], { stdio: "ignore" }); } catch {}
  execFileSync("launchctl", ["bootstrap", `gui/${uid}`, plist]);
  console.log(`installed ${label}: 127.0.0.1:4318, events in ${otelDir()}/<date>.jsonl`);
}

// --- per-session sums, in the same shape as page/claude.js returns
export function sessions({ since, until, prefixes = "[A-Z][A-Z0-9]+", project } = {}) {
  const dir = otelDir();
  if (!existsSync(dir)) return { sessions: {}, unmatched: 0 };
  const lo = since ? since.getTime() : 0, hi = until ? until.getTime() : Date.now();
  const day = 86400e3, by = new Map(), seen = new Set();
  for (const f of readdirSync(dir).filter(f => /^\d{4}-\d\d-\d\d\.jsonl$/.test(f)).sort()) {
    const d = Date.parse(f.slice(0, 10) + "T00:00:00Z");
    if (d < lo - 2 * day || d > hi + day) continue;
    for (const raw of readFileSync(join(dir, f), "utf8").split("\n")) {
      if (!raw) continue;
      let e; try { e = JSON.parse(raw); } catch { continue; }
      if (!e.sid) continue;
      const a = e.attrs || {};
      const key = [e.sid, e.event, a.request_id || a.client_request_id || "", a["prompt.id"] || "", a["event.sequence"] ?? "", e.t].join("|");
      if (seen.has(key)) continue; // OTLP retries resend whole batches
      seen.add(key);
      let s = by.get(e.sid);
      if (!s) by.set(e.sid, s = { first: Infinity, last: 0, in: 0, out: 0, cached: 0, cache_write: 0, cost: 0, requests: 0, prompts: 0, lines: [], ids: [], prs: [], attrs: {} });
      const t = Date.parse(e.t);
      s.first = Math.min(s.first, t); s.last = Math.max(s.last, t);
      Object.assign(s.attrs, a);
      if (e.event === "api_request") {
        s.requests++;
        s.in += +a.input_tokens || 0; s.out += +a.output_tokens || 0;
        s.cached += +a.cache_read_tokens || 0; s.cache_write += +a.cache_creation_tokens || 0;
        s.cost += +a.cost_usd || 0;
        if (a.model) s.model = a.model;
      } else if (e.event === "user_prompt") {
        s.prompts++;
        s.lines.push(...(e.ticket_line || [])); s.ids.push(...(e.ids || [])); s.prs.push(...(e.prs || []));
      }
    }
  }
  const re = new RegExp(`^(?:${prefixes})-\\d+$`), out = {};
  let unmatched = 0;
  for (const [id, s] of by) {
    if (!s.requests || s.first < lo || s.first > hi) continue;
    const fromAttrs = [s.attrs["factory.ticket"], ...Object.values(s.attrs).filter(v => typeof v === "string" && re.test(v))];
    const tickets = [...new Set([...s.lines, ...fromAttrs, ...s.ids].filter(x => typeof x === "string" && re.test(x)))].slice(0, 3);
    const proj = s.attrs["factory.project"];
    if (project && (proj ? proj !== project : !tickets.length)) { unmatched++; continue; }
    out[id] = {
      title: "", model: s.model, created: new Date(s.first).toISOString(), seconds: (s.last - s.first) / 1000,
      in: s.in, out: s.out, cached: s.cached, cache_write: s.cache_write, cost_usd: s.cost,
      turns: s.prompts || null, requests: s.requests, tickets, prs: [...new Set(s.prs)].slice(0, 3),
      url: id.startsWith("cse_") ? "https://claude.ai/code/" + id.replace(/^cse_/, "session_") : null,
    };
  }
  return { sessions: out, unmatched };
}

if (process.argv[1] && fileURLToPath(import.meta.url) === process.argv[1]) {
  const [cmd, ...rest] = process.argv.slice(2), opt = {};
  for (let i = 0; i < rest.length; i += 2) opt[rest[i].replace(/^--/, "")] = rest[i + 1];
  if (cmd === "serve") serve({ port: +(opt.port || process.env.OTEL_PORT || 4318) });
  else if (cmd === "install") install();
  else if (cmd === "sessions") {
    const until = opt.until ? new Date(opt.until) : new Date();
    console.log(JSON.stringify(sessions({ since: opt.since ? new Date(opt.since) : new Date(until - 24 * 3600e3), until, prefixes: opt.prefixes, project: opt.project }), null, 1));
  } else { console.error("usage: otel.mjs serve [--port N] | install | sessions [--since ISO] [--until ISO] [--prefixes RE] [--project name]"); process.exit(2); }
}
