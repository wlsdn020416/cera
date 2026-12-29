package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/wlsdn020416/cera/internal/api"
	"github.com/wlsdn020416/cera/internal/meter"
	"github.com/wlsdn020416/cera/internal/store"
)

const (
	meterEvery  = 15 * time.Second
	meterLinger = 30 * time.Minute // 끝난 작업도 이만큼은 더 읽는다(기록 파일이 늦게 닫힘)
	meterRuns   = 10               // 최근 실행 몇 개까지 볼지
)

// meterState는 측정 루프가 마지막으로 본 Codex 사용 한도다(프로젝트 공통이라 데몬에 하나).
type meterState struct {
	mu     sync.Mutex
	limits *meter.Limits
}

func (m *meterState) setLimits(l *meter.Limits) {
	if l == nil {
		return
	}
	m.mu.Lock()
	if m.limits == nil || l.SeenMs >= m.limits.SeenMs {
		m.limits = l
	}
	m.mu.Unlock()
}

func (m *meterState) get() *meter.Limits {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.limits == nil {
		return nil
	}
	l := *m.limits
	return &l
}

var meterLimits meterState

// meterLoop는 프로젝트의 작업자 대화 기록을 주기적으로 읽어 usage 표에 반영한다.
func (d *Daemon) meterLoop(ctx context.Context, project string, st *store.Store) {
	t := time.NewTimer(2 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		changed, err := measureProject(ctx, st, meter.ClaudeHome(), meter.CodexHome(), time.Now())
		if err != nil && ctx.Err() == nil {
			d.log.Printf("meter %s: %v", project, err)
		}
		if changed {
			d.mu.Lock()
			d.broadcastLocked(liveEvent{Type: "cost", Project: project}, project)
			d.mu.Unlock()
		}
		if err := st.Backup(ctx, time.Now()); err != nil && ctx.Err() == nil {
			d.log.Printf("backup %s: %v", project, err)
		}
		t.Reset(meterEvery)
	}
}

// measureProject는 최근 실행의 작업마다 기록 파일을 읽어 저장한다. 값이 바뀌었으면 true.
func measureProject(ctx context.Context, st *store.Store, claudeHome, codexHome string, now time.Time) (bool, error) {
	runs, err := st.Runs(ctx)
	if err != nil {
		return false, err
	}
	if len(runs) > meterRuns { // 최신순
		runs = runs[:meterRuns]
	}
	changed := false
	for _, r := range runs {
		if r.State == "draft" {
			continue
		}
		tasks, err := st.RunTasks(ctx, r.ID)
		if err != nil {
			return changed, err
		}
		for _, t := range tasks {
			if t.Worktree == "" && t.SessionID == "" {
				continue
			}
			if (t.State == "merged" || t.State == "failed") && now.Sub(time.UnixMilli(t.Updated)) > meterLinger {
				continue
			}
			c, err := measureTask(ctx, st, r, t, claudeHome, codexHome)
			if err != nil {
				return changed, err
			}
			changed = changed || c
		}
	}
	return changed, nil
}

func measureTask(ctx context.Context, st *store.Store, r store.Run, t store.TaskRow, claudeHome, codexHome string) (bool, error) {
	var sessions []meter.Session
	agent := t.Agent
	switch {
	case t.SessionID != "": // Claude: 엔진이 정한 세션 ID로 정확히 잇는다
		s, ok, err := meter.Claude(claudeHome, t.SessionID)
		if err != nil {
			return false, err
		}
		if ok {
			sessions = append(sessions, s)
		}
		agent = "claude"
	case t.Worktree != "" && agent != "claude": // Codex 등: worktree 경로와 실행 시작 시각으로 잇는다
		ss, lim, err := meter.Codex(codexHome, t.Worktree, time.UnixMilli(r.CreatedMs))
		if err != nil {
			return false, err
		}
		meterLimits.setLimits(lim)
		sessions = ss
		if agent == "" {
			agent = "codex"
		}
	}
	changed := false
	for _, s := range sessions {
		c, err := st.UpsertUsage(ctx, store.UsageRow{
			RunID: r.ID, TaskID: t.ID, Role: "worker", Source: fmt.Sprintf("worker:%d:%s:%s", t.ID, agent, s.ID),
			Model: s.Usage.Model, Input: s.Usage.Input, CacheWrite: s.Usage.CacheWrite, CacheRead: s.Usage.CacheRead,
			Output: s.Usage.Output, Measured: true,
		})
		if err != nil {
			return changed, err
		}
		changed = changed || c
	}
	return changed, nil
}

// CostView는 cost.get 응답이다.
type CostView struct {
	Run     store.Cost    `json:"run"`              // 요청한 실행(없으면 가장 최근 실행)
	Project store.Cost    `json:"project"`          // 프로젝트 전체
	Limits  *meter.Limits `json:"limits,omitempty"` // Codex 사용 한도(마지막으로 본 값)
}

func (d *Daemon) costRoute(s *api.Server) {
	// cost.get {project, run?}: 작업·판단 토큰.
	s.Handle("cost.get", func(ctx context.Context, c *api.Conn, p json.RawMessage) (any, error) {
		var in struct {
			Project string `json:"project"`
			Run     int64  `json:"run"`
		}
		if err := decode(p, &in); err != nil {
			return nil, err
		}
		_, st, err := d.project(in.Project)
		if err != nil {
			return nil, err
		}
		if st == nil {
			return nil, api.Errorf("not_found", "project store is not open")
		}
		run := in.Run
		if run == 0 {
			runs, err := st.Runs(ctx)
			if err != nil {
				return nil, err
			}
			if len(runs) > 0 {
				run = runs[0].ID // 최신순
			}
		}
		var out CostView
		if run != 0 {
			if out.Run, err = st.CostOf(ctx, run); err != nil {
				return nil, err
			}
		}
		if out.Project, err = st.CostOf(ctx, 0); err != nil {
			return nil, err
		}
		out.Limits = meterLimits.get()
		return out, nil
	})
}
