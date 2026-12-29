package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/wlsdn020416/cera/internal/hc"

	"github.com/wlsdn020416/cera/internal/api"
	"github.com/wlsdn020416/cera/internal/engine"
	"github.com/wlsdn020416/cera/internal/store"
)

// 실행 결과를 대상 브랜치에 합치기. 설계: docs/02-설계.md "main에 합치기".

// LandCommit은 합칠 커밋 한 개다.
type LandCommit struct {
	SHA     string `json:"sha"`
	Subject string `json:"subject"`
}

// LandPreview는 run.land_preview 결과다. Blocked가 비어 있으면 합칠 수 있다.
type LandPreview struct {
	Run           int64        `json:"run"`
	Target        string       `json:"target"`         // 합칠 대상 브랜치(예: main)
	Branch        string       `json:"branch"`         // 실행 브랜치(예: cera/run-3)
	Commits       []LandCommit `json:"commits"`        // 대상에 없는 실행 브랜치 커밋(최신순)
	Stat          string       `json:"stat"`           // git diff --stat 요약
	Files         []string     `json:"files"`          // 바뀌는 파일
	Already       bool         `json:"already"`        // 이미 합쳐져 있음
	FastForward   bool         `json:"fast_forward"`   // 병합 커밋 없이 앞으로 감기만 하면 됨
	ConflictFiles []string     `json:"conflict_files"` // 합치면 충돌하는 파일(있으면 합칠 수 없음)
	Dirty         []string     `json:"dirty"`          // 대상 브랜치가 체크아웃된 폴더의 커밋 안 된 변경(있으면 합칠 수 없음)
	CheckedOutAt  string       `json:"checked_out_at"` // 대상 브랜치가 체크아웃된 폴더(없으면 빈 값)
	Resolving     bool         `json:"resolving"`      // 대상 브랜치의 최신 내용을 받아와 충돌을 푸는 중
	Worktree      string       `json:"worktree"`       // 실행 worktree
	Blocked       string       `json:"blocked"`        // 합칠 수 없는 이유(한국어 한 줄). 빈 값이면 합칠 수 있음
}

// LandResult는 run.land 결과다.
type LandResult struct {
	Run         int64    `json:"run"`
	Target      string   `json:"target"`
	Commit      string   `json:"commit"` // 합친 뒤 대상 브랜치의 커밋
	FastForward bool     `json:"fast_forward"`
	Already     bool     `json:"already"`
	Cleaned     []string `json:"cleaned"` // 정리한 worktree·브랜치
}

func (d *Daemon) landRoutes(s *api.Server) {
	// run.land_preview {project, run}: 합치기 전 점검(아무것도 바꾸지 않음).
	s.Handle("run.land_preview", d.withEngine(func(ctx context.Context, e *engine.Engine, st *store.Store, p json.RawMessage) (any, error) {
		var in projectParams
		if err := decode(p, &in); err != nil {
			return nil, err
		}
		v, err := e.LandPreview(ctx, in.Run)
		if err != nil {
			return nil, storeErr(err)
		}
		out := LandPreview{Run: v.Run, Target: v.Target, Branch: v.Branch, Commits: []LandCommit{}, Stat: v.Stat, Files: v.Files,
			Already: v.Already, FastForward: v.FastForward, ConflictFiles: v.ConflictFiles, Dirty: v.Dirty, CheckedOutAt: v.CheckedOutAt, Resolving: v.Resolving, Worktree: v.Worktree, Blocked: v.Blocked}
		for _, c := range v.Commits {
			out.Commits = append(out.Commits, LandCommit{SHA: c.SHA, Subject: c.Subject})
		}
		return out, nil
	}))

	// run.land {project, run, cleanup, key}: 실행 브랜치를 대상 브랜치에 합친다. 같은 key는 한 번만.
	s.Handle("run.land", d.withEngine(func(ctx context.Context, e *engine.Engine, st *store.Store, p json.RawMessage) (any, error) {
		var in struct {
			projectParams
			Cleanup bool `json:"cleanup"`
		}
		if err := decode(p, &in); err != nil {
			return nil, err
		}
		if in.Key != "" {
			if prev, ok, _ := st.Request(ctx, "land:"+in.Key); ok {
				return prev, nil
			}
		}
		v, err := e.Land(ctx, in.Run, in.Cleanup)
		switch {
		case errors.Is(err, engine.ErrLandConflict):
			return nil, api.Errorf("conflict", "%v", err)
		case errors.Is(err, engine.ErrLandDirty):
			return nil, api.Errorf("dirty", "%v", err)
		case errors.Is(err, engine.ErrLandState):
			return nil, api.Errorf("bad_state", "%v", err)
		case err != nil:
			return nil, storeErr(err)
		}
		out := LandResult{Run: v.Run, Target: v.Target, Commit: v.Commit, FastForward: v.FastForward, Already: v.Already, Cleaned: v.Cleaned}
		if in.Key != "" {
			_ = st.SaveRequest(ctx, "land:"+in.Key, "run.land", out)
		}
		return out, nil
	}))
}

