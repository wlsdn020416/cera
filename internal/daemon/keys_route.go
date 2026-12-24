package daemon

import (
	"context"
	"encoding/json"
	"time"

	"github.com/wlsdn020416/cera/internal/api"
)

// task.keys {project, task, keys, key}: 막힘 배너의 빠른 버튼(예/아니오 등). 작업의 터미널에 논리 키를 보낸다.
// 사람이 누른 버튼만 이 길로 온다(엔진은 쓰지 않는다). 같은 key는 한 번만.
func (d *Daemon) keysRoute(s *api.Server) {
	s.Handle("task.keys", func(ctx context.Context, c *api.Conn, p json.RawMessage) (any, error) {
		var in struct {
			Project string   `json:"project"`
			Task    int64    `json:"task"`
			Keys    []string `json:"keys"`
			Key     string   `json:"key"`
		}
		if err := decode(p, &in); err != nil {
			return nil, err
		}
		if len(in.Keys) == 0 || len(in.Keys) > 16 {
			return nil, api.Errorf("bad_params", "keys must have 1..16 items")
		}
		_, st, err := d.project(in.Project)
		if err != nil {
			return nil, err
		}
		if in.Key != "" {
			if prev, ok, _ := st.Request(ctx, "keys:"+in.Key); ok {
				return prev, nil
			}
		}
		t, err := st.Task(ctx, in.Task)
		if err != nil {
			return nil, storeErr(err)
		}
		if t.Terminal == "" {
			return nil, api.Errorf("not_found", "task %d has no worker", in.Task)
		}
		hcc, err := (&hcRuntime{d: d}).client()
		if err != nil {
			return nil, api.Errorf("hc_unavailable", "%v", err)
		}
		cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		if err := hcc.Keys(cctx, t.Terminal, in.Keys); err != nil {
			return nil, err
		}
		out := map[string]any{"sent": true, "terminal": t.Terminal}
		if in.Key != "" {
			_ = st.SaveRequest(ctx, "keys:"+in.Key, "task.keys", out)
		}
		return out, nil
	})
}
