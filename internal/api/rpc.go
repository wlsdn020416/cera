package api

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"sync"
	"time"
)

// Version은 데몬 API 프로토콜 버전이다. 호환을 깨면 올린다.
const Version = 1

// Error는 데몬 API 오류다. Kind로 종류를 구분한다(not_found, bad_params, hc_unavailable, ...).
type Error struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    struct {
		Kind string `json:"kind,omitempty"`
	} `json:"data"`
}

func (e *Error) Error() string { return e.Message }

// Errorf는 종류가 붙은 오류를 만든다.
func Errorf(kind, format string, a ...any) *Error {
	e := &Error{Code: -32000, Message: fmt.Sprintf(format, a...)}
	e.Data.Kind = kind
	return e
}

// IsKind는 err가 해당 종류의 API 오류인지 본다.
func IsKind(err error, kind string) bool {
	var e *Error
	return errors.As(err, &e) && e.Data.Kind == kind
}

type message struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *Error          `json:"error,omitempty"`
}

const maxLine = 8 << 20

// ---- 서버 ----

// Handler는 메서드 하나를 처리한다. 반환값은 JSON으로 바뀌어 result가 된다.
type Handler func(ctx context.Context, conn *Conn, params json.RawMessage) (any, error)

// Server는 연결마다 줄 단위 JSON-RPC를 처리한다.
type Server struct {
	// Begin은 요청을 처리하기 전에 불린다. 오류면 거절하고, end는 처리가 끝나면 불린다. Serve 전에 정한다.
	Begin func(method string) (end func(), err error)

	mu       sync.RWMutex
	handlers map[string]Handler
	conns    map[*Conn]struct{}
}

func NewServer() *Server {
	return &Server{handlers: map[string]Handler{}, conns: map[*Conn]struct{}{}}
}

// Handle은 메서드를 등록한다.
func (s *Server) Handle(method string, h Handler) {
	s.mu.Lock()
	s.handlers[method] = h
	s.mu.Unlock()
}

// Serve는 l이 닫히거나 ctx가 끝날 때까지 연결을 받는다.
func (s *Server) Serve(ctx context.Context, l net.Listener) error {
	stop := context.AfterFunc(ctx, func() { l.Close() })
	defer stop()
	var connections sync.WaitGroup
	defer func() {
		s.mu.Lock()
		for c := range s.conns {
			c.close()
		}
		s.mu.Unlock()
		connections.Wait()
	}()
	for {
		nc, err := l.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		c := &Conn{nc: nc, done: make(chan struct{}), writes: make(chan struct{}, 1)}
		s.mu.Lock()
		s.conns[c] = struct{}{}
		s.mu.Unlock()
		connections.Go(func() { s.serveConn(ctx, c) })
	}
}

const maxConcurrentRequests = 32

func (s *Server) serveConn(ctx context.Context, c *Conn) {
	ctx, cancel := context.WithCancel(ctx)
	var requests sync.WaitGroup
	defer func() {
		cancel()
		c.close()
		requests.Wait()
		s.mu.Lock()
		delete(s.conns, c)
		s.mu.Unlock()
	}()
	slots := make(chan struct{}, maxConcurrentRequests)
	sc := bufio.NewScanner(c.nc)
	sc.Buffer(make([]byte, 64<<10), maxLine)
	for sc.Scan() {
		if ctx.Err() != nil {
			return
		}
		var m message
		line := sc.Bytes()
		var invalid *Error
		if !json.Valid(line) {
			invalid = &Error{Code: -32700, Message: "parse error"}
		} else if json.Unmarshal(line, &m) != nil || m.JSONRPC != "2.0" || m.Method == "" || !validID(m.ID) ||
			(len(m.Params) > 0 && m.Params[0] != '{' && m.Params[0] != '[') {
			invalid = &Error{Code: -32600, Message: "invalid request"}
		}
		if invalid != nil {
			if c.write(message{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: invalid}) != nil {
				return
			}
			continue
		}
		if m.ID == nil {
			continue
		}
		select {
		case slots <- struct{}{}:
		case <-ctx.Done():
			return
		case <-c.Done():
			return
		}
		requests.Go(func() {
			defer func() { <-slots }()
			if ctx.Err() == nil {
				s.respond(ctx, c, m)
			}
		})
	}
}

