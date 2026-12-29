package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/wlsdn020416/cera/internal/api"
	"github.com/wlsdn020416/cera/internal/engine"
	"github.com/wlsdn020416/cera/internal/judge"
	"github.com/wlsdn020416/cera/internal/store"
)

// 큰 목표: 정찰벌이 단계로 나누고, 사람이 확인하고, 단계마다 따로 계획해 실행한다.
// 단계를 저절로 이어서 시작하지 않는다. 진행률은 DB에서 세므로 토큰이 들지 않는다.

const docsLimit = 200 << 10 // 단계 설계에 함께 넘기는 문서 전체 크기

// StageView는 단계와 연결된 실행이다.
type StageView struct {
	store.Stage
	Runs  []store.StageRun `json:"runs"`
	Ready bool             `json:"ready"` // 먼저 끝낼 단계가 모두 끝났는지
}

// GoalView는 큰 목표의 진행 상황이다.
type GoalView struct {
	store.Goal
	Stages   []StageView `json:"stages"`
	Done     int         `json:"done"`
	TokenSum int64       `json:"token_sum"` // 단계 설계 + 연결된 실행 전체
}

func goalView(ctx context.Context, st *store.Store, id int64) (GoalView, error) {
	g, err := st.Goal(ctx, id)
	if err != nil {
		return GoalView{}, storeErr(err)
	}
	stages, err := st.Stages(ctx, id)
	if err != nil {
		return GoalView{}, err
	}
	runs, err := st.StageRuns(ctx, id)
	if err != nil {
		return GoalView{}, err
	}
	v := GoalView{Goal: g, Stages: []StageView{}, TokenSum: g.Tokens}
	done := map[int64]bool{}
	for _, s := range stages {
		done[s.ID] = s.DoneMs > 0
	}
	for _, s := range stages {
		x := StageView{Stage: s, Runs: []store.StageRun{}, Ready: true}
		for _, d := range s.DependsOn {
			x.Ready = x.Ready && done[d]
		}
		for _, r := range runs {
			if r.StageID == s.ID {
				x.Runs = append(x.Runs, r)
				v.TokenSum += r.TokenSum
			}
		}
		if s.DoneMs > 0 {
			v.Done++
		}
		v.Stages = append(v.Stages, x)
	}
	return v, nil
}

// readDocs는 고른 문서를 읽는다. 잘라서 넘기면 빠진 줄 모르고 설계하게 되므로, 크면 거절한다.
func readDocs(root string, paths []string) ([]judge.Doc, error) {
	real, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, err
	}
	out, total := []judge.Doc{}, 0
	for _, p := range paths {
		if !filepath.IsAbs(p) {
			p = filepath.Join(real, p)
		}
		p, err := filepath.EvalSymlinks(p)
		if err != nil {
			return nil, api.Errorf("not_found", "문서를 읽을 수 없습니다: %v", err)
		}
		rel, err := filepath.Rel(real, p)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return nil, api.Errorf("bad_params", "프로젝트 폴더 안의 문서만 넣을 수 있습니다: %s", p)
		}
		fi, err := os.Stat(p)
		if err != nil || !fi.Mode().IsRegular() {
			return nil, api.Errorf("bad_params", "문서 파일이 아닙니다: %s", rel)
		}
		if total += int(fi.Size()); fi.Size() > docsLimit || total > docsLimit {
			return nil, api.Errorf("too_large", "문서는 모두 합쳐 %dKB까지 넣을 수 있습니다. 필요한 문서만 골라 주세요", docsLimit>>10)
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return nil, err
		}
		if !utf8.Valid(b) || slices.Contains(b, 0) {
			return nil, api.Errorf("bad_params", "글로 된 문서만 넣을 수 있습니다(md, txt 등): %s", rel)
		}
		out = append(out, judge.Doc{Path: filepath.ToSlash(rel), Text: string(b)})
	}
	return out, nil
}

