// hc 연결 확인용 시제품: node proto/hc-probe.mjs <terminal>
// 1) hc connect 로 JSON-RPC 연결, 2) hello(framed), 3) events.subscribe 스냅샷,
// 4) terminal.attach(observe: 보기만) 로 첫 화면과 출력 바이트를 받아 본다. 아무것도 입력하지 않는다.
import { spawn } from "node:child_process";

const target = process.argv[2];
if (!target) { console.error("usage: node hc-probe.mjs <terminal>"); process.exit(2); }

const hc = spawn("hc", ["connect"], { stdio: ["pipe", "pipe", "inherit"] });
let framed = false, buf = Buffer.alloc(0), nextId = 1;
const pending = new Map();
const KIND = ["DATA", "CREDIT", "CLOSE", "RESIZE", "FOCUS", "FACTS", "AUTOMATIC_INPUT", "SIZE_CONTROL"];
const stats = { frames: {}, bytes: 0, events: 0 };
let attachChannel = null, firstData = null;

function call(method, params) {
  const id = nextId++;
  const body = Buffer.from(JSON.stringify({ jsonrpc: "2.0", id, method, params }));
  // 프레임 모드의 JSON-RPC 는 채널 0 의 DATA 로 보낸다고 가정한다(시제품으로 확인할 항목).
  hc.stdin.write(framed ? frame(0, 0, body) : Buffer.concat([body, Buffer.from("\n")]));
  return new Promise((res, rej) => pending.set(id, { res, rej }));
}
function frame(channel, kind, payload) {
  const h = Buffer.alloc(9);
  h.writeUInt32LE(channel, 0); h.writeUInt8(kind, 4); h.writeUInt32LE(payload.length, 5);
  return Buffer.concat([h, payload]);
}
function onJson(text) {
  for (const line of text.split("\n")) {
    if (!line.trim()) continue;
    const msg = JSON.parse(line);
    if (msg.id && pending.has(msg.id)) {
      const p = pending.get(msg.id); pending.delete(msg.id);
      msg.error ? p.rej(msg.error) : p.res(msg.result);
    } else if (msg.method === "event") { stats.events++; console.log("event:", msg.params.type, msg.params.terminal); }
  }
}
hc.stdout.on("data", (chunk) => {
  buf = Buffer.concat([buf, chunk]);
  if (!framed) {
    const nl = buf.lastIndexOf(10);
    if (nl < 0) return;
    onJson(buf.subarray(0, nl).toString()); buf = buf.subarray(nl + 1);
    return;
  }
  while (buf.length >= 9) {
    const channel = buf.readUInt32LE(0), kind = buf.readUInt8(4), len = buf.readUInt32LE(5);
    if (buf.length < 9 + len) break;
    const payload = buf.subarray(9, 9 + len); buf = buf.subarray(9 + len);
    const k = KIND[kind] ?? kind;
    stats.frames[`${channel}:${k}`] = (stats.frames[`${channel}:${k}`] ?? 0) + 1;
    if (channel === 0 && kind === 0) onJson(payload.toString());
    else if (channel !== 0 && channel !== 1 && kind === 0) { // 응답보다 첫 화면이 먼저 올 수 있어 채널 번호를 기다리지 않는다
      stats.bytes += len; firstData ??= payload; if (payload.includes("cera-probe-ok")) stats.sawEcho = true;
      hc.stdin.write(frame(channel, 1, uint32(len))); // 받은 만큼 CREDIT 돌려주기
    }
  }
});
const uint32 = (n) => { const b = Buffer.alloc(4); b.writeUInt32LE(n); return b; };

const hello = await call("hello", { framed: true, generation: 1 });
framed = true;
console.log("hello:", JSON.stringify(hello).slice(0, 300));
const sub = await call("events.subscribe", { terminal: target });
console.log("subscribe:", JSON.stringify(sub).slice(0, 300));
const att = await call("terminal.attach", { terminal: target, cols: 120, rows: 30, observe: true, history: 20 });
attachChannel = att.channel;
console.log("attach: channel", att.channel, "size", att.terminal.cols+"x"+att.terminal.rows);
const sent = await call("terminal.send", { terminal: target, text: "echo cera-probe-ok" });
console.log("send:", JSON.stringify(sent).slice(0, 200));
setTimeout(() => {
  console.log("frames:", JSON.stringify(stats.frames), "bytes:", stats.bytes, "events:", stats.events, "sawEcho:", !!stats.sawEcho);
  if (firstData) console.log("first DATA (escaped):", JSON.stringify(firstData.toString("utf8").slice(0, 200)));
  hc.kill(); process.exit(0);
}, 3000);
