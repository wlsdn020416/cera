package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/wlsdn020416/cera/internal/api"
	"github.com/wlsdn020416/cera/internal/hc"
	"github.com/wlsdn020416/cera/internal/store"
)

// Status는 daemon.status 결과다.
type Status struct {
	Version   string   `json:"version"`
	PID       int      `json:"pid"`
	StartedMs int64    `json:"started_ms"`
	Socket    string   `json:"socket"`
	HC        HCStatus `json:"hc"`
	Projects  []string `json:"projects"`
	Terminals int      `json:"terminals"`
	Busy      string   `json:"busy,omitempty"` // 기록에 아직 보이지 않는 진행 중인 요청(계획, 합치기 등)
}

// Worker는 state.get이 돌려주는 작업자(hc 터미널) 요약이다.
type Worker struct {
	Address string            `json:"address"`
	Name    string            `json:"name,omitempty"`
	Agent   string            `json:"agent,omitempty"`
	State   string            `json:"state"`
	Status  string            `json:"status,omitempty"`
	Kind    string            `json:"kind,omitempty"`
	Msg     string            `json:"msg,omitempty"` // 막혔을 때 무엇을 묻는지(에이전트 보고)
	Turn    uint64            `json:"turn"`
	Cwd     string            `json:"cwd,omitempty"`
	Where   string            `json:"where,omitempty"`
	Labels  map[string]string `json:"labels,omitempty"`
	Task    string            `json:"task,omitempty"`
}

// State는 state.get 결과다.
type State struct {
	Project string       `json:"project,omitempty"`
	HC      HCStatus     `json:"hc"`
	Tasks   []store.Task `json:"tasks"`
	Workers []Worker     `json:"workers"`
	Seq     uint64       `json:"seq"` // 이 상태 이후의 실시간 알림과 맞출 때 쓴다
}

func decode(p json.RawMessage, v any) error {
	if len(p) == 0 {
		return nil
	}
	if err := json.Unmarshal(p, v); err != nil {
		return api.Errorf("bad_params", "bad params: %v", err)
	}
	return nil
}