// SyncResult는 run.sync 결과다.
type SyncResult struct {
	Run       int64    `json:"run"`
	Target    string   `json:"target"`
	Branch    string   `json:"branch"`
	Worktree  string   `json:"worktree"`
	Commit    string   `json:"commit"`    // 충돌 없이 받아왔으면 새 커밋
	Already   bool     `json:"already"`   // 이미 최신
	Conflicts []string `json:"conflicts"` // 충돌 파일(해결 작업자가 푼다)
	Resolver  *Worker  `json:"resolver,omitempty"`
}

func (d *Daemon) syncRoutes(s *api.Server) {
	// run.sync {project, run, agent}: 대상 브랜치의 최신 내용을 실행 브랜치로 받아온다. 충돌이 나면 agent(claude|codex)로
	// 실행 worktree에 해결 작업자 터미널을 띄운다(agent가 비면 띄우지 않는다).
	s.Handle("run.sync", d.withEngine(func(ctx context.Context, e *engine.Engine, st *store.Store, p json.RawMessage) (any, error) {
		var in struct {
			projectParams
			Agent string `json:"agent"`
		}
		if err := decode(p, &in); err != nil {
			return nil, err
		}
		if in.Agent != "" && in.Agent != "claude" && in.Agent != "codex" {
			return nil, api.Errorf("bad_params", "agent must be claude, codex or empty")
		}
		v, err := e.SyncRun(ctx, in.Run)
		if errors.Is(err, engine.ErrLandState) {
			return nil, api.Errorf("bad_state", "%v", err)
		} else if err != nil {
			return nil, storeErr(err)
		}
		out := SyncResult{Run: v.Run, Target: v.Target, Branch: v.Branch, Worktree: v.Worktree, Commit: v.Commit, Already: v.Already, Conflicts: v.Conflicts}
		if len(v.Conflicts) == 0 || in.Agent == "" {
			return out, nil
		}
		w, err := d.startResolver(ctx, e.Config().Root, v, in.Agent)
		if err != nil {
			return nil, api.Errorf("resolver_failed", "충돌은 실행 worktree(%s)에 남아 있습니다. 해결 작업자를 띄우지 못했습니다: %v", v.Worktree, err)
		}
		out.Resolver = &w
		return out, nil
	}))

	// run.sync_abort {project, run}: 받아오던 병합을 취소한다(실행 브랜치는 받아오기 전으로 돌아간다).
	s.Handle("run.sync_abort", d.withEngine(func(ctx context.Context, e *engine.Engine, st *store.Store, p json.RawMessage) (any, error) {
		var in projectParams
		if err := decode(p, &in); err != nil {
			return nil, err
		}
		if err := e.AbortSync(ctx, in.Run); err != nil {
			return nil, storeErr(err)
		}
		return map[string]bool{"aborted": true}, nil
	}))
}

// startResolver는 실행 worktree에서 충돌 해결 작업자 터미널을 띄운다(앱에서 띄운 세션과 같은 취급).
func (d *Daemon) startResolver(ctx context.Context, project string, v engine.SyncResult, agent string) (Worker, error) {
	prompt := engine.ResolvePrompt(v, d.resolvedLanguage())
	argv := []string{"claude", "--permission-mode", "acceptEdits", prompt}
	if agent == "codex" {
		argv = []string{"codex", "--no-daemon", prompt}
	}
	hcc, err := (&hcRuntime{d: d}).client()
	if err != nil {
		return Worker{}, err
	}
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	title := fmt.Sprintf("충돌 해결 #%d", v.Run)
	spec := hc.RunSpec{Argv: argv, Name: hcName(agent, fmt.Sprintf("resolve-run-%d", v.Run)), Cwd: v.Worktree, Labels: map[string]string{
		"cera.project": project, "cera.session": "1", "cera.agent": agent, "cera.title": title,
	}}
	t, err := hcc.Run(cctx, spec)
	if err != nil {
		return Worker{}, err
	}
	return toWorker(t), nil
}
