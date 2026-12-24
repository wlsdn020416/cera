package daemon

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/wlsdn020416/cera/internal/api"
)

// project.remove {path}: 프로젝트를 Cera 목록에서 뺀다. 폴더와 .cera 기록(실행·작업 이력)은 지우지 않으므로
// 다시 폴더 열기로 등록하면 이력이 그대로 돌아온다. 돌고 있는 실행이나 살아 있는 터미널이 있으면 거부한다.
func (d *Daemon) projectRemoveRoute(s *api.Server) {
	s.Handle("project.remove", func(ctx context.Context, c *api.Conn, p json.RawMessage) (any, error) {
		var in struct {
			Path string `json:"path"`
		}
		if err := decode(p, &in); err != nil {
			return nil, err
		}
		d.mu.Lock()
		abs := d.projectPath(in.Path)
		st, ok := d.projects[abs]
		if !ok {
			d.mu.Unlock()
			return nil, api.Errorf("not_found", "not a registered project: %s", in.Path)
		}
		live := 0
		for _, t := range d.terms {
			if t.State == "live" && sameProject(t.Labels["cera.project"], abs) {
				live++
			}
		}
		d.mu.Unlock()
		if live > 0 {
			return nil, api.Errorf("busy", "이 프로젝트에서 cera가 띄운 터미널 %d개가 아직 살아 있습니다. 먼저 닫아 주세요(실행 멈춤, 터미널 닫기)", live)
		}
		if st != nil {
			if runs, err := st.Runs(ctx, "running"); err == nil && len(runs) > 0 {
				return nil, api.Errorf("busy", "실행 #%d 이(가) 돌고 있습니다. 먼저 멈춰 주세요", runs[0].ID)
			}
		}
		d.mu.Lock()
		if stop := d.stops[abs]; stop != nil {
			stop()
		}
		delete(d.stops, abs)
		delete(d.engines, abs)
		delete(d.projects, abs)
		err := d.saveProjectsLocked()
		if err != nil {
			d.projects[abs] = st // 저장 실패: 되돌린다
		}
		d.mu.Unlock()
		if err != nil {
			return nil, fmt.Errorf("projects.json: %w", err)
		}
		if st != nil {
			st.Close()
		}
		d.log.Printf("project removed from list: %s", abs)
		return map[string]string{"removed": abs}, nil
	})
}