func (d *Daemon) routes(s *api.Server) {
	s.Handle("hello", func(ctx context.Context, c *api.Conn, p json.RawMessage) (any, error) {
		return api.HelloResult{Version: api.Version, DaemonVersion: d.cfg.Version, PID: os.Getpid()}, nil
	})

	s.Handle("daemon.status", func(ctx context.Context, c *api.Conn, p json.RawMessage) (any, error) {
		d.mu.Lock()
		defer d.mu.Unlock()
		st := Status{Version: d.cfg.Version, PID: os.Getpid(), StartedMs: d.started.UnixMilli(), Socket: d.cfg.Socket, HC: d.hcStatusLocked(), Terminals: len(d.terms), Busy: d.gate.Busy()}
		for p := range d.projects {
			st.Projects = append(st.Projects, p)
		}
		sort.Strings(st.Projects)
		return st, nil
	})

	// daemon.hold {}: 업데이트를 설치하려고 데몬을 끄기 전에 새 요청을 막는다. 부른 연결이 끊기면 풀린다.
	s.Handle("daemon.hold", func(ctx context.Context, c *api.Conn, p json.RawMessage) (any, error) {
		if why := d.gate.Lock(); why != "" {
			return nil, api.Errorf("busy", "%s", why)
		}
		go func() {
			<-c.Done()
			d.gate.Unlock()
		}()
		return map[string]bool{"held": true}, nil
	})

	s.Handle("daemon.stop", func(ctx context.Context, c *api.Conn, p json.RawMessage) (any, error) {
		return api.AfterReply(map[string]bool{"stopping": true}, d.stop), nil
	})

	s.Handle("project.open", func(ctx context.Context, c *api.Conn, p json.RawMessage) (any, error) {
		var in struct {
			Path string `json:"path"`
			Init bool   `json:"init"`
		}
		if err := decode(p, &in); err != nil {
			return nil, err
		}
		abs, err := d.openProject(in.Path, in.Init)
		if err != nil {
			return nil, err
		}
		return map[string]string{"project": abs}, nil
	})

	s.Handle("project.list", func(ctx context.Context, c *api.Conn, p json.RawMessage) (any, error) {
		d.mu.Lock()
		defer d.mu.Unlock()
		out := []string{}
		for p := range d.projects {
			out = append(out, p)
		}
		sort.Strings(out)
		return out, nil
	})

	s.Handle("state.get", func(ctx context.Context, c *api.Conn, p json.RawMessage) (any, error) {
		var in struct {
			Project string `json:"project"`
			All     bool   `json:"all"` // Cera가 띄우지 않은 hc 터미널도 포함
		}
		if err := decode(p, &in); err != nil {
			return nil, err
		}
		st := State{Tasks: []store.Task{}, Workers: []Worker{}}
		var s *store.Store
		if in.Project != "" {
			abs, ps, err := d.project(in.Project)
			if err != nil {
				return nil, err
			}
			st.Project, s = abs, ps
		}
		if s != nil {
			tasks, err := s.Tasks(ctx)
			if err != nil {
				return nil, err
			}
			st.Tasks = append(st.Tasks, tasks...)
		}
		d.mu.Lock()
		st.HC = d.hcStatusLocked()
		st.Seq = d.liveSeq
		for _, t := range d.terms {
			if t.State != "live" {
				continue
			}
			mine := t.Labels["cera.project"] != "" && (st.Project == "" || sameProject(t.Labels["cera.project"], st.Project))
			if !mine && !in.All {
				continue
			}
			st.Workers = append(st.Workers, toWorker(t))
		}
		d.mu.Unlock()
		sort.Slice(st.Workers, func(i, j int) bool { return st.Workers[i].Address < st.Workers[j].Address })
		return st, nil
	})

	d.languageRoutes(s)
	d.agentRoutes(s)
	d.quotaRoutes(s)
	d.engineRoutes(s)
	d.keysRoute(s)
	d.costRoute(s)
	d.workerRoutes(s)
	d.sessionRoutes(s)
	d.landRoutes(s)
	d.syncRoutes(s)
	d.trustRoutes(s)
	d.projectRemoveRoute(s)

	s.Handle("worker.send", func(ctx context.Context, c *api.Conn, p json.RawMessage) (any, error) {
		return d.workerSend(ctx, p)
	})

	// events.subscribe는 실시간 알림을 이 연결로 보낸다. 시작 seq와 터미널 스냅샷부터 보낸다.
	s.Handle("events.subscribe", func(ctx context.Context, c *api.Conn, p json.RawMessage) (any, error) {
		var in struct {
			Project string `json:"project"`
		}
		if err := decode(p, &in); err != nil {
			return nil, err
		}
		d.mu.Lock()
		defer d.mu.Unlock()
		sub := d.subs[c]
		if sub != nil && !sameProject(sub.project, in.Project) {
			return nil, api.Errorf("bad_params", "already subscribed to another project")
		}
		terminals := []hc.Terminal{}
		for _, t := range d.terms {
			if in.Project == "" || sameProject(in.Project, t.Labels["cera.project"]) {
				terminals = append(terminals, t)
			}
		}
		snapshot := map[string]any{"seq": d.liveSeq, "terminals": terminals}
		if sub != nil {
			return snapshot, nil
		}
		sub = &subscription{project: in.Project, events: make(chan liveEvent, 257)}
		d.subs[c] = sub
		// 스냅샷을 쓰는 동안 들어온 알림은 큐에 보관한다.
		ready := make(chan struct{})
		go d.sendEvents(ctx, c, sub, ready)
		return api.AfterReply(snapshot, func() { close(ready) }), nil
	})
}

