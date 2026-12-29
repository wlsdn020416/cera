package daemon

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/wlsdn020416/cera/internal/api"
	"github.com/wlsdn020416/cera/internal/engine"
	"github.com/wlsdn020416/cera/internal/gitx"
	"github.com/wlsdn020416/cera/internal/hc"
	"github.com/wlsdn020416/cera/internal/judge"
	"github.com/wlsdn020416/cera/internal/store"
)

// 프로젝트마다 엔진 하나. 엔진은 Runtime·Git·Judge 인터페이스만 알고, 여기서 hc·gitx·judge를 붙인다.

// engineFor는 프로젝트의 엔진을 돌려준다(없으면 만들고 Loop를 띄운다).
func (d *Daemon) engineFor(ctx context.Context, project string) (string, *engine.Engine, error) {
	abs, st, err := d.project(project)
	if err != nil {
		return "", nil, err
	}
	if st == nil {
		return "", nil, api.Errorf("not_found", "project store is not open: %s", abs)
	}
	d.mu.Lock()
	if e := d.engines[abs]; e != nil {
		d.mu.Unlock()
		return abs, e, nil
	}
	runCtx := d.runCtx
	d.mu.Unlock()
	if runCtx == nil {
		return "", nil, api.Errorf("unavailable", "daemon is starting")
	}
	repo, err := gitx.Open(ctx, abs)
	if errors.Is(err, gitx.ErrNotRepo) {
		return "", nil, api.Errorf("not_git", "%s is not a git repository: cera runs tasks on git worktrees", abs)
	}
	if err != nil {
		return "", nil, err
	}
	exe, _ := os.Executable()
	cfg, err := engine.LoadConfig(abs, exe)
	cfg.WorkerFile = d.workerFile()
	cfg.Language = d.resolvedLanguage
	cfg.AgentSettings = d.agentSettings
	cfg.WorkerDone = d.workerDone
	if err != nil {
		return "", nil, api.Errorf("bad_config", "%v", err)
	}
	j := d.newJudge(st)
	project = abs
	notify := func() {
		d.mu.Lock()
		d.broadcastLocked(liveEvent{Type: "tasks", Project: project}, project)
		d.mu.Unlock()
	}
	e := engine.New(cfg, st, gitAdapter{repo}, judgeAdapter{j}, &hcRuntime{d: d}, d.log, notify)
	e.Hold() // 등록하기 전에 걸어야 resetTerms가 푼 것을 다시 막지 않는다

	d.mu.Lock()
	if old := d.engines[abs]; old != nil { // 동시에 만든 다른 호출이 이겼다
		d.mu.Unlock()
		return abs, old, nil
	}
	d.engines[abs] = e
	ectx, stop := context.WithCancel(runCtx)
	if d.stops == nil {
		d.stops = map[string]context.CancelFunc{}
	}
	d.stops[abs] = stop
	workers, known := d.workersLocked(abs), d.termsKnown
	d.mu.Unlock()

	d.loops.Go(func() { e.Loop(ectx) })
	d.loops.Go(func() { d.meterLoop(ectx, abs, st) })
	if known { // 아직 hc에 붙지 않았으면 목록을 받은 뒤 resetTerms가 맞춘다
		e.Reconcile(ctx, workers)
	}
	return abs, e, nil
}

// startEngines는 실행 중이거나 멈춘 실행이 있는 프로젝트의 엔진을 띄운다(데몬 재시작 후 이어 가기).
func (d *Daemon) startEngines(ctx context.Context) {
	d.mu.Lock()
	var paths []string
	for p, st := range d.projects {
		if st == nil || d.engines[p] != nil {
			continue
		}
		runs, err := st.Runs(ctx, "running", "paused", "queued")
		// 브랜치를 골라 확정한 직후 꺼진 실행도 이어서 시작한다(엔진의 continueStarts).
		live := slices.ContainsFunc(runs, func(r store.Run) bool { return r.State != "queued" || r.BaseBranch != "" })
		if err == nil && live {
			paths = append(paths, p)
		}
	}
	d.mu.Unlock()
	for _, p := range paths {
		if _, _, err := d.engineFor(ctx, p); err != nil {
			d.log.Printf("engine %s: %v", p, err)
		}
	}
}