func validID(id json.RawMessage) bool {
	return len(id) == 0 || id[0] == '"' || id[0] == '-' || id[0] >= '0' && id[0] <= '9' || string(id) == "null"
}

// AfterReply는 응답을 전송한 후 실행할 함수를 결과에 붙인다.
func AfterReply(result any, after func()) any { return deferredReply{result, after} }

type deferredReply struct {
	result any
	after  func()
}

func (s *Server) handle(ctx context.Context, c *Conn, h Handler, m message) (any, error) {
	if s.Begin != nil {
		end, err := s.Begin(m.Method)
		if err != nil {
			return nil, err
		}
		defer end()
	}
	return h(ctx, c, m.Params)
}

func (s *Server) respond(ctx context.Context, c *Conn, m message) {
	s.mu.RLock()
	h := s.handlers[m.Method]
	s.mu.RUnlock()
	var after func()
	reply := message{JSONRPC: "2.0", ID: m.ID}
	if h == nil {
		reply.Error = &Error{Code: -32601, Message: "method not found: " + m.Method}
	} else if res, err := s.handle(ctx, c, h, m); err != nil {
		if !errors.As(err, &reply.Error) {
			reply.Error = &Error{Code: -32000, Message: err.Error()}
		}
	} else {
		if r, ok := res.(deferredReply); ok {
			res, after = r.result, r.after
		}
		reply.Result, err = json.Marshal(res)
		if err != nil {
			reply.Error = &Error{Code: -32603, Message: err.Error()}
		}
	}
	if ctx.Err() == nil && c.write(reply) == nil && reply.Error == nil && after != nil {
		after()
	}
}