func (d *Daemon) sendEvents(ctx context.Context, c *api.Conn, sub *subscription, ready <-chan struct{}) {
	defer func() { d.mu.Lock(); delete(d.subs, c); d.mu.Unlock() }()
	select {
	case <-ready:
	case <-ctx.Done():
		return
	}
	hb := time.NewTicker(15 * time.Second)
	defer hb.Stop()
	for {
		select {
		case e := <-sub.events:
			if e.Type == "missed" {
				d.mu.Lock()
				sub.missed = false
				d.mu.Unlock()
			}
			if c.Notify("event", e) != nil {
				return
			}
		case <-hb.C:
			d.mu.Lock()
			cur := d.liveSeq
			d.mu.Unlock()
			if c.Notify("heartbeat", map[string]uint64{"seq": cur}) != nil {
				return
			}
		case <-c.Done():
			return
		case <-ctx.Done():
			return
		}
	}
}

// SendResult는 worker.send 결과다.
type SendResult struct {
	Delivered string `json:"delivered"` // started(작업 시작 확인), pasted(입력은 됐지만 시작 확인 못 함), duplicate
	Turn      uint64 `json:"turn"`
}

func (d *Daemon) workerSend(ctx context.Context, p json.RawMessage) (any, error) {
	var in struct {
		Address string `json:"address"`
		Text    string `json:"text"`
		Key     string `json:"key"` // 멱등성 키: 같은 키는 한 번만 보낸다
	}
	if err := decode(p, &in); err != nil {
		return nil, err
	}
	if in.Address == "" || strings.TrimSpace(in.Text) == "" {
		return nil, api.Errorf("bad_params", "address and text are required")
	}
	if in.Key != "" {
		if r, ok := d.sent.get(in.Key); ok {
			r.Delivered = "duplicate"
			return r, nil
		}
	}
	d.mu.Lock()
	c := d.hcc
	t, known := d.terms[in.Address]
	d.mu.Unlock()
	if c == nil {
		return nil, api.Errorf("hc_unavailable", "not connected to herdr-core")
	}
	if !known || t.State != "live" {
		return nil, api.Errorf("not_found", "no live terminal %s", in.Address)
	}
	if t.Status != nil && t.Status.State == "blocked" {
		return nil, api.Errorf("blocked", "%s is waiting for an answer (%s): answer it in the terminal first", in.Address, t.Status.Kind)
	}
	// 신뢰 창이 떠 있을 때 글+Enter를 보내면 기본 선택 "아니오(종료)"가 골라진다.
	if d.screenShowsTrust(ctx, in.Address) {
		return nil, api.Errorf("blocked", "에이전트가 이 폴더를 신뢰할지 묻고 있습니다. 위의 배너에서 [예]를 누른 뒤 보내 주세요")
	}
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	r, err := c.Send(cctx, in.Address, in.Text, hc.SendOpt{})
	if err != nil {
		var he *hc.Error
		if errors.As(err, &he) && he.Data.Kind != "" {
			return nil, api.Errorf(he.Data.Kind, "%s", he.Message)
		}
		return nil, err
	}
	out := SendResult{Delivered: "pasted", Turn: r.Turn}
	if r.Started != nil && *r.Started {
		out.Delivered = "started"
	}
	if in.Key != "" {
		d.sent.put(in.Key, out)
	}
	return out, nil
}

func toWorker(t hc.Terminal) Worker {
	w := Worker{Address: t.Address, Name: t.Name, Agent: t.Agent, State: t.State, Turn: t.Turn, Cwd: t.Cwd, Labels: t.Labels, Task: t.Labels["cera.task"]}
	if t.Status != nil {
		w.Status, w.Kind, w.Msg = t.Status.State, t.Status.Kind, t.Status.Msg
		if w.Agent == "" {
			w.Agent = t.Status.App
		}
	}
	w.Where = t.Labels["where"]
	return w
}

func sameProject(a, b string) bool {
	if a == "" || b == "" {
		return a == b
	}
	a, b = filepath.Clean(a), filepath.Clean(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}
