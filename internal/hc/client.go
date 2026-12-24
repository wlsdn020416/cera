package hc

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"sync"
)

// ErrClosed는 연결이 닫혔을 때 돌려준다.
var ErrClosed = errors.New("hc: connection closed")

// Error는 hc가 돌려준 JSON-RPC 오류다. Kind는 not_found, blocked, finished 같은 값이다.
type Error struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    struct {
		Kind string `json:"kind"`
		Hint string `json:"hint"`
	} `json:"data"`
}

func (e *Error) Error() string {
	if e.Data.Kind != "" {
		return fmt.Sprintf("hc: %s (%s)", e.Message, e.Data.Kind)
	}
	return "hc: " + e.Message
}

// IsKind는 err가 해당 종류의 hc 오류인지 본다.
func IsKind(err error, kind string) bool {
	var e *Error
	return errors.As(err, &e) && e.Data.Kind == kind
}

type rpcMessage struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      *uint64         `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *Error          `json:"error,omitempty"`
}

type rpcReply struct {
	result json.RawMessage
	err    error
}

// Options는 연결 방법을 정한다.
type Options struct {
	HcPath  string // 기본 "hc"
	Session string // hc --session (시험용 별도 세션)
	SSH     string // 설정하면 `ssh <SSH> hc connect`로 원격 core에 붙는다
}

// Client는 hc connect 하나 위의 연결이다. 여러 고루틴에서 같이 써도 된다.
type Client struct {
	w   io.Writer
	wmu sync.Mutex

	mu          sync.Mutex
	nextID      uint64
	pending     map[uint64]chan rpcReply
	framed      bool
	streams     map[uint32]*Stream
	events      map[uint32]*Events
	early       map[uint32][][]byte // 채널 번호를 알기 전에 온 데이터
	closedEarly map[uint32]bool     // 채널 등록 전에 온 CLOSE
	jsonTail    map[uint32][]byte
	closed      bool
	closeErr    error

	cmd   *exec.Cmd
	done  chan struct{}
	hello HelloResult
}

// Dial은 `hc connect`를 띄우고 hello(프레임 모드)까지 마친다.
func Dial(ctx context.Context, opt Options) (*Client, error) {
	hcPath := opt.HcPath
	if hcPath == "" {
		hcPath = "hc"
	}
	args := []string{"connect"}
	if opt.Session != "" {
		args = append(args, "--session", opt.Session)
	}
	var cmd *exec.Cmd
	if opt.SSH != "" {
		cmd = exec.Command("ssh", append([]string{opt.SSH, "hc"}, args...)...)
	} else {
		cmd = exec.Command(hcPath, args...)
	}
	hideWindow(cmd)
	cmd.Stderr = os.Stderr
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("hc connect: %w", err)
	}
	c := newClient(stdout, stdin)
	c.cmd = cmd
	go func() { <-c.done; _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	if err := c.handshake(ctx); err != nil {
		c.Close()
		return nil, err
	}
	return c, nil
}

// newClient는 이미 열린 입출력 위에 클라이언트를 만든다(시험에서 가짜 hc와 붙일 때 쓴다).
func newClient(r io.Reader, w io.Writer) *Client {
	c := &Client{
		w: w, pending: map[uint64]chan rpcReply{}, streams: map[uint32]*Stream{},
		events: map[uint32]*Events{}, early: map[uint32][][]byte{}, closedEarly: map[uint32]bool{}, jsonTail: map[uint32][]byte{},
		done: make(chan struct{}),
	}
	go c.readLoop(r)
	return c
}

func (c *Client) handshake(ctx context.Context) error {
	raw, err := c.call(ctx, "hello", map[string]any{"framed": true, "generation": 1})
	if err != nil {
		return fmt.Errorf("hc hello: %w", err)
	}
	if err := json.Unmarshal(raw, &c.hello); err != nil {
		return fmt.Errorf("hc hello: %w", err)
	}
	if c.hello.Generation != 1 {
		return fmt.Errorf("hc: protocol generation %d is not supported (need 1)", c.hello.Generation)
	}
	for _, f := range []string{"framed", "attach", "events", "status"} {
		if !c.hello.Has(f) {
			return fmt.Errorf("hc: core %s lacks feature %q; update herdr-core", c.hello.Version, f)
		}
	}
	return nil
}

// Hello는 연결할 때 받은 core 정보다.
func (c *Client) Hello() HelloResult { return c.hello }

// Done은 연결이 끊기면 닫힌다.
func (c *Client) Done() <-chan struct{} { return c.done }

// Close는 연결을 닫는다.
func (c *Client) Close() error {
	c.shutdown(ErrClosed)
	return nil
}

func (c *Client) shutdown(err error) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.closed, c.closeErr = true, err
	pending := c.pending
	c.pending = map[uint64]chan rpcReply{}
	streams, events := c.streams, c.events
	c.mu.Unlock()
	for _, ch := range pending {
		ch <- rpcReply{err: err}
	}
	for _, s := range streams {
		s.q.close(err)
	}
	for _, e := range events {
		e.q.close(err)
	}
	close(c.done)
}

// Call은 JSON-RPC 메서드를 부르고 결과를 out에 푼다(out이 nil이면 버린다).
func (c *Client) Call(ctx context.Context, method string, params any, out any) error {
	raw, err := c.call(ctx, method, params)
	if err != nil || out == nil {
		return err
	}
	return json.Unmarshal(raw, out)
}

func (c *Client) call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	if params == nil {
		params = map[string]any{}
	}
	p, err := json.Marshal(params)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil, c.closeErr
	}
	c.nextID++
	id := c.nextID
	ch := make(chan rpcReply, 1)
	c.pending[id] = ch
	framed := c.framed
	if method == "hello" {
		// 응답 뒤부터 프레임 모드. 다음 요청은 hello 응답을 받은 뒤에 나가므로 여기서 바꿔 둔다.
		c.framed = true
	}
	c.mu.Unlock()

	body, _ := json.Marshal(rpcMessage{JSONRPC: "2.0", ID: &id, Method: method, Params: p})
	if framed {
		err = c.write(Frame{Channel: rpcChannel, Kind: KindData, Payload: body}.Encode())
	} else {
		err = c.write(append(body, '\n'))
	}
	if err != nil {
		c.drop(id)
		return nil, err
	}
	select {
	case r := <-ch:
		return r.result, r.err
	case <-ctx.Done():
		c.drop(id)
		return nil, ctx.Err()
	}
}

func (c *Client) drop(id uint64) {
	c.mu.Lock()
	delete(c.pending, id)
	c.mu.Unlock()
}

func (c *Client) write(b []byte) error {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	_, err := c.w.Write(b)
	return err
}

func (c *Client) writeFrame(f Frame) { _ = c.write(f.Encode()) }

// ---- 읽기 ----

func (c *Client) readLoop(r io.Reader) {
	br := bufio.NewReaderSize(r, 64<<10)
	// hello 응답 한 줄까지는 줄 단위 JSON이다.
	line, err := br.ReadBytes('\n')
	if err != nil {
		c.shutdown(fmt.Errorf("hc: %w", err))
		return
	}
	c.handleJSON(rpcChannel, bytes.TrimSpace(line))
	var fr FrameReader
	buf := make([]byte, 64<<10)
	for {
		n, err := br.Read(buf)
		if n > 0 {
			frames, ferr := fr.Push(buf[:n])
			for _, f := range frames {
				c.handleFrame(f)
			}
			if ferr != nil {
				c.shutdown(ferr)
				return
			}
		}
		if err != nil {
			c.shutdown(fmt.Errorf("hc connect ended: %w", err))
			return
		}
	}
}

func (c *Client) handleFrame(f Frame) {
	if f.Channel == rpcChannel {
		if f.Kind == KindData {
			c.handleJSONChunk(rpcChannel, f.Payload)
		}
		return
	}
	c.mu.Lock()
	s := c.streams[f.Channel]
	e := c.events[f.Channel]
	if f.Kind == KindClose {
		if s == nil && e == nil {
			c.closedEarly[f.Channel] = true // 등록할 때 앞의 데이터를 다 넘긴 뒤 닫는다
		}
		delete(c.streams, f.Channel)
		delete(c.events, f.Channel)
		c.mu.Unlock()
		if s != nil {
			s.q.close(io.EOF)
		}
		if e != nil {
			e.q.close(io.EOF)
		}
		return
	}
	if f.Kind != KindData {
		c.mu.Unlock()
		return // RESIZE, FACTS 등은 보기 전용에서 쓰지 않는다
	}
	if s == nil && e == nil {
		c.early[f.Channel] = append(c.early[f.Channel], f.Payload)
		c.mu.Unlock()
		return
	}
	c.mu.Unlock()
	if s != nil {
		s.q.push(f.Payload)
	} else {
		c.handleJSONChunk(f.Channel, f.Payload)
	}
}

// handleJSONChunk는 줄바꿈으로 나뉜 JSON 메시지를 처리한다. 줄바꿈 없이 끝난 덩어리도
// 완전한 JSON이면 바로 처리하고, 아니면 다음 조각과 이어 붙인다.
func (c *Client) handleJSONChunk(ch uint32, p []byte) {
	c.mu.Lock()
	data := append(c.jsonTail[ch], p...)
	delete(c.jsonTail, ch)
	c.mu.Unlock()
	for len(data) > 0 {
		i := bytes.IndexByte(data, '\n')
		if i < 0 {
			if json.Valid(data) {
				c.handleJSON(ch, data)
			} else {
				c.mu.Lock()
				c.jsonTail[ch] = append([]byte(nil), data...)
				c.mu.Unlock()
			}
			return
		}
		if line := bytes.TrimSpace(data[:i]); len(line) > 0 {
			c.handleJSON(ch, line)
		}
		data = data[i+1:]
	}
}

func (c *Client) handleJSON(ch uint32, line []byte) {
	var m rpcMessage
	if json.Unmarshal(line, &m) != nil {
		return
	}
	if m.ID != nil && m.Method == "" {
		c.mu.Lock()
		reply := c.pending[*m.ID]
		delete(c.pending, *m.ID)
		c.mu.Unlock()
		if reply != nil {
			if m.Error != nil {
				reply <- rpcReply{err: m.Error}
			} else {
				reply <- rpcReply{result: m.Result}
			}
		}
		return
	}
	// 알림(event, heartbeat, missed): 해당 구독으로 보낸다.
	c.mu.Lock()
	e := c.events[ch]
	if e == nil && len(c.events) == 1 {
		for _, only := range c.events { // 채널 0으로 오는 알림도 하나뿐인 구독에 넘긴다
			e = only
		}
	}
	c.mu.Unlock()
	if e == nil {
		return
	}
	switch m.Method {
	case "event":
		var ev Event
		if json.Unmarshal(m.Params, &ev) == nil {
			e.q.push(Notice{Event: &ev})
		}
	case "missed":
		var ms Missed
		if json.Unmarshal(m.Params, &ms) == nil {
			e.q.push(Notice{Missed: &ms})
		}
	case "heartbeat":
		var hb struct {
			Seq uint64 `json:"seq"`
		}
		if json.Unmarshal(m.Params, &hb) == nil {
			e.q.push(Notice{Heartbeat: hb.Seq})
		}
	}
}

// adopt는 새 채널을 등록하고, 먼저 와 있던 데이터를 넘긴다.
// adoptStream과 adoptEvents는 응답보다 먼저 온 데이터를 넘긴 뒤 채널을 등록한다.
// 등록은 "먼저 온 데이터가 더 없을 때" 잠금 안에서 한다. 그 전까지 새로 오는 데이터는
// 읽기 루프가 계속 early에 쌓으므로, 넘기는 도중에 온 데이터가 앞질러 처리되지 않는다.
// 등록 전에 CLOSE가 왔으면 데이터를 다 넘긴 뒤 닫는다(소비자가 무한히 기다리지 않게).
func (c *Client) adoptStream(s *Stream) {
	c.adopt(s.Channel, func(p []byte) { s.q.push(p) }, func() { c.streams[s.Channel] = s }, func() { s.q.close(io.EOF) })
}

func (c *Client) adoptEvents(e *Events) {
	c.adopt(e.Channel, func(p []byte) { c.handleJSONChunk(e.Channel, p) }, func() { c.events[e.Channel] = e }, func() { e.q.close(io.EOF) })
}

func (c *Client) adopt(ch uint32, deliver func([]byte), register, closeQ func()) {
	for {
		c.mu.Lock()
		early := c.early[ch]
		delete(c.early, ch)
		if len(early) == 0 {
			closed := c.closedEarly[ch]
			delete(c.closedEarly, ch)
			if !closed {
				register()
			}
			c.mu.Unlock()
			if closed {
				closeQ()
			}
			return
		}
		c.mu.Unlock()
		for _, p := range early {
			deliver(p)
		}
	}
}

func (c *Client) closeChannel(ch uint32) {
	c.mu.Lock()
	s, e := c.streams[ch], c.events[ch]
	delete(c.streams, ch)
	delete(c.events, ch)
	c.mu.Unlock()
	c.writeFrame(Frame{Channel: ch, Kind: KindClose})
	if s != nil {
		s.q.close(ErrClosed)
	}
	if e != nil {
		e.q.close(ErrClosed)
	}
}
