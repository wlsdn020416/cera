package hc

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
)

// HelloResult는 hello 응답이다.
type HelloResult struct {
	Core       struct{ ID, Name string } `json:"core"`
	Features   []string                  `json:"features"`
	Generation int                       `json:"generation"`
	Version    string                    `json:"version"`
	Methods    []string                  `json:"methods"`
}

// Has는 core가 기능을 지원하는지 본다.
func (h HelloResult) Has(feature string) bool { return slices.Contains(h.Features, feature) }

// Status는 프로그램이 OSC 7501로 직접 보고한 상태다. 화면 글자로 추측한 값이 아니다.
type Status struct {
	State    string `json:"state"` // idle, working, done, blocked, error
	Kind     string `json:"kind"`  // blocked일 때: permission, question, auth
	Msg      string `json:"msg"`
	App      string `json:"app"`
	Title    string `json:"title"`
	Progress *int   `json:"progress"`
}

// Terminal은 hc 터미널 정보 중 Cera가 쓰는 부분이다. 나머지는 Raw에 남는다.
type Terminal struct {
	Address  string            `json:"address"`
	Name     string            `json:"name"`
	Agent    string            `json:"agent"`
	State    string            `json:"state"` // live, finished
	Status   *Status           `json:"status"`
	StatusMs int64             `json:"status_ms"` // 지금 상태가 된 시각
	Turn     uint64            `json:"turn"`      // 상태가 working에서 벗어날 때마다 오른다
	Cwd      string            `json:"cwd"`
	Labels   map[string]string `json:"labels"`
	Cols     int               `json:"cols"`
	Rows     int               `json:"rows"`
	Parent   string            `json:"parent"`
	ExitCode *int              `json:"exit_code"`
	Reason   string            `json:"reason"` // 끝난 이유(exited, killed, stopped_by_restart …)
}

// Lost는 프로그램이 스스로 끝난 게 아니라 재부팅·hc 종료로 사라졌는지다.
func (t Terminal) Lost() bool {
	return t.State != "live" && slices.Contains([]string{"server_stop", "host_shutdown", "holder_lost", "stopped_by_restart", "signaled"}, t.Reason)
}