// workersLocked는 hc가 아는 이 프로젝트의 작업자 전부다(끝난 이유를 알 수 있게 끝난 것도 넣는다).
func (d *Daemon) workersLocked(project string) []engine.Worker {
	var out []engine.Worker
	for _, t := range d.terms {
		if t.Labels["cera.task"] != "" && sameProject(t.Labels["cera.project"], project) {
			out = append(out, toEngineWorker(t))
		}
	}
	return out
}

// workerChanged는 터미널 소식을 그 작업의 엔진에 넘긴다(잠금 밖에서 부른다).
func (d *Daemon) workerChanged(t hc.Terminal, live bool) {
	if t.Labels["cera.task"] == "" || t.Labels["cera.project"] == "" {
		return
	}
	d.mu.Lock()
	var e *engine.Engine
	for p, eng := range d.engines {
		if sameProject(p, t.Labels["cera.project"]) {
			e = eng
		}
	}
	ctx := d.runCtx
	d.mu.Unlock()
	if e == nil || ctx == nil {
		return
	}
	w := toEngineWorker(t)
	if !live { // 목록에서 사라졌다
		w.Live, w.Lost = false, t.State == "live" || w.Lost
	}
	go e.OnWorker(ctx, w)
}

func toEngineWorker(t hc.Terminal) engine.Worker {
	w := engine.Worker{Address: t.Address, Live: t.State == "live", Lost: t.Lost(), Turn: t.Turn, StatusMs: t.StatusMs, Labels: t.Labels}
	if t.Status != nil {
		w.Status, w.Kind, w.Message = t.Status.State, t.Status.Kind, t.Status.Msg
	}
	return w
}

// ---- hc → engine.Runtime ----

type hcRuntime struct{ d *Daemon }

func (r *hcRuntime) client() (*hc.Client, error) {
	r.d.mu.Lock()
	defer r.d.mu.Unlock()
	if r.d.hcc == nil {
		return nil, engine.ErrOffline
	}
	return r.d.hcc, nil
}

// Check the replacement before retiring a paused worker.
func (r *hcRuntime) CheckAgent(command string) error {
	_, err := exec.LookPath(command)
	return err
}

func (r *hcRuntime) Start(ctx context.Context, s engine.StartSpec) (engine.Worker, error) {
	c, err := r.client()
	if err != nil {
		return engine.Worker{}, err
	}
	t, err := c.Run(ctx, hc.RunSpec{Argv: s.Argv, Name: s.Name, Cwd: s.Cwd, Labels: s.Labels})
	if err != nil {
		return engine.Worker{}, err
	}
	return toEngineWorker(t), nil
}

func (r *hcRuntime) FindByKey(ctx context.Context, key string) (*engine.Worker, error) {
	c, err := r.client()
	if err != nil {
		return nil, err
	}
	list, err := c.List(ctx, false)
	if err != nil {
		return nil, err
	}
	for _, t := range list {
		if t.Labels["cera.key"] == key && t.State == "live" {
			w := toEngineWorker(t)
			return &w, nil
		}
	}
	return nil, nil
}

