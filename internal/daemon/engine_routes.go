package daemon

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/wlsdn020416/cera/internal/api"
	"github.com/wlsdn020416/cera/internal/engine"
	"github.com/wlsdn020416/cera/internal/store"
)

// RunView는 실행 하나와 그 작업들이다.
type RunView struct {
	store.Run
	Tasks []store.TaskRow `json:"tasks"`
	// TargetBranch는 결과를 합칠 브랜치다(합쳤으면 합친 브랜치). 아직 정하지 않은 초안은 빈 값.
	TargetBranch string `json:"target_branch"`
	// TargetCheckedOut이면 그 브랜치가 어느 작업 폴더에 열려 있어 합칠 때 그 폴더의 파일도 바뀐다.
	TargetCheckedOut bool `json:"target_checked_out"`
}

type projectParams struct {
	AutoMerge *bool  `json:"auto_merge,omitempty"`
	Project   string `json:"project"`
	Run       int64  `json:"run"`
	Task      int64  `json:"task"`
	Key       string `json:"key"`
	// Branch는 run.start에서 합칠 브랜치 선택이다. 없으면 지금 체크아웃된 브랜치를 쓴다(예전 방식).
	Branch *engine.BranchChoice `json:"branch,omitempty"`
}

func storeErr(err error) error {
	if errors.Is(err, store.ErrNotFound) {
		return api.Errorf("not_found", "%v", err)
	}
	return err
}

func (d *Daemon) runView(ctx context.Context, e *engine.Engine, st *store.Store, id int64) (RunView, error) {
	return runViewAt(ctx, st, id, e.Heads(ctx))
}

func runViewAt(ctx context.Context, st *store.Store, id int64, heads engine.Heads) (RunView, error) {
	r, err := st.Run(ctx, id)
	if err != nil {
		return RunView{}, storeErr(err)
	}
	tasks, err := st.RunTasks(ctx, id)
	if tasks == nil {
		tasks = []store.TaskRow{}
	}
	// 편집할 수 있는 초안에만 본문을 실어 최근 실행 목록이 커지지 않게 한다.
	if r.State != "draft" {
		for i := range tasks {
			tasks[i].SpecBody = nil
		}
	}
	v := RunView{Run: r, Tasks: tasks}
	v.TargetBranch, v.TargetCheckedOut = heads.Target(r)
	return v, err
}

// withEngine은 params에서 프로젝트를 찾아 엔진과 저장소를 넘긴다.
func (d *Daemon) withEngine(fn func(ctx context.Context, e *engine.Engine, st *store.Store, p json.RawMessage) (any, error)) api.Handler {
	return func(ctx context.Context, c *api.Conn, p json.RawMessage) (any, error) {
		var pp projectParams
		if err := decode(p, &pp); err != nil {
			return nil, err
		}
		abs, e, err := d.engineFor(ctx, pp.Project)
		if err != nil {
			return nil, err
		}
		_, st, err := d.project(abs)
		if err != nil {
			return nil, err
		}
		return fn(ctx, e, st, p)
	}
}