// stageBrief는 단계 하나를 계획할 때 정찰벌에게 주는 글이다. 지난 대화 전체 대신 끝난 단계의 요약만 넘긴다.
func stageBrief(g store.Goal, stages []store.Stage, cur store.Stage) string {
	var b strings.Builder
	fmt.Fprintf(&b, "큰 목표 중 이번 단계만 계획한다. 다른 단계의 일은 하지 않는다.\n\n# 이번 단계: %s\n%s\n", cur.Title, cur.Goal)
	if cur.DoneWhen != "" {
		fmt.Fprintf(&b, "\n## 완료 기준\n%s\n", cur.DoneWhen)
	}
	fmt.Fprintf(&b, "\n# 큰 목표(참고): %s\n%s\n", g.Title, short(g.Goal, 1500))
	section := func(title string, done bool) {
		first := true
		for _, s := range stages {
			if s.ID == cur.ID || (s.DoneMs > 0) != done {
				continue
			}
			if first {
				b.WriteString("\n# " + title + "\n")
				first = false
			}
			b.WriteString("- " + s.Title)
			if done && s.Result != "" {
				b.WriteString(": " + short(s.Result, 400))
			}
			b.WriteString("\n")
		}
	}
	section("이미 끝난 단계", true)
	section("나중에 할 단계(지금 하지 않음)", false)
	return b.String()
}

// stageResult는 합쳐진 실행의 요약으로 단계 결과를 적는다(판단 호출 없음).
func stageResult(ctx context.Context, st *store.Store, runs []store.StageRun) (string, error) {
	var out []string
	for _, r := range runs {
		if !r.Landed {
			continue
		}
		tasks, err := st.RunTasks(ctx, r.ID)
		if err != nil {
			return "", err
		}
		var titles []string
		for _, t := range tasks {
			titles = append(titles, t.Title)
		}
		out = append(out, strings.Join(titles, ", "))
	}
	return strings.Join(out, " / "), nil
}

