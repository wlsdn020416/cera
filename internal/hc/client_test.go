package hc

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"testing"
	"time"
)

func TestFrameReaderSplitAndMerged(t *testing.T) {
	a := Frame{Channel: 2, Kind: KindData, Payload: []byte("hello")}.Encode()
	b := Frame{Channel: 0, Kind: KindData, Payload: []byte(`{"x":1}`)}.Encode()
	all := append(append([]byte{}, a...), b...)
	var r FrameReader
	var got []Frame
	for i := 0; i < len(all); i += 3 { // 3바이트씩 쪼개서 넣는다
		end := min(i+3, len(all))
		fs, err := r.Push(all[i:end])
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, fs...)
	}
	if len(got) != 2 || string(got[0].Payload) != "hello" || got[0].Channel != 2 || got[1].Channel != 0 {
		t.Fatalf("frames = %+v", got)
	}
}

func TestFrameReaderRejectsHugePayload(t *testing.T) {
	h := make([]byte, headerLen)
	binary.LittleEndian.PutUint32(h[5:9], maxPayload+1)
	var r FrameReader
	if _, err := r.Push(h); err == nil {
		t.Fatal("want error")
	}
}

// fakeHC는 hc connect 흉내를 낸다: 첫 줄 hello에 줄로 답하고, 그 뒤로는 프레임으로 주고받는다.
type fakeHC struct {
	t       *testing.T
	in      *bufio.Reader // 클라이언트가 쓴 것
	out     io.Writer     // 클라이언트가 읽을 것
	credits chan int
	calls   chan rpcMessage
}

func startFake(t *testing.T) (*Client, *fakeHC) {
	cr, fw := io.Pipe() // fake → client
	fr, cw := io.Pipe() // client → fake
	f := &fakeHC{t: t, in: bufio.NewReader(fr), out: fw, credits: make(chan int, 64), calls: make(chan rpcMessage, 16)}
	c := newClient(cr, cw)
	t.Cleanup(func() { c.Close(); fw.Close(); fr.Close() })
	return c, f
}

func (f *fakeHC) readHello() uint64 {
	line, err := f.in.ReadBytes('\n')
	if err != nil {
		f.t.Fatal(err)
	}
	var m rpcMessage
	if err := json.Unmarshal(line, &m); err != nil || m.Method != "hello" {
		f.t.Fatalf("hello line = %s", line)
	}
	return *m.ID
}

func (f *fakeHC) replyLine(id uint64, result string) {
	io.WriteString(f.out, `{"jsonrpc":"2.0","id":`+itoa(id)+`,"result":`+result+"}\n")
}

func (f *fakeHC) sendFrame(ch uint32, kind byte, p string) {
	f.out.Write(Frame{Channel: ch, Kind: kind, Payload: []byte(p)}.Encode())
}

func (f *fakeHC) reply(id uint64, result string) {
	f.sendFrame(0, KindData, `{"jsonrpc":"2.0","id":`+itoa(id)+`,"result":`+result+"}\n")
}

// drain은 hello 뒤로 클라이언트가 쓰는 프레임을 계속 읽는다. 실제 hc처럼 쓰는 쪽이 막히지 않게 한다.
func (f *fakeHC) drain() {
	for {
		h := make([]byte, headerLen)
		if _, err := io.ReadFull(f.in, h); err != nil {
			return
		}
		p := make([]byte, binary.LittleEndian.Uint32(h[5:9]))
		if _, err := io.ReadFull(f.in, p); err != nil {
			return
		}
		switch h[4] {
		case KindCredit:
			f.credits <- int(binary.LittleEndian.Uint32(p))
		case KindData:
			var m rpcMessage
			if json.Unmarshal(bytes.TrimSpace(p), &m) == nil {
				f.calls <- m
			}
		}
	}
}

// readCall은 다음 RPC 요청을 기다린다.
func (f *fakeHC) readCall() rpcMessage {
	select {
	case m := <-f.calls:
		return m
	case <-time.After(5 * time.Second):
		f.t.Fatal("no rpc call")
		return rpcMessage{}
	}
}

func itoa(n uint64) string { b, _ := json.Marshal(n); return string(b) }

const helloOK = `{"generation":1,"version":"0.1.23","features":["framed","attach","events","status"]}`

func handshake(t *testing.T) (*Client, *fakeHC) {
	c, f := startFake(t)
	done := make(chan error, 1)
	go func() { done <- c.handshake(context.Background()) }()
	f.replyLine(f.readHello(), helloOK)
	go f.drain()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	return c, f
}

func TestHandshakeRejectsMissingFeature(t *testing.T) {
	c, f := startFake(t)
	done := make(chan error, 1)
	go func() { done <- c.handshake(context.Background()) }()
	f.replyLine(f.readHello(), `{"generation":1,"version":"0.0.1","features":["framed"]}`)
	if err := <-done; err == nil {
		t.Fatal("want error for missing features")
	}
}

