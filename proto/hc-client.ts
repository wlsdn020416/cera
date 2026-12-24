// hc(herdr-core) 클라이언트. hc 프로토콜을 아는 유일한 모듈이다.
// `hc connect` 자식 프로세스의 표준 입출력으로 JSON-RPC 2.0을 주고받고, hello 뒤에 프레임 모드로 바꾼다.
// 프레임: [channel u32 LE][kind u8][len u32 LE][payload]. 채널 0은 RPC, 그 밖의 채널은 이벤트 구독과 터미널 스트림.
import { spawn, type ChildProcessWithoutNullStreams } from "node:child_process";
import { EventEmitter } from "node:events";

export const Kind = { DATA: 0, CREDIT: 1, CLOSE: 2, RESIZE: 3, FOCUS: 4, FACTS: 5, AUTOMATIC_INPUT: 6, SIZE_CONTROL: 7 } as const;

export interface HcEvent { seq: number; type: string; terminal?: string; data?: any }
export interface TerminalInfo { address: string; name?: string | null; agent?: string; status?: string | null; state: string; turn: number; cwd?: string; labels?: Record<string, string>; cols?: number; rows?: number; parent?: string | null; [k: string]: any }
export interface SendResult { started: boolean | null; status: string | null; turn: number }

export class HcError extends Error {
  code: number; kind?: string; hint?: string;
  constructor(e: { code: number; message: string; data?: { kind?: string; hint?: string } }) {
    super(e.message); this.code = e.code; this.kind = e.data?.kind; this.hint = e.data?.hint;
  }
}

/** 터미널 하나의 보기 전용 스트림. "data"(Buffer), "close" 이벤트를 낸다. */
export class TermStream extends EventEmitter {
  constructor(readonly channel: number, readonly info: TerminalInfo, private readonly hc: HcClient) { super(); }
  close() { this.hc.closeChannel(this.channel); }
}

export function frame(channel: number, kind: number, payload: Buffer): Buffer {
  const h = Buffer.alloc(9);
  h.writeUInt32LE(channel, 0); h.writeUInt8(kind, 4); h.writeUInt32LE(payload.length, 5);
  return Buffer.concat([h, payload]);
}

/** 쪼개지거나 붙어서 온 바이트를 프레임 단위로 잘라 준다. 시험하기 쉽게 따로 둔다. */
export class FrameReader {
  private buf = Buffer.alloc(0);
  push(chunk: Buffer): { channel: number; kind: number; payload: Buffer }[] {
    this.buf = this.buf.length ? Buffer.concat([this.buf, chunk]) : chunk;
    const out = [];
    while (this.buf.length >= 9) {
      const len = this.buf.readUInt32LE(5);
      if (this.buf.length < 9 + len) break;
      out.push({ channel: this.buf.readUInt32LE(0), kind: this.buf.readUInt8(4), payload: this.buf.subarray(9, 9 + len) });
      this.buf = this.buf.subarray(9 + len);
    }
    return out;
  }
}

type Pending = { resolve: (v: any) => void; reject: (e: Error) => void };

export class HcClient extends EventEmitter {
  private proc?: ChildProcessWithoutNullStreams;
  private framed = false;
  private lineBuf = "";
  private reader = new FrameReader();
  private nextId = 1;
  private pending = new Map<number, Pending>();
  private streams = new Map<number, TermStream>();
  private eventChannels = new Set<number>();
  private early = new Map<number, Buffer[]>(); // 응답보다 먼저 온 채널 데이터
  private jsonBuf = new Map<number, string>();
  hello: any;

  constructor(private readonly opts: { hcPath?: string; session?: string; machineSsh?: string } = {}) { super(); }

  async connect(): Promise<any> {
    const args = ["connect", ...(this.opts.session ? ["--session", this.opts.session] : [])];
    this.proc = this.opts.machineSsh
      ? spawn("ssh", [this.opts.machineSsh, "hc", ...args])
      : spawn(this.opts.hcPath ?? "hc", args, { windowsHide: true });
    this.proc.stdout.on("data", (c: Buffer) => this.onData(c));
    this.proc.on("exit", (code) => {
      for (const p of this.pending.values()) p.reject(new Error(`hc connect exited (${code})`));
      this.pending.clear();
      for (const s of this.streams.values()) s.emit("close");
      this.emit("close", code);
    });
    this.hello = await this.call("hello", { framed: true, generation: 1 });
    return this.hello;
  }

  close() { this.proc?.kill(); }

  call<T = any>(method: string, params: Record<string, unknown> = {}): Promise<T> {
    if (!this.proc) return Promise.reject(new Error("not connected"));
    const id = this.nextId++;
    const body = Buffer.from(JSON.stringify({ jsonrpc: "2.0", id, method, params }));
    const p = new Promise<T>((resolve, reject) => this.pending.set(id, { resolve, reject }));
    this.proc.stdin.write(this.framed ? frame(0, Kind.DATA, body) : Buffer.concat([body, Buffer.from("\n")]));
    if (method === "hello" && params.framed) this.framed = true; // 응답 뒤부터 프레임이지만 다음 요청은 응답 뒤에 나간다
    return p;
  }

