package api

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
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
	ID      *uint64         `json:"id,omitempty"`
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
	go func() { <-ctx.Done(); l.Close() }()
	for {
		nc, err := l.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		c := &Conn{nc: nc, done: make(chan struct{})}
		s.mu.Lock()
		s.conns[c] = struct{}{}
		s.mu.Unlock()
		go s.serveConn(ctx, c)
	}
}

func (s *Server) serveConn(ctx context.Context, c *Conn) {
	cctx, cancel := context.WithCancel(ctx)
	defer func() {
		cancel()
		c.close()
		s.mu.Lock()
		delete(s.conns, c)
		s.mu.Unlock()
	}()
	sc := bufio.NewScanner(c.nc)
	sc.Buffer(make([]byte, 64<<10), maxLine)
	for sc.Scan() {
		var m message
		if err := json.Unmarshal(sc.Bytes(), &m); err != nil || m.ID == nil || m.Method == "" {
			continue // 알림이나 깨진 줄은 무시한다
		}
		s.mu.RLock()
		h := s.handlers[m.Method]
		s.mu.RUnlock()
		go func(m message) {
			reply := message{JSONRPC: "2.0", ID: m.ID}
			if h == nil {
				reply.Error = &Error{Code: -32601, Message: "method not found: " + m.Method}
			} else if res, err := h(cctx, c, m.Params); err != nil {
				var ae *Error
				if errors.As(err, &ae) {
					reply.Error = ae
				} else {
					reply.Error = &Error{Code: -32000, Message: err.Error()}
				}
			} else {
				b, _ := json.Marshal(res)
				reply.Result = b
			}
			c.write(reply)
		}(m)
	}
}

// Conn은 클라이언트 연결 하나다. 핸들러가 알림을 보낼 때 쓴다.
type Conn struct {
	nc     net.Conn
	wmu    sync.Mutex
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
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	c.wmu.Lock()
	defer c.wmu.Unlock()
	_, err = c.nc.Write(append(b, '\n'))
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
	wmu     sync.Mutex
	mu      sync.Mutex
	nextID  uint64
	pending map[uint64]chan message
	notices chan Notice
	done    chan struct{}
	err     error
}

// Dial은 데몬에 연결하고 hello를 마친다.
func Dial(ctx context.Context, path string) (*Client, error) {
	nc, err := DialConn(ctx, path)
	if err != nil {
		return nil, err
	}
	c := &Client{nc: nc, pending: map[uint64]chan message{}, notices: make(chan Notice, 256), done: make(chan struct{})}
	go c.readLoop()
	var h HelloResult
	if err := c.Call(ctx, "hello", map[string]any{"client": "cera", "version": Version}, &h); err != nil {
		nc.Close()
		return nil, err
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

// Notices는 알림 채널이다. 가득 차면 오래된 것부터 버리지 않고 새 것을 버린다(구독 쪽이 missed로 맞춘다).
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
	b, _ := json.Marshal(message{JSONRPC: "2.0", ID: &id, Method: method, Params: p})
	c.wmu.Lock()
	_, err = c.nc.Write(append(b, '\n'))
	c.wmu.Unlock()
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
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return ctx.Err()
	}
}

func (c *Client) readLoop() {
	sc := bufio.NewScanner(c.nc)
	sc.Buffer(make([]byte, 64<<10), maxLine)
	for sc.Scan() {
		var m message
		if json.Unmarshal(sc.Bytes(), &m) != nil {
			continue
		}
		if m.ID != nil {
			c.mu.Lock()
			ch := c.pending[*m.ID]
			delete(c.pending, *m.ID)
			c.mu.Unlock()
			if ch != nil {
				ch <- m
			}
			continue
		}
		select {
		case c.notices <- Notice{Method: m.Method, Params: m.Params}:
		default:
		}
	}
	err := sc.Err()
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