// 쓰기를 기다리는 호출도 취소할 수 있다. 도중에 실패한 연결은 재사용하지 않는다.
func writeMessage(ctx context.Context, nc net.Conn, writes chan struct{}, m message) error {
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	select {
	case writes <- struct{}{}:
		defer func() { <-writes }()
	case <-ctx.Done():
		return ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	deadline, _ := ctx.Deadline()
	if err := nc.SetWriteDeadline(deadline); err != nil {
		nc.Close()
		return err
	}
	stop := context.AfterFunc(ctx, func() { nc.Close() })
	_, err = nc.Write(append(b, '\n'))
	stop()
	if err != nil {
		nc.Close()
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	return err
}

// Conn은 클라이언트 연결 하나다. 핸들러가 알림을 보낼 때 쓴다.
type Conn struct {
	nc     net.Conn
	writes chan struct{}
	done   chan struct{}
	closed sync.Once
}

// Notify는 알림(id 없는 메시지)을 보낸다.
func (c *Conn) Notify(method string, params any) error {
	b, err := json.Marshal(params)
	if err != nil {
		return err
	}
	return c.write(message{JSONRPC: "2.0", Method: method, Params: b})
}

// Done은 연결이 끊기면 닫힌다.
func (c *Conn) Done() <-chan struct{} { return c.done }

func (c *Conn) write(m message) error {
	err := writeMessage(context.Background(), c.nc, c.writes, m)
	if err != nil {
		c.close()
	}
	return err
}

func (c *Conn) close() {
	c.closed.Do(func() { c.nc.Close(); close(c.done) })
}

// ---- 클라이언트 ----

// Notice는 데몬이 보낸 알림이다.
type Notice struct {
	Method string
	Params json.RawMessage
}

// Client는 데몬 API 클라이언트다(CLI와 앱이 같이 쓴다).
type Client struct {
	nc      net.Conn
	writes  chan struct{}
	mu      sync.Mutex
	nextID  uint64
	pending map[uint64]chan message
	notices chan Notice
	done    chan struct{}
	err     error
}

// Dial은 데몬에 연결하고 hello를 마친다.
func Dial(ctx context.Context, path string) (*Client, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	nc, err := DialConn(ctx, path)
	if err != nil {
		return nil, err
	}
	c := &Client{nc: nc, writes: make(chan struct{}, 1), pending: map[uint64]chan message{}, notices: make(chan Notice, 256), done: make(chan struct{})}
	go c.readLoop()
	var h HelloResult
	if err := c.Call(ctx, "hello", map[string]any{"client": "cera", "version": Version}, &h); err != nil {
		nc.Close()
		return nil, fmt.Errorf("cera daemon hello: %w", err)
	}
	if h.Version != Version {
		nc.Close()
		return nil, fmt.Errorf("cera daemon speaks API v%d, this client v%d: restart the daemon", h.Version, Version)
	}
	return c, nil
}

// HelloResult는 hello 응답이다.
type HelloResult struct {
	Version       int    `json:"version"`
	DaemonVersion string `json:"daemon_version"`
	PID           int    `json:"pid"`
}

// Notices는 알림 채널이다. 가득 차면 missed 알림을 한 번 보내 state.get으로 복구하게 한다.
func (c *Client) Notices() <-chan Notice { return c.notices }

// Done은 연결이 끊기면 닫힌다.
func (c *Client) Done() <-chan struct{} { return c.done }

func (c *Client) Close() error { return c.nc.Close() }

// Call은 메서드를 부르고 결과를 out에 푼다.
func (c *Client) Call(ctx context.Context, method string, params, out any) error {
	if params == nil {
		params = map[string]any{}
	}
	p, err := json.Marshal(params)
	if err != nil {
		return err
	}
	c.mu.Lock()
	if c.err != nil {
		c.mu.Unlock()
		return c.err
	}
	c.nextID++
	id := c.nextID
	ch := make(chan message, 1)
	c.pending[id] = ch
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
	}()
	err = writeMessage(ctx, c.nc, c.writes, message{JSONRPC: "2.0", ID: json.RawMessage(strconv.FormatUint(id, 10)), Method: method, Params: p})
	if err != nil {
		return err
	}
	select {
	case m := <-ch:
		if m.Error != nil {
			return m.Error
		}
		if out != nil {
			return json.Unmarshal(m.Result, out)
		}
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (c *Client) readLoop() {
	defer c.nc.Close()
	var protocolErr error
	var missed bool
	sc := bufio.NewScanner(c.nc)
	sc.Buffer(make([]byte, 64<<10), maxLine)
	for sc.Scan() {
		var m message
		if json.Unmarshal(sc.Bytes(), &m) != nil || m.JSONRPC != "2.0" {
			protocolErr = errors.New("invalid JSON-RPC response")
			break
		}
		if m.ID != nil {
			id, err := strconv.ParseUint(string(m.ID), 10, 64)
			if err != nil || (m.Error == nil) == (m.Result == nil) {
				protocolErr = errors.New("invalid JSON-RPC reply")
				break
			}
			c.mu.Lock()
			ch := c.pending[id]
			delete(c.pending, id)
			c.mu.Unlock()
			if ch != nil {
				ch <- m
			}
			continue
		}
		// 마지막 한 자리는 유실 표시용이다. 이후 알림이 없어도 복구할 수 있다.
		if missed && len(c.notices) > 0 {
			continue
		}
		missed = len(c.notices) == cap(c.notices)-1
		if missed {
			c.notices <- Notice{Method: "event", Params: json.RawMessage(`{"type":"missed"}`)}
		} else {
			c.notices <- Notice{Method: m.Method, Params: m.Params}
		}
	}
	err := protocolErr
	if err == nil {
		err = sc.Err()
	}
	if err == nil {
		err = io.EOF
	}
	c.mu.Lock()
	c.err = fmt.Errorf("cera daemon connection closed: %w", err)
	for id, ch := range c.pending {
		ch <- message{Error: &Error{Code: -32000, Message: c.err.Error()}}
		delete(c.pending, id)
	}
	c.mu.Unlock()
	close(c.done)
}