  // ---- 자주 쓰는 메서드 ----
  list(all = false): Promise<TerminalInfo[]> { return this.call("terminal.list", all ? { all } : {}).then((r: any) => r.terminals ?? r); }
  get(terminal: string): Promise<TerminalInfo> { return this.call("terminal.get", { terminal }); }
  send(terminal: string, text: string, opts: { if?: "idle" | "working" } = {}): Promise<SendResult> {
    return this.call("terminal.send", { terminal, text, ...opts });
  }
  keys(terminal: string, keys: string[]): Promise<any> { return this.call("terminal.keys", { terminal, keys }); }
  read(terminal: string, lines = 0): Promise<any> { return this.call("terminal.read", { terminal, lines }); }
  run(params: Record<string, unknown>): Promise<TerminalInfo> { return this.call("terminal.run", params); }
  fileRead(path: string, on?: string): Promise<any> { return this.call("file.read", { path, ...(on ? { on } : {}) }); }
  exec(argv: string[], cwd: string, on?: string): Promise<any> { return this.call("machine.exec", { argv, cwd, ...(on ? { on } : {}) }); }

  /** 이벤트 구독. 스냅샷을 돌려주고, 이후 "event"로 HcEvent를 낸다. */
  async subscribe(filter: { terminal?: string; labels?: Record<string, string>; children_of?: string } = {}) {
    const r: any = await this.call("events.subscribe", filter);
    if (typeof r.channel === "number") { this.eventChannels.add(r.channel); this.flushEarly(r.channel); }
    return r;
  }

  /** 보기 전용으로 터미널에 붙는다(입력·크기 변경 없음). */
  async attach(terminal: string, opts: { history?: number; cols?: number; rows?: number } = {}): Promise<TermStream> {
    const r: any = await this.call("terminal.attach", { terminal, observe: true, cols: opts.cols ?? 120, rows: opts.rows ?? 40, history: opts.history ?? 200 });
    const s = new TermStream(r.channel, r.terminal, this);
    this.streams.set(r.channel, s);
    setImmediate(() => this.flushEarly(r.channel)); // 호출한 쪽이 리스너를 붙인 뒤에 보낸다
    return s;
  }

  closeChannel(channel: number) {
    this.proc?.stdin.write(frame(channel, Kind.CLOSE, Buffer.alloc(0)));
    this.streams.delete(channel); this.eventChannels.delete(channel);
  }

  // ---- 수신 ----
  private gotHello = false;
  private onData(chunk: Buffer) {
    if (this.gotHello) return this.onFrames(chunk);
    // hello 응답 한 줄까지는 줄 단위 JSON, 그 뒤의 바이트는 프레임
    const nl = chunk.indexOf(10);
    if (nl < 0) { this.lineBuf += chunk.toString("utf8"); return; }
    const line = this.lineBuf + chunk.subarray(0, nl).toString("utf8");
    this.lineBuf = "";
    this.gotHello = true;
    this.onJson(line);
    if (chunk.length > nl + 1) this.onFrames(chunk.subarray(nl + 1));
  }

  private onFrames(chunk: Buffer) {
    for (const f of this.reader.push(chunk)) {
      if (f.channel === 0) { if (f.kind === Kind.DATA) this.onJsonLines(0, f.payload); continue; }
      if (f.kind === Kind.CLOSE) { this.streams.get(f.channel)?.emit("close"); this.streams.delete(f.channel); continue; }
      if (f.kind !== Kind.DATA) continue;
      const stream = this.streams.get(f.channel);
      if (stream) { stream.emit("data", Buffer.from(f.payload)); this.credit(f.channel, f.payload.length); }
      else if (this.eventChannels.has(f.channel)) this.onJsonLines(f.channel, f.payload);
      else { const q = this.early.get(f.channel) ?? []; q.push(Buffer.from(f.payload)); this.early.set(f.channel, q); }
    }
  }

  private flushEarly(channel: number) {
    const q = this.early.get(channel); if (!q) return;
    this.early.delete(channel);
    for (const p of q) {
      const s = this.streams.get(channel);
      if (s) { s.emit("data", p); this.credit(channel, p.length); }
      else if (this.eventChannels.has(channel)) this.onJsonLines(channel, p);
    }
  }

  private credit(channel: number, n: number) {
    const b = Buffer.alloc(4); b.writeUInt32LE(n);
    this.proc?.stdin.write(frame(channel, Kind.CREDIT, b));
  }

  private onJsonLines(channel: number, payload: Buffer) {
    const text = (this.jsonBuf.get(channel) ?? "") + payload.toString("utf8");
    const lines = text.split("\n");
    const last = lines.pop() ?? "";
    // 줄바꿈 없이 끝난 한 덩어리도 완전한 JSON이면 바로 처리한다
    if (last.trim()) { try { JSON.parse(last); lines.push(last); this.jsonBuf.delete(channel); } catch { this.jsonBuf.set(channel, last); } }
    else this.jsonBuf.delete(channel);
    for (const l of lines) if (l.trim()) this.onJson(l);
  }

  private onJson(line: string) {
    let msg: any;
    try { msg = JSON.parse(line); } catch { return; }
    if (msg.id != null && this.pending.has(msg.id)) {
      const p = this.pending.get(msg.id)!; this.pending.delete(msg.id);
      msg.error ? p.reject(new HcError(msg.error)) : p.resolve(msg.result);
    } else if (msg.method === "event") this.emit("event", msg.params as HcEvent);
    else if (msg.method === "missed") this.emit("missed", msg.params);
    else if (msg.method === "heartbeat") this.emit("heartbeat", msg.params);
  }
}
