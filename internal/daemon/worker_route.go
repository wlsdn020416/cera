package daemon

import (
	"context"
	"encoding/json"
	"path/filepath"
	"sync"
	"time"

	"github.com/wlsdn020416/cera/internal/api"
	"github.com/wlsdn020416/cera/internal/claudeinv"
	"github.com/wlsdn020416/cera/internal/engine"
	"github.com/wlsdn020416/cera/internal/skillshare"
)

func (d *Daemon) workerFile() string { return filepath.Join(d.cfg.Home, "worker.json") }

// connectorCache는 `claude mcp list`(몇 초 걸림) 결과를 잠깐 기억한다.
var connectorCache struct {
	sync.Mutex
	at   time.Time
	list []claudeinv.MCPServer
	err  string
}

func connectors(ctx context.Context, refresh bool) ([]claudeinv.MCPServer, string) {
	connectorCache.Lock()
	defer connectorCache.Unlock()
	if !refresh && !connectorCache.at.IsZero() && time.Since(connectorCache.at) < 10*time.Minute {
		return connectorCache.list, connectorCache.err
	}
	list, err := claudeinv.Connectors(ctx)
	connectorCache.at, connectorCache.list, connectorCache.err = time.Now(), list, ""
	if err != nil {
		connectorCache.err = err.Error()
	}
	return connectorCache.list, connectorCache.err
}

// WorkerView는 설정창에 보여 줄 작업자 설정과 이 PC의 스킬·플러그인·MCP 목록이다.
type WorkerView struct {
	Settings       engine.WorkerSettings `json:"settings"`
	Inventory      claudeinv.Inventory   `json:"inventory"`
	ConnectorError string                `json:"connector_error,omitempty"`
}

func (d *Daemon) workerRoutes(s *api.Server) {
	skills := skillshare.New()
	// skills.get: AI 도구별 스킬과 동기화하면 바뀔 내용(파일은 바꾸지 않는다).
	s.Handle("skills.get", func(ctx context.Context, c *api.Conn, p json.RawMessage) (any, error) {
		return skills.Load(ctx), nil
	})
	// skills.sync {key}: skills.get에서 본 내용 그대로일 때만 동기화한다.
	s.Handle("skills.sync", func(ctx context.Context, c *api.Conn, p json.RawMessage) (any, error) {
		var in struct {
			Key string `json:"key"`
		}
		if err := decode(p, &in); err != nil {
			return nil, err
		}
		v, err := skills.Sync(ctx, in.Key)
		if err != nil {
			return nil, api.Errorf("sync_failed", "%v", err)
		}
		return v, nil
	})
	// worker.get {project?, refresh?}: 작업자 설정과 고를 수 있는 목록.
	s.Handle("worker.get", func(ctx context.Context, c *api.Conn, p json.RawMessage) (any, error) {
		var in struct {
			Project string `json:"project"`
			Refresh bool   `json:"refresh"`
		}
		if err := decode(p, &in); err != nil {
			return nil, err
		}
		ws, err := engine.LoadWorkerSettings(d.workerFile())
		if err != nil {
			return nil, api.Errorf("bad_config", "worker.json: %v", err)
		}
		inv := claudeinv.Load(claudeinv.Home(), in.Project)
		conns, cerr := connectors(ctx, in.Refresh)
		inv.MCP = append(inv.MCP, conns...)
		return WorkerView{Settings: ws, Inventory: inv, ConnectorError: cerr}, nil
	})
	// worker.set {settings}: 저장. 다음에 띄우는 작업자부터 적용된다.
	s.Handle("worker.set", func(ctx context.Context, c *api.Conn, p json.RawMessage) (any, error) {
		var in struct {
			Settings engine.WorkerSettings `json:"settings"`
		}
		if err := decode(p, &in); err != nil {
			return nil, err
		}
		ws := in.Settings
		// 고르지 않은 커넥터를 막으려면 이름을 알아야 한다: 지금 아는 커넥터 이름을 함께 저장한다.
		conns, _ := connectors(ctx, false)
		ws.KnownConnectors = nil
		for _, m := range conns {
			ws.KnownConnectors = append(ws.KnownConnectors, m.Name)
		}
		if err := engine.SaveWorkerSettings(d.workerFile(), ws); err != nil {
			return nil, err
		}
		return ws, nil
	})
}