// StatusWord는 상태 단어를 돌려준다(보고가 없으면 "").
// UnmarshalJSON은 agent가 비었으면 상태 보고의 app, 없으면 전면 프로그램 이름으로 채운다.
// (hc ls --table이 보여 주는 에이전트 칸과 같은 규칙. terminal.get 결과에는 agent 필드가 없다.)
func (t *Terminal) UnmarshalJSON(b []byte) error {
	type plain Terminal
	var raw struct {
		plain
		Foreground *struct {
			Name string `json:"name"`
		} `json:"foreground"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	*t = Terminal(raw.plain)
	if t.Agent == "" && t.Status != nil {
		t.Agent = t.Status.App
	}
	if t.Agent == "" && raw.Foreground != nil {
		name := raw.Foreground.Name
		if i := strings.LastIndexAny(name, "\\/"); i >= 0 {
			name = name[i+1:]
		}
		if len(name) > 4 && strings.EqualFold(name[len(name)-4:], ".exe") {
			name = name[:len(name)-4]
		}
		t.Agent = strings.ToLower(name)
	}
	return nil
}

func (t Terminal) StatusWord() string {
	if t.Status == nil {
		return ""
	}
	return t.Status.State
}

// SendResult는 terminal.send 결과다. Started가 nil이면 상태를 보고하지 않는 프로그램이라 알 수 없다.
type SendResult struct {
	Started *bool   `json:"started"`
	Status  *string `json:"status"`
	Turn    uint64  `json:"turn"`
}

// Event는 events.subscribe 알림 하나다.
type Event struct {
	Seq      uint64          `json:"seq"`
	Type     string          `json:"type"` // created, lost, restarted, keep, finished, removed, status, turn, title, labels, size, foreground, doc
	Terminal string          `json:"terminal"`
	Data     json.RawMessage `json:"data"`
}

// Missed는 구독이 뒤처졌을 때 오는 알림이다. 새 스냅샷으로 맞춰야 한다.
type Missed struct {
	Seq       uint64     `json:"seq"`
	Terminals []Terminal `json:"terminals"`
}

// Notice는 구독에서 꺼내는 값이다. 셋 중 하나만 채워진다.
type Notice struct {
	Event     *Event
	Missed    *Missed
	Heartbeat uint64
}

// Snapshot은 구독을 시작할 때의 상태다.
type Snapshot struct {
	Channel   uint32     `json:"channel"`
	Seq       uint64     `json:"seq"`
	Terminals []Terminal `json:"terminals"`
}

// Events는 이벤트 구독이다.
type Events struct {
	Channel uint32
	q       *queue[Notice]
	c       *Client
}

// Next는 다음 알림을 꺼낸다. 연결이 끊기면 오류를 돌려준다.
func (e *Events) Next(ctx context.Context) (Notice, error) { return e.q.next(ctx) }

// Close는 구독을 끝낸다.
func (e *Events) Close() { e.c.closeChannel(e.Channel) }

// Stream은 터미널 하나의 보기 전용 출력이다(원본 VT 바이트).
type Stream struct {
	Channel  uint32
	Terminal Terminal
	q        *queue[[]byte]
	c        *Client
}

// Next는 다음 출력 덩어리를 꺼낸다. 꺼낼 때 그만큼 CREDIT을 돌려주므로,
// 꺼내지 않으면 hc가 보내기를 멈춘다(흐름 제어).
func (s *Stream) Next(ctx context.Context) ([]byte, error) {
	b, err := s.q.next(ctx)
	if err == nil {
		s.c.writeFrame(Frame{Channel: s.Channel, Kind: KindCredit, Payload: uint32LE(len(b))})
	}
	return b, err
}

// Close는 스트림을 끝낸다.
// Write는 입력 바이트(키, 붙여 넣은 글)를 보낸다. AttachInput으로 붙은 스트림에서만 쓴다.
func (s *Stream) Write(b []byte) {
	if len(b) > 0 {
		s.c.writeFrame(Frame{Channel: s.Channel, Kind: KindData, Payload: append([]byte(nil), b...)})
	}
}

func (s *Stream) Close() { s.c.closeChannel(s.Channel) }

// ---- 메서드 ----

// List는 살아 있는 터미널 목록이다. all이면 끝난 것도 포함한다.
func (c *Client) List(ctx context.Context, all bool) ([]Terminal, error) {
	params := map[string]any{}
	if all {
		params["all"] = true
	}
	var raw json.RawMessage
	if err := c.Call(ctx, "terminal.list", params, &raw); err != nil {
		return nil, err
	}
	var wrapped struct {
		Terminals []Terminal `json:"terminals"`
	}
	if json.Unmarshal(raw, &wrapped) == nil && wrapped.Terminals != nil {
		return wrapped.Terminals, nil
	}
	var list []Terminal
	err := json.Unmarshal(raw, &list)
	return list, err
}

// Get은 터미널 하나의 정보다.
func (c *Client) Get(ctx context.Context, terminal string) (Terminal, error) {
	var t Terminal
	err := c.Call(ctx, "terminal.get", map[string]any{"terminal": terminal}, &t)
	return t, err
}

// RunSpec은 terminal.run 인자다.
type RunSpec struct {
	Argv   []string          `json:"argv,omitempty"`
	Line   string            `json:"line,omitempty"` // 셸 명령 한 줄(argv 대신)
	Name   string            `json:"name,omitempty"`
	Cwd    string            `json:"cwd,omitempty"`
	Labels map[string]string `json:"labels,omitempty"`
	Size   *struct {
		Cols int `json:"cols"`
		Rows int `json:"rows"`
	} `json:"size,omitempty"`
	Extra map[string]any `json:"-"` // 스키마에만 있는 추가 인자
}

// Run은 터미널을 띄운다. wait를 주지 않으므로 기다리지 않고 바로 돌아온다.
func (c *Client) Run(ctx context.Context, spec RunSpec) (Terminal, error) {
	b, _ := json.Marshal(spec)
	params := map[string]any{}
	_ = json.Unmarshal(b, &params)
	for k, v := range spec.Extra {
		params[k] = v
	}
	var t Terminal
	err := c.Call(ctx, "terminal.run", params, &t)
	return t, err
}

// SendOpt는 terminal.send 선택 인자다.
type SendOpt struct {
	If string // "idle" 또는 "working": 상태가 정확히 이것일 때만 보낸다
}

// Send는 글을 붙여 넣고 Enter를 누른다. blocked면 hc가 거부한다(강제 전송은 쓰지 않는다).
func (c *Client) Send(ctx context.Context, terminal, text string, opt SendOpt) (SendResult, error) {
	params := map[string]any{"terminal": terminal, "text": text}
	if opt.If != "" {
		params["if"] = opt.If
	}
	var r SendResult
	err := c.Call(ctx, "terminal.send", params, &r)
	return r, err
}

// Keys는 키를 누른다(enter, esc, y 등).
func (c *Client) Keys(ctx context.Context, terminal string, keys []string) error {
	return c.Call(ctx, "terminal.keys", map[string]any{"terminal": terminal, "keys": keys}, nil)
}

// Read는 화면과 기록을 읽는다(lines 0: 보이는 화면만).
func (c *Client) Read(ctx context.Context, terminal string, lines int) (json.RawMessage, error) {
	var raw json.RawMessage
	err := c.Call(ctx, "terminal.read", map[string]any{"terminal": terminal, "lines": lines}, &raw)
	return raw, err
}

// Subscribe는 이벤트를 구독한다. filter는 terminal, labels, children_of를 쓸 수 있다.
func (c *Client) Subscribe(ctx context.Context, filter map[string]any) (*Events, Snapshot, error) {
	var snap Snapshot
	if err := c.Call(ctx, "events.subscribe", filter, &snap); err != nil {
		return nil, snap, err
	}
	e := &Events{Channel: snap.Channel, q: newQueue[Notice](), c: c}
	c.adoptEvents(e)
	return e, snap, nil
}

// Attach는 터미널에 보기 전용으로 붙는다. 입력도 크기 변경도 하지 않는다.
func (c *Client) Attach(ctx context.Context, terminal string, history int) (*Stream, error) {
	return c.attach(ctx, map[string]any{"terminal": terminal, "observe": true, "cols": 120, "rows": 40, "history": history})
}

// AttachInput은 입력할 수 있게 붙는다(사람이 직접 입력을 켰을 때만). cols·rows는 지금 크기를 그대로 줘서 화면을 바꾸지 않는다.
// 입력은 Stream.Write로 보낸다.
func (c *Client) AttachInput(ctx context.Context, terminal string, history, cols, rows int) (*Stream, error) {
	if cols <= 0 || rows <= 0 {
		cols, rows = 120, 40
	}
	return c.attach(ctx, map[string]any{"terminal": terminal, "observe": false, "cols": cols, "rows": rows, "history": history})
}

func (c *Client) attach(ctx context.Context, params map[string]any) (*Stream, error) {
	var r struct {
		Channel  uint32   `json:"channel"`
		Terminal Terminal `json:"terminal"`
	}
	if err := c.Call(ctx, "terminal.attach", params, &r); err != nil {
		return nil, err
	}
	s := &Stream{Channel: r.Channel, Terminal: r.Terminal, q: newQueue[[]byte](), c: c}
	c.adoptStream(s)
	return s, nil
}

// Kill은 터미널의 프로그램을 끝내고, Rm은 끝난 터미널을 지운다.
func (c *Client) Kill(ctx context.Context, terminal string) error {
	return c.Call(ctx, "terminal.kill", map[string]any{"terminal": terminal}, nil)
}

func (c *Client) Rm(ctx context.Context, terminal string) error {
	return c.Call(ctx, "terminal.rm", map[string]any{"terminal": terminal}, nil)
}