func TestAttachEarlyDataAndCredit(t *testing.T) {
	c, f := handshake(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	type res struct {
		s   *Stream
		err error
	}
	got := make(chan res, 1)
	go func() { s, err := c.Attach(ctx, "t1", 20); got <- res{s, err} }()
	m := f.readCall()
	if m.Method != "terminal.attach" {
		t.Fatalf("method = %s", m.Method)
	}
	var p map[string]any
	json.Unmarshal(m.Params, &p)
	if p["observe"] != true {
		t.Fatalf("attach must be observe-only: %v", p)
	}
	// 첫 화면이 응답보다 먼저 온다(실제 hc에서 본 순서).
	f.sendFrame(5, KindData, "\x1b[2Jfirst")
	f.reply(*m.ID, `{"channel":5,"terminal":{"address":"t1","state":"live","cols":200,"rows":120}}`)
	r := <-got
	if r.err != nil {
		t.Fatal(r.err)
	}
	if r.s.Terminal.Cols != 200 {
		t.Fatalf("terminal = %+v", r.s.Terminal)
	}
	f.sendFrame(5, KindData, "second")
	for _, want := range []string{"\x1b[2Jfirst", "second"} {
		b, err := r.s.Next(ctx)
		if err != nil || string(b) != want {
			t.Fatalf("next = %q, %v; want %q", b, err, want)
		}
	}
	// 꺼낸 만큼 CREDIT이 돌아가야 한다.
	total := 0
	for total < len("\x1b[2Jfirst")+len("second") {
		select {
		case n := <-f.credits:
			total += n
		case <-ctx.Done():
			t.Fatalf("credit total = %d", total)
		}
	}
}

func TestEventsAndErrors(t *testing.T) {
	c, f := handshake(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	type res struct {
		e    *Events
		snap Snapshot
		err  error
	}
	got := make(chan res, 1)
	go func() { e, s, err := c.Subscribe(ctx, map[string]any{"terminal": "t1"}); got <- res{e, s, err} }()
	m := f.readCall()
	f.reply(*m.ID, `{"channel":1,"seq":10,"terminals":[{"address":"t1","state":"live","turn":3}]}`)
	r := <-got
	if r.err != nil || r.snap.Seq != 10 || len(r.snap.Terminals) != 1 {
		t.Fatalf("snapshot = %+v, %v", r.snap, r.err)
	}
	// 알림 두 개가 한 프레임에, 세 번째는 두 프레임으로 쪼개져 온다.
	f.sendFrame(1, KindData, `{"jsonrpc":"2.0","method":"event","params":{"seq":11,"type":"status","terminal":"t1","data":{"state":"working"}}}`+"\n"+
		`{"jsonrpc":"2.0","method":"heartbeat","params":{"seq":11}}`+"\n")
	f.sendFrame(1, KindData, `{"jsonrpc":"2.0","method":"event","params":{"seq":12,`)
	f.sendFrame(1, KindData, `"type":"turn","terminal":"t1"}}`+"\n")
	n1, _ := r.e.Next(ctx)
	n2, _ := r.e.Next(ctx)
	n3, _ := r.e.Next(ctx)
	if n1.Event == nil || n1.Event.Type != "status" || n2.Heartbeat != 11 || n3.Event == nil || n3.Event.Seq != 12 {
		t.Fatalf("notices = %+v %+v %+v", n1, n2, n3)
	}

	// hc 오류는 종류를 알 수 있어야 한다.
	errc := make(chan error, 1)
	go func() { _, err := c.Send(ctx, "t1", "hi", SendOpt{}); errc <- err }()
	m = f.readCall()
	f.sendFrame(0, KindData, `{"jsonrpc":"2.0","id":`+itoa(*m.ID)+`,"error":{"code":-32000,"message":"t1 is blocked","data":{"kind":"blocked"}}}`+"\n")
	if err := <-errc; !IsKind(err, "blocked") {
		t.Fatalf("err = %v", err)
	}
}

func TestCloseFailsPending(t *testing.T) {
	c, f := handshake(t)
	errc := make(chan error, 1)
	go func() { errc <- c.Call(context.Background(), "terminal.list", nil, nil) }()
	f.readCall()
	c.Close()
	if err := <-errc; err == nil {
		t.Fatal("want error after close")
	}
	select {
	case <-c.Done():
	default:
		t.Fatal("Done not closed")
	}
}

func TestTerminalAgentFallback(t *testing.T) {
	var a, b, c Terminal
	json.Unmarshal([]byte(`{"address":"t1","foreground":{"name":"powershell.EXE"}}`), &a)
	json.Unmarshal([]byte(`{"address":"t2","status":{"state":"idle","app":"codex"},"foreground":{"name":"node.exe"}}`), &b)
	json.Unmarshal([]byte(`{"address":"t3","agent":"claude-code","foreground":{"name":"node"}}`), &c)
	if a.Agent != "powershell" || b.Agent != "codex" || c.Agent != "claude-code" || a.Address != "t1" {
		t.Fatalf("agents = %q %q %q", a.Agent, b.Agent, c.Agent)
	}
}