func (d *Daemon) engineRoutes(s *api.Server) {
	d.chatRoutes(s)
	d.goalRoutes(s)

	// plan.create {project, goal, key, chat}: 계획 판단(수십 초 걸릴 수 있다) → draft 실행
	s.Handle("plan.create", d.withEngine(func(ctx context.Context, e *engine.Engine, st *store.Store, p json.RawMessage) (any, error) {
		var in struct {
			Goal string `json:"goal"`
			Key  string `json:"key"`
			Chat string `json:"chat"` // 목표를 다듬은 대화 ID(선택)
		}
		if err := decode(p, &in); err != nil {
			return nil, err
		}
		if in.Key != "" {
			if prev, ok, _ := st.Request(ctx, "plan:"+in.Key); ok {
				var v RunView
				if json.Unmarshal(prev, &v) == nil {
					return d.runView(ctx, e, st, v.ID)
				}
			}
		}
		run, _, err := e.CreatePlan(ctx, in.Goal)
		if err != nil {
			return nil, api.Errorf("plan_failed", "%v", err)
		}
		if err := st.ClaimChat(ctx, run.ID, in.Chat); err != nil {
			d.log.Printf("run %d: chat usage: %v", run.ID, err)
		}
		v, err := d.runView(ctx, e, st, run.ID)
		if err == nil && in.Key != "" {
			_ = st.SaveRequest(ctx, "plan:"+in.Key, "plan.create", v)
		}
		return v, err
	}))

	// plan.edit {project, run, edit}: 작업 ID로 초안 하나를 편집하고 최신 목록을 돌려준다.
	s.Handle("plan.edit", d.withEngine(func(ctx context.Context, e *engine.Engine, st *store.Store, p json.RawMessage) (any, error) {
		var in struct {
			Run  int64           `json:"run"`
			Edit engine.PlanEdit `json:"edit"`
		}
		if err := decode(p, &in); err != nil || in.Run <= 0 {
			return nil, api.Errorf("bad_params", "실행 번호와 계획 편집 내용을 확인하세요")
		}
		if err := e.EditPlan(ctx, in.Run, in.Edit); err != nil {
			return nil, api.Errorf("edit_failed", "%v", err)
		}
		return d.runView(ctx, e, st, in.Run)
	}))

	s.Handle("concurrency.get", d.withEngine(func(ctx context.Context, e *engine.Engine, st *store.Store, p json.RawMessage) (any, error) {
		return e.Config().Concurrency, nil
	}))
	s.Handle("concurrency.set", d.withEngine(func(ctx context.Context, e *engine.Engine, st *store.Store, p json.RawMessage) (any, error) {
		var in struct {
			Concurrency int `json:"concurrency"`
		}
		if err := decode(p, &in); err != nil {
			return nil, api.Errorf("bad_params", "동시 작업 수는 정수여야 합니다")
		}
		if err := e.SetConcurrency(in.Concurrency); err != nil {
			return nil, api.Errorf("bad_config", "%v", err)
		}
		return in.Concurrency, nil
	}))

	runOp := func(op func(context.Context, *engine.Engine, projectParams) (store.Run, error)) api.Handler {
		return d.withEngine(func(ctx context.Context, e *engine.Engine, st *store.Store, p json.RawMessage) (any, error) {
			var in projectParams
			if err := decode(p, &in); err != nil {
				return nil, err
			}
			if in.Run == 0 {
				return nil, api.Errorf("bad_params", "run is required")
			}
			if _, err := op(ctx, e, in); err != nil {
				var bad *engine.BranchError
				if errors.As(err, &bad) {
					return nil, api.Errorf("bad_branch", "%v", err)
				}
				return nil, api.Errorf("run_failed", "%v", storeErr(err))
			}
			return d.runView(ctx, e, st, in.Run)
		})
	}
	s.Handle("plan.accept", runOp(func(ctx context.Context, e *engine.Engine, in projectParams) (store.Run, error) {
		return e.AcceptPlan(ctx, in.Run)
	}))
	// run.start {project, run, auto_merge, branch}: 계획을 확정하고 시작한다. branch는 {mode, name, current}(engine.BranchChoice).
	// 브랜치를 쓸 수 없으면 bad_branch 오류이고 계획은 초안으로 남는다.
	s.Handle("run.start", runOp(func(ctx context.Context, e *engine.Engine, in projectParams) (store.Run, error) {
		auto := e.Config().AutoMergeChecked
		if in.AutoMerge != nil {
			auto = *in.AutoMerge
		}
		if _, err := e.AcceptOnBranch(ctx, in.Run, auto, in.Branch); err != nil {
			return store.Run{}, err
		}
		return e.StartRun(ctx, in.Run)
	}))
	s.Handle("run.stop", runOp(func(ctx context.Context, e *engine.Engine, in projectParams) (store.Run, error) {
		return e.StopRun(ctx, in.Run)
	}))

	// branch.list {project, run}: 고를 수 있는 로컬 브랜치, 지금 브랜치, run(선택)의 새 브랜치 이름 제안.
	s.Handle("branch.list", d.withEngine(func(ctx context.Context, e *engine.Engine, st *store.Store, p json.RawMessage) (any, error) {
		var in projectParams
		if err := decode(p, &in); err != nil {
			return nil, err
		}
		v, err := e.Branches(ctx, in.Run)
		return v, storeErr(err)
	}))

	// run.list {project, archived}: 최근 실행과 작업. archived면 목록에서 치운 것만.
	s.Handle("run.list", d.withEngine(func(ctx context.Context, e *engine.Engine, st *store.Store, p json.RawMessage) (any, error) {
		runs, err := st.Runs(ctx)
		if err != nil {
			return nil, err
		}
		var in struct {
			Archived bool `json:"archived"`
		}
		if err := decode(p, &in); err != nil {
			return nil, err
		}
		out, heads := []RunView{}, e.Heads(ctx)
		for _, r := range runs {
			if (r.ArchivedMs != 0) != in.Archived {
				continue
			}
			if len(out) >= 20 {
				break
			}
			v, err := runViewAt(ctx, st, r.ID, heads)
			if err != nil {
				return nil, err
			}
			out = append(out, v)
		}
		return out, nil
	}))

	// run.archive {project, runs, archived}: 끝난 실행이나 초안을 목록에서 치우거나 되돌린다(기록은 남는다).
	s.Handle("run.archive", d.withEngine(func(ctx context.Context, e *engine.Engine, st *store.Store, p json.RawMessage) (any, error) {
		var in struct {
			Runs     []int64 `json:"runs"`
			Archived bool    `json:"archived"`
		}
		if err := decode(p, &in); err != nil {
			return nil, err
		}
		if err := st.ArchiveRuns(ctx, in.Runs, in.Archived); errors.Is(err, store.ErrStale) {
			return nil, api.Errorf("not_finished", "진행 중이거나 아직 합치지 않은 실행은 치울 수 없습니다")
		} else if err != nil {
			return nil, err
		}
		return map[string]bool{"archived": in.Archived}, nil
	}))

	// report.submit: cera report가 부른다
	s.Handle("report.submit", d.withEngine(func(ctx context.Context, e *engine.Engine, st *store.Store, p json.RawMessage) (any, error) {
		var in engine.ReportInput
		if err := decode(p, &in); err != nil {
			return nil, err
		}
		return e.Report(ctx, in)
	}))

	s.Handle("task.get", d.withEngine(func(ctx context.Context, e *engine.Engine, st *store.Store, p json.RawMessage) (any, error) {
		var in projectParams
		_ = decode(p, &in)
		v, err := e.Detail(ctx, in.Task)
		return v, storeErr(err)
	}))
	s.Handle("task.diff", d.withEngine(func(ctx context.Context, e *engine.Engine, st *store.Store, p json.RawMessage) (any, error) {
		var in projectParams
		_ = decode(p, &in)
		v, err := e.Diff(ctx, in.Task)
		return v, storeErr(err)
	}))
	s.Handle("task.send", d.withEngine(func(ctx context.Context, e *engine.Engine, st *store.Store, p json.RawMessage) (any, error) {
		var in struct {
			projectParams
			Text string `json:"text"`
		}
		if err := decode(p, &in); err != nil {
			return nil, err
		}
		r, err := e.Send(ctx, in.Task, in.Text, in.Key)
		if errors.Is(err, engine.ErrBlocked) {
			return nil, api.Errorf("blocked", "%v: answer it in the terminal first", err)
		}
		return r, storeErr(err)
	}))
	s.Handle("task.decide", d.withEngine(func(ctx context.Context, e *engine.Engine, st *store.Store, p json.RawMessage) (any, error) {
		var in struct {
			projectParams
			Decision string `json:"decision"` // approve | reject
			Comment  string `json:"comment"`
		}
		if err := decode(p, &in); err != nil {
			return nil, err
		}
		if in.Decision != "approve" && in.Decision != "reject" {
			return nil, api.Errorf("bad_params", "decision must be approve or reject")
		}
		t, err := e.Decide(ctx, in.Task, in.Decision == "approve", in.Comment, in.Key)
		if err != nil {
			return nil, api.Errorf("decide_failed", "%v", storeErr(err))
		}
		return t, nil
	}))
	s.Handle("task.switch", d.withEngine(func(ctx context.Context, e *engine.Engine, st *store.Store, p json.RawMessage) (any, error) {
		var in struct {
			Project string `json:"project"`
			Task    int64  `json:"task"`
			Attempt int    `json:"attempt"`
			Agent   string `json:"agent"`
		}
		if err := decode(p, &in); err != nil {
			return nil, err
		}
		t, err := e.SwitchAgent(ctx, in.Task, in.Attempt, in.Agent)
		if err != nil {
			return nil, api.Errorf("switch_failed", "%v", storeErr(err))
		}
		return t, nil
	}))
	// task.retry {project, task, key}: 실패·배정 실패·시간 초과 작업을 다음 시도로 다시 배정.
	s.Handle("task.retry", d.withEngine(func(ctx context.Context, e *engine.Engine, st *store.Store, p json.RawMessage) (any, error) {
		var in projectParams
		if err := decode(p, &in); err != nil {
			return nil, err
		}
		t, err := e.Retry(ctx, in.Task, in.Key)
		if err != nil {
			return nil, api.Errorf("retry_failed", "%v", storeErr(err))
		}
		return t, nil
	}))
}
