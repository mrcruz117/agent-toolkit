// node --test factory/usage/otel.test.mjs
// Sample payloads follow the OTLP logs format with Claude Code's documented event names and attributes
// (code.claude.com/docs/en/monitoring-usage): claude_code.user_prompt, claude_code.api_request, ccr.session.id.
import { test } from "node:test";
import assert from "node:assert/strict";
import { mkdtempSync, mkdirSync, writeFileSync, readFileSync, readdirSync } from "node:fs";
import { execFileSync } from "node:child_process";
import { tmpdir } from "node:os";
import { join, dirname } from "node:path";
import { fileURLToPath } from "node:url";
import { gzipSync } from "node:zlib";

const HERE = dirname(fileURLToPath(import.meta.url));
const dir = mkdtempSync(join(tmpdir(), "otel-test-"));
process.env.FACTORY_DIR = dir;
const TOKEN = "test-token-0123456789abcdef";
writeFileSync(join(dir, "otel-token"), TOKEN + "\n");
const { serve, sessions, decodeLogsProto, otelDir } = await import("./otel.mjs");

const SID = "cse_01TestSession000000000000", T0 = Date.parse("2026-12-17T10:00:00Z");
const kv = (key, v) => ({ key, value: typeof v === "number" ? (Number.isInteger(v) ? { intValue: String(v) } : { doubleValue: v }) : { stringValue: v } });
const rec = (ms, name, attrs) => ({ timeUnixNano: String(BigInt(ms) * 1000000n), body: { stringValue: "claude_code." + name },
  attributes: [kv("event.name", name), kv("event.timestamp", new Date(ms).toISOString()), ...Object.entries(attrs).map(([k, v]) => kv(k, v))] });
const payload = recs => ({ resourceLogs: [{ resource: { attributes: [kv("service.name", "claude-code"), kv("ccr.session.id", SID), kv("session.id", "local-uuid-1"), kv("user.email", "x@example.com")] },
  scopeLogs: [{ scope: { name: "com.anthropic.claude_code.events" }, logRecords: recs }] }] });

const batch1 = payload([
  rec(T0, "user_prompt", { "event.sequence": 1, "prompt.id": "p1", prompt_length: 60, prompt: "Ticket: TES-42\nBuild the thing. See TES-7 and https://github.com/o/r/pull/77" }),
  rec(T0 + 5000, "api_request", { "event.sequence": 2, request_id: "req_1", model: "claude-opus-5-5", input_tokens: 10, output_tokens: 200, cache_read_tokens: 5000, cache_creation_tokens: 300, cost_usd: 0.25, duration_ms: 4000 }),
]);
const batch2 = payload([
  rec(T0 + 60000, "api_request", { "event.sequence": 3, request_id: "req_2", model: "claude-opus-5-5", input_tokens: 5, output_tokens: 100, cache_read_tokens: 6000, cache_creation_tokens: 0, cost_usd: 0.5, duration_ms: 3000 }),
  rec(T0 + 90000, "user_prompt", { "event.sequence": 4, "prompt.id": "p2", prompt_length: 5, prompt: "<REDACTED>" }),
]);

// minimal protobuf encoder, the test's own (independent of the decoder under test)
const vint = n => { n = BigInt(n); const b = []; do { let x = Number(n & 0x7fn); n >>= 7n; if (n) x |= 0x80; b.push(x); } while (n); return Buffer.from(b); };
const ld = (f, buf) => Buffer.concat([vint((f << 3) | 2), vint(buf.length), buf]);
const s = (f, x) => ld(f, Buffer.from(x, "utf8"));
const fx64 = (f, n) => { const b = Buffer.alloc(8); b.writeBigUInt64LE(BigInt(n)); return Buffer.concat([vint((f << 3) | 1), b]); };
const dbl = (f, n) => { const b = Buffer.alloc(8); b.writeDoubleLE(n); return Buffer.concat([vint((f << 3) | 1), b]); };
const anyv = v => "stringValue" in v ? s(1, v.stringValue) : "intValue" in v ? Buffer.concat([vint(3 << 3), vint(v.intValue)]) : dbl(4, v.doubleValue);
const kvp = a => Buffer.concat([s(1, a.key), ld(2, anyv(a.value))]);
const encode = p => Buffer.concat(p.resourceLogs.map(rl => ld(1, Buffer.concat([
  ld(1, Buffer.concat(rl.resource.attributes.map(a => ld(1, kvp(a))))),
  ...rl.scopeLogs.map(sl => ld(2, Buffer.concat([ld(1, s(1, sl.scope.name)),
    ...sl.logRecords.map(r => ld(2, Buffer.concat([fx64(1, r.timeUnixNano), ld(5, anyv(r.body)), ...r.attributes.map(a => ld(6, kvp(a)))])))])))]))));

test("protobuf decoder matches the JSON form", () => {
  assert.deepEqual(decodeLogsProto(encode(batch2)), JSON.parse(JSON.stringify({ resourceLogs: batch2.resourceLogs.map(rl => ({ ...rl, scopeLogs: rl.scopeLogs.map(sl => ({ scope: { name: sl.scope.name }, logRecords: sl.logRecords.map(r => ({ attributes: r.attributes, timeUnixNano: r.timeUnixNano, body: r.body })) })) })) })));
});

