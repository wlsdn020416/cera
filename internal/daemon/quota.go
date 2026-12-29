package daemon

import (
	"context"
	"encoding/json"

	"github.com/wlsdn020416/cera/internal/api"
	"github.com/wlsdn020416/cera/internal/quota"
)

func (d *Daemon) quotaRoutes(s *api.Server) {
	// quota.get: 보관한 사용 한도. 새로 조회하지 않는다.
	s.Handle("quota.get", func(ctx context.Context, c *api.Conn, p json.RawMessage) (any, error) {
		return d.quota.Get(), nil
	})
	// quota.refresh {force}: Codex를 조회한 뒤 전체 값. 조회 실패는 오류가 아니라 state에 담긴다.
	s.Handle("quota.refresh", func(ctx context.Context, c *api.Conn, p json.RawMessage) (any, error) {
		var in struct {
			Force bool `json:"force"`
		}
		if err := decode(p, &in); err != nil {
			return nil, err
		}
		return d.quota.Refresh(ctx, in.Force)
	})
	// quota.claude {usage}: cera statusline이 부른다.
	s.Handle("quota.claude", func(ctx context.Context, c *api.Conn, p json.RawMessage) (any, error) {
		var in struct {
			Usage []quota.Usage `json:"usage"`
		}
		if err := decode(p, &in); err != nil {
			return nil, err
		}
		d.quota.SetClaude(in.Usage)
		return true, nil
	})
}

// workerDone은 Codex 작업이 끝났을 때 사용 한도를 뒤에서 다시 읽는다. 엔진을 기다리게 하지 않는다.
func (d *Daemon) workerDone(agent string) {
	if agent == "codex" {
		d.quota.Auto()
	}
}
