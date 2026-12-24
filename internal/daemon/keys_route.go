package daemon

import (
	"context"
	"encoding/json"
	"time"

	"github.com/wlsdn020416/cera/internal/api"
)

// task.keys {project, task, keys | answer, key}: 막힘 배너의 빠른 버튼(예/아니오 등). 작업의 터미널에 논리 키를 보낸다.
// 사람이 누른 버튼만 이 길로 온다(엔진은 쓰지 않는다). 같은 key는 한 번만.
func (d *Daemon) keysRoute(s *api.Server) {
	s.Handle("task.keys", func(ctx context.Context, c *api.Conn, p json.RawMessage) (any, error) {
		var in struct {
			Project string   `json:"project"`
			Task    int64    `json:"task"`
			Keys    []string `json:"keys"`
			Answer  string   `json:"answer"` // "yes"|"no": 화면의 선택 창을 읽어 그 답으로 옮겨 누른다
			Key     string   `json:"key"`
		}
		if err := decode(p, &in); err != nil {
			return nil, err
		}
		if in.Answer != "" && in.Answer != "yes" && in.Answer != "no" {
			return nil, api.Errorf("bad_params", "answer must be yes or no")
		}
		if in.Answer == "" && (len(in.Keys) == 0 || len(in.Keys) > 16) {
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
		keys := in.Keys
		if in.Answer != "" {
			screen, err := hcc.Read(cctx, t.Terminal, 0)
			if err != nil {
				return nil, err
			}
			keys = answerKeys(screenText(screen), in.Answer)
			if len(keys) == 0 {
				return nil, api.Errorf("no_choice", "화면에서 \"예\" 선택지를 찾지 못했습니다. 터미널에서 직접 골라 주세요(직접 입력을 켜고 방향키로 고른 뒤 Enter).")
			}
		}
		if err := hcc.Keys(cctx, t.Terminal, keys); err != nil {
			return nil, err
		}
		out := map[string]any{"sent": true, "terminal": t.Terminal, "keys": keys}
		if in.Key != "" {
			_ = st.SaveRequest(ctx, "keys:"+in.Key, "task.keys", out)
		}
		return out, nil
	})
}