test("receiver: token, JSON, protobuf, gzip, retries; aggregation per session", async () => {
  const server = serve({ port: 0 });
  await new Promise(r => server.once("listening", r));
  const url = `http://127.0.0.1:${server.address().port}/v1/logs`;
  const post = (body, headers) => fetch(url, { method: "POST", body, headers });
  const auth = { authorization: "Bearer " + TOKEN };
  try {
    assert.equal((await post(JSON.stringify(batch1), { "content-type": "application/json" })).status, 401);
    assert.equal((await post(JSON.stringify(batch1), { "content-type": "application/json", authorization: "Bearer wrong-token-0123456789ab" })).status, 401);
    assert.equal((await post(JSON.stringify(batch1), { "content-type": "application/json", ...auth })).status, 200);
    assert.equal((await post(JSON.stringify(batch1), { "content-type": "application/json", ...auth })).status, 200); // exporter retry: same batch twice
    assert.equal((await post(gzipSync(encode(batch2)), { "content-type": "application/x-protobuf", "content-encoding": "gzip", ...auth })).status, 200);
    assert.equal((await post("{}", { "content-type": "application/json", ...auth })).status, 200);
    assert.equal((await fetch(url.replace("logs", "metrics"), { method: "POST", body: "x", headers: auth })).status, 200);
    assert.equal((await post("not json", { "content-type": "application/json", ...auth })).status, 400);
  } finally { server.close(); }

  const files = readdirSync(otelDir()).filter(f => f.endsWith(".jsonl"));
  assert.equal(files.length, 1);
  const text = readFileSync(join(otelDir(), files[0]), "utf8");
  assert.equal(text.trim().split("\n").length, 6);
  assert.ok(!text.includes("Build the thing") && !text.includes("x@example.com") && !text.includes(TOKEN), "no prompt text, email or token on disk");

  const since = new Date(T0 - 3600e3), until = new Date(T0 + 3600e3);
  const { sessions: got, unmatched } = sessions({ since, until, prefixes: "TES|TRI", project: "setup-lab" });
  assert.equal(unmatched, 0);
  assert.deepEqual(got[SID], {
    title: "", model: "claude-opus-5-5", created: new Date(T0).toISOString(), seconds: 90,
    in: 15, out: 300, cached: 11000, cache_write: 300, cost_usd: 0.75, turns: 2, requests: 2,
    tickets: ["TES-42", "TES-7"], prs: ["77"], url: "https://claude.ai/code/session_01TestSession000000000000",
  });
  assert.equal(Object.keys(sessions({ since, until, prefixes: "ZZZ", project: "other" }).sessions).length, 0);

  // collect.mjs: the telemetry session becomes a Claude row, with no browser and no Chrome file
  writeFileSync(join(dir, "factory-setup-lab.log"), "");
  const out = JSON.parse(execFileSync("node", [join(HERE, "collect.mjs"), "setup-lab", "--since", since.toISOString(), "--until", until.toISOString(),
    "--channel", "chan_x", "--prefixes", "TES|TRI", "--json"], { env: { ...process.env, FACTORY_DIR: dir } }));
  assert.deepEqual(out.notes, []);
  const row = out.rows[0];
  assert.deepEqual({ ...row }, { at: new Date(T0).toISOString(), vendor: "claude", role: "session", ticket: "TES-42", pr: "77", id: SID, seconds: 90,
    in: 15, out: 300, cached: 11000, steps: 2, cost: "$0.75 eq", url: "https://claude.ai/code/session_01TestSession000000000000", result: "" });

  // Chrome file: fills the title for the same id, and adds a session telemetry lacks (with a note)
  const chrome = join(dir, "chrome.json");
  writeFileSync(chrome, JSON.stringify({ [SID]: { title: "Build the thing", created: new Date(T0).toISOString(), cost_usd: 9, in: 1, out: 1, cached: 1, turns: 1, tickets: ["TES-42"], prs: [] },
    cse_old: { title: "Old one", created: new Date(T0 - 60e3).toISOString(), cost_usd: 1, in: 1, out: 2, cached: 3, turns: 1, tickets: ["TES-1"], prs: [], url: "u" } }));
  const both = JSON.parse(execFileSync("node", [join(HERE, "collect.mjs"), "setup-lab", "--since", since.toISOString(), "--until", until.toISOString(),
    "--channel", "chan_x", "--prefixes", "TES|TRI", "--claude", chrome, "--json"], { env: { ...process.env, FACTORY_DIR: dir } }));
  assert.deepEqual(both.rows.map(r => [r.id, r.cost, r.result]), [["cse_old", "$1.00 eq", "Old one"], [SID, "$0.75 eq", "Build the thing"]]);
  assert.deepEqual(both.notes, ["claude: 1 sessions from the Chrome file only (no telemetry)"]);
});