func (r *hcRuntime) Get(ctx context.Context, addr string) (*engine.Worker, error) {
	c, err := r.client()
	if err != nil {
		return nil, err
	}
	t, err := c.Get(ctx, addr)
	if hc.IsKind(err, "not_found") {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	w := toEngineWorker(t)
	return &w, nil
}

// Send는 설계 6.1의 전송 규칙을 따른다: started=false면 Enter를 한 번 더 보낸다. blocked면 보내지 않는다.
func (r *hcRuntime) Send(ctx context.Context, addr, text string) (engine.SendOutcome, error) {
	c, err := r.client()
	if err != nil {
		return engine.SendOutcome{}, err
	}
	cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	res, err := c.Send(cctx, addr, text, hc.SendOpt{})
	if err != nil {
		if hc.IsKind(err, "blocked") {
			return engine.SendOutcome{}, fmt.Errorf("%w: %v", engine.ErrBlocked, err)
		}
		return engine.SendOutcome{}, err
	}
	out := engine.SendOutcome{Delivered: "pasted", Turn: res.Turn}
	switch {
	case res.Started != nil && *res.Started:
		out.Delivered = "started"
	case res.Started != nil && !*res.Started: // 입력창에 남았을 수 있다(Codex): Enter 한 번
		if err := c.Keys(cctx, addr, []string{"enter"}); err == nil {
			out.Delivered = "pasted"
		}
	}
	return out, nil
}

func (r *hcRuntime) Stop(ctx context.Context, addr string) error {
	c, err := r.client()
	if err != nil {
		return err
	}
	if err := c.Kill(ctx, addr); err != nil && !hc.IsKind(err, "not_found") && !hc.IsKind(err, "finished") {
		return err
	}
	time.Sleep(300 * time.Millisecond)
	if err := c.Rm(ctx, addr); err != nil && !hc.IsKind(err, "not_found") {
		return err
	}
	return nil
}

func (r *hcRuntime) Tail(ctx context.Context, addr string, lines int) (string, error) {
	c, err := r.client()
	if err != nil {
		return "", err
	}
	raw, err := c.Read(ctx, addr, lines)
	return screenText(raw), err
}

// ---- gitx → engine.Git ----

type gitAdapter struct{ r *gitx.Repo }

func (g gitAdapter) CurrentBranch(ctx context.Context) (string, error) { return g.r.CurrentBranch(ctx) }
func (g gitAdapter) Branches(ctx context.Context) ([]engine.Branch, error) {
	list, err := g.r.Branches(ctx)
	out := make([]engine.Branch, len(list))
	for i, b := range list {
		out[i] = engine.Branch{Name: b.Name, SHA: b.SHA}
	}
	return out, err
}
func (g gitAdapter) CheckBranchName(ctx context.Context, name string) error {
	return g.r.CheckBranchName(ctx, name)
}
func (g gitAdapter) CreateBranch(ctx context.Context, name, sha, mark string) error {
	return g.r.CreateBranch(ctx, name, sha, mark)
}
func (g gitAdapter) Untouched(ctx context.Context, name, mark string) bool {
	return g.r.Untouched(ctx, name, mark)
}
func (g gitAdapter) DeleteNewBranch(ctx context.Context, name, sha, mark string) error {
	return g.r.DeleteNewBranch(ctx, name, sha, mark)
}
func (g gitAdapter) CheckedOut(ctx context.Context) (map[string]string, error) {
	return g.r.CheckedOut(ctx)
}
func (g gitAdapter) PlanLand(ctx context.Context, target, branch string) (engine.LandCheck, error) {
	p, err := g.r.PlanLand(ctx, target, branch)
	return engine.LandCheck{TargetSHA: p.TargetSHA, BranchSHA: p.BranchSHA, Already: p.Already, FastForward: p.FastForward,
		Conflicts: p.Conflicts, CheckedOutAt: p.CheckedOutAt, Dirty: p.Dirty}, err
}
func (g gitAdapter) Land(ctx context.Context, target, branch, message string) (engine.LandOutcome, error) {
	o, err := g.r.Land(ctx, target, branch, message)
	if errors.Is(err, gitx.ErrLandConflict) {
		err = engine.ErrLandConflict
	} else if errors.Is(err, gitx.ErrLandDirty) {
		err = engine.ErrLandDirty
	}
	return engine.LandOutcome{Commit: o.Commit, FastForward: o.FastForward, Already: o.Already}, err
}
func (g gitAdapter) DeleteMergedBranch(ctx context.Context, name, into string) error {
	return g.r.DeleteMergedBranch(ctx, name, into)
}
func (g gitAdapter) CommitSubjects(ctx context.Context, base, branch string) ([]engine.CommitInfo, error) {
	cs, err := g.r.Commits(ctx, base, branch)
	out := make([]engine.CommitInfo, len(cs))
	for i, c := range cs {
		out[i] = engine.CommitInfo{SHA: c.SHA, Subject: c.Subject}
	}
	return out, err
}

func (g gitAdapter) Head(ctx context.Context, ref string) (string, error) { return g.r.Head(ctx, ref) }
func (g gitAdapter) EnsureBranch(ctx context.Context, name, from string) error {
	return g.r.EnsureBranch(ctx, name, from)
}
func (g gitAdapter) EnsureWorktree(ctx context.Context, path, branch string) error {
	return g.r.EnsureWorktree(ctx, path, branch)
}
func (g gitAdapter) Dirty(ctx context.Context, path string) ([]string, error) {
	return g.r.Dirty(ctx, path)
}
func (g gitAdapter) Commits(ctx context.Context, base, branch string) ([]string, error) {
	cs, err := g.r.Commits(ctx, base, branch)
	out := make([]string, len(cs))
	for i, c := range cs {
		out[i] = c.SHA
	}
	return out, err
}
func (g gitAdapter) ChangedFiles(ctx context.Context, base, branch string) ([]string, error) {
	return g.r.ChangedFiles(ctx, base, branch)
}
func (g gitAdapter) DiffStat(ctx context.Context, base, branch string) (string, error) {
	return g.r.DiffStat(ctx, base, branch)
}
func (g gitAdapter) Diff(ctx context.Context, base, branch string, max int) (string, bool, error) {
	return g.r.Diff(ctx, base, branch, max)
}
func (g gitAdapter) OutOfScope(files, globs []string) []string { return gitx.OutOfScope(files, globs) }
func (g gitAdapter) CheckWorktree(ctx context.Context, path, sha string) error {
	return g.r.CheckWorktree(ctx, path, sha)
}
func (g gitAdapter) RemoveWorktree(ctx context.Context, path string, force bool) error {
	return g.r.RemoveWorktree(ctx, path, force)
}
func (g gitAdapter) StartMerge(ctx context.Context, dir, from, message string) (engine.SyncOutcome, error) {
	s, err := g.r.StartMerge(ctx, dir, from, message)
	return engine.SyncOutcome{Commit: s.Commit, Already: s.Already, Conflicts: s.Conflicts}, err
}
func (g gitAdapter) MergeInProgress(ctx context.Context, dir string) bool {
	return g.r.MergeInProgress(ctx, dir)
}
func (g gitAdapter) AbortMerge(ctx context.Context, dir string) error {
	return g.r.AbortMerge(ctx, dir)
}
func (g gitAdapter) Merge(ctx context.Context, wt, target, sha, msg string) (engine.MergeOutcome, error) {
	m, err := g.r.MergeInto(ctx, wt, target, sha, msg)
	return engine.MergeOutcome{Commit: m.Commit, Conflict: m.Conflict, AlreadyMerged: m.AlreadyMerged, Files: m.Files}, err
}

// ---- judge → engine.Judge ----

func (d *Daemon) newJudge(st *store.Store) *judge.Judge {
	return judge.New(judge.Config{Language: d.resolvedLanguage, AgentSettings: d.agentSettings}, st)
}

type judgeAdapter struct{ j *judge.Judge }

func (a judgeAdapter) Plan(ctx context.Context, goal, summary, rules string) (engine.PlanDraft, error) {
	p, _, err := a.j.Plan(ctx, 0, judge.PlanInput{Goal: goal, RepoSummary: summary, Rules: rules})
	if err != nil {
		return engine.PlanDraft{}, err
	}
	d := engine.PlanDraft{Summary: p.Summary, Branch: p.Branch}
	for _, t := range p.Tasks {
		d.Tasks = append(d.Tasks, store.NewTask{Title: t.Title, Spec: t.Spec, Scope: t.Scope, DependsOn: t.DependsOn, Agent: strings.ToLower(t.Agent), Check: t.Check, Size: t.Size})
	}
	return d, nil
}

func (a judgeAdapter) Review(ctx context.Context, runID int64, items []engine.ReviewItem) (engine.ReviewResult, error) {
	in := make([]judge.ReviewItem, len(items))
	for i, it := range items {
		in[i] = judge.ReviewItem{TaskID: it.TaskID, Title: it.Title, Spec: it.Spec, Report: it.Report, DiffStat: it.DiffStat, Diff: it.Diff, CheckOutput: it.CheckOutput}
	}
	r, _, err := a.j.Review(ctx, runID, in)
	if err != nil {
		return engine.ReviewResult{}, err
	}
	out := engine.ReviewResult{Verdict: r.Verdict, Summary: r.Summary}
	for _, f := range r.Findings {
		out.Findings = append(out.Findings, engine.Finding{TaskID: f.TaskID, File: f.File, Line: f.Line, Severity: f.Severity, Reason: f.Reason})
	}
	return out, nil
}