func (d *Daemon) goalRoutes(s *api.Server) {
	// goal.list {project}: 큰 목표와 진행 상황.
	s.Handle("goal.list", d.withEngine(func(ctx context.Context, e *engine.Engine, st *store.Store, p json.RawMessage) (any, error) {
		goals, err := st.Goals(ctx)
		if err != nil {
			return nil, err
		}
		out := []GoalView{}
		for _, g := range goals {
			v, err := goalView(ctx, st, g.ID)
			if err != nil {
				return nil, err
			}
			out = append(out, v)
		}
		return out, nil
	}))

	// goal.design {project, goal, docs, key}: 큰 목표를 단계로 나눈 초안을 만든다(판단 호출, 수십 초).
	s.Handle("goal.design", d.withEngine(func(ctx context.Context, e *engine.Engine, st *store.Store, p json.RawMessage) (any, error) {
		var in struct {
			Goal string   `json:"goal"`
			Docs []string `json:"docs"`
			Key  string   `json:"key"`
		}
		if err := decode(p, &in); err != nil {
			return nil, err
		}
		if in.Goal = strings.TrimSpace(in.Goal); in.Goal == "" {
			return nil, api.Errorf("bad_params", "큰 목표를 적어 주세요")
		}
		if in.Key != "" {
			var id int64
			if prev, ok, _ := st.Request(ctx, "goal:"+in.Key); ok && json.Unmarshal(prev, &id) == nil {
				return goalView(ctx, st, id)
			}
		}
		docs, err := readDocs(e.Config().Root, in.Docs)
		if err != nil {
			return nil, err
		}
		recent, err := recentRuns(ctx, st)
		if err != nil {
			return nil, err
		}
		summary, rules := e.Overview()
		plan, u, err := judge.New(judge.Config{}, st).Stages(ctx, judge.StagesInput{Goal: in.Goal, Docs: docs, RepoSummary: summary, Rules: rules, Recent: recent})
		if err != nil {
			return nil, api.Errorf("design_failed", "%v", err)
		}
		id, err := st.CreateGoal(ctx, store.Goal{Title: plan.Title, Goal: in.Goal, Summary: plan.Summary, Tokens: u.Input + u.CacheWrite + u.CacheRead + u.Output}, plan.Inputs())
		if err != nil {
			return nil, api.Errorf("design_failed", "%v", err)
		}
		if in.Key != "" {
			_ = st.SaveRequest(ctx, "goal:"+in.Key, "goal.design", id)
		}
		return goalView(ctx, st, id)
	}))

	// goal.save {project, goal, title, stages}: 고친 단계를 저장하고 확정한다.
	s.Handle("goal.save", d.withEngine(func(ctx context.Context, e *engine.Engine, st *store.Store, p json.RawMessage) (any, error) {
		var in struct {
			Goal   int64              `json:"goal"`
			Title  string             `json:"title"`
			Stages []store.StageInput `json:"stages"`
		}
		if err := decode(p, &in); err != nil {
			return nil, err
		}
		if err := st.SaveStages(ctx, in.Goal, in.Title, in.Stages); err != nil {
			return nil, api.Errorf("save_failed", "%v", storeErr(err))
		}
		return goalView(ctx, st, in.Goal)
	}))

	// goal.archive {project, goal}: 목록에서 뺀다(실행 기록은 남는다).
	s.Handle("goal.archive", d.withEngine(func(ctx context.Context, e *engine.Engine, st *store.Store, p json.RawMessage) (any, error) {
		var in struct {
			Goal int64 `json:"goal"`
		}
		if err := decode(p, &in); err != nil {
			return nil, err
		}
		return map[string]bool{"archived": true}, storeErr(st.ArchiveGoal(ctx, in.Goal))
	}))

	// stage.done {project, stage, done}: 단계를 완료로 표시하거나 되돌린다. 합쳤다고 저절로 완료하지 않는다.
	s.Handle("stage.done", d.withEngine(func(ctx context.Context, e *engine.Engine, st *store.Store, p json.RawMessage) (any, error) {
		var in struct {
			Stage int64 `json:"stage"`
			Done  bool  `json:"done"`
		}
		if err := decode(p, &in); err != nil {
			return nil, err
		}
		stage, err := st.Stage(ctx, in.Stage)
		if err != nil {
			return nil, storeErr(err)
		}
		all, err := st.StageRuns(ctx, stage.GoalID)
		if err != nil {
			return nil, err
		}
		runs := slices.DeleteFunc(all, func(r store.StageRun) bool { return r.StageID != stage.ID })
		result := ""
		if in.Done {
			for _, r := range runs {
				if r.State == "running" || r.State == "queued" {
					return nil, api.Errorf("busy", "실행 #%d이 아직 진행 중입니다", r.ID)
				}
			}
			if result, err = stageResult(ctx, st, runs); err != nil {
				return nil, err
			}
		}
		if err := st.SetStageDone(ctx, stage.ID, in.Done, result); err != nil {
			return nil, storeErr(err)
		}
		return goalView(ctx, st, stage.GoalID)
	}))

	// stage.plan {project, stage, key}: 이 단계만 작업으로 나눠 초안 실행을 만든다.
	s.Handle("stage.plan", d.withEngine(func(ctx context.Context, e *engine.Engine, st *store.Store, p json.RawMessage) (any, error) {
		var in struct {
			Stage int64  `json:"stage"`
			Key   string `json:"key"`
		}
		if err := decode(p, &in); err != nil {
			return nil, err
		}
		if in.Key != "" {
			var id int64
			if prev, ok, _ := st.Request(ctx, "stage:"+in.Key); ok && json.Unmarshal(prev, &id) == nil {
				return d.runView(ctx, e, st, id)
			}
		}
		cur, err := st.Stage(ctx, in.Stage)
		if err != nil {
			return nil, storeErr(err)
		}
		v, err := goalView(ctx, st, cur.GoalID)
		if err != nil {
			return nil, err
		}
		stages := make([]store.Stage, len(v.Stages))
		for i, s := range v.Stages {
			stages[i] = s.Stage
			if s.ID != cur.ID {
				continue
			}
			switch {
			case v.State != "active":
				return nil, api.Errorf("bad_state", "단계를 먼저 확정하세요")
			case s.DoneMs > 0:
				return nil, api.Errorf("bad_state", "이미 끝난 단계입니다")
			case !s.Ready:
				return nil, api.Errorf("bad_state", "먼저 끝내야 하는 단계가 남아 있습니다")
			}
		}
		run, _, err := e.CreatePlanFor(ctx, fmt.Sprintf("%s · %d단계 %s", v.Title, cur.Seq, cur.Title), stageBrief(v.Goal, stages, cur))
		if err != nil {
			return nil, api.Errorf("plan_failed", "%v", err)
		}
		if err := st.LinkRun(ctx, run.ID, cur.ID); err != nil {
			return nil, err
		}
		if in.Key != "" {
			_ = st.SaveRequest(ctx, "stage:"+in.Key, "stage.plan", run.ID)
		}
		return d.runView(ctx, e, st, run.ID)
	}))
}
