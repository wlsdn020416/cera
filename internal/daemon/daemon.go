// Package daemon은 cera daemon 본체다. hc 연결, 프로젝트 저장소, 데몬 API를 묶는다.
package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/wlsdn020416/cera/internal/api"
	"github.com/wlsdn020416/cera/internal/engine"
	"github.com/wlsdn020416/cera/internal/envsetup"
	"github.com/wlsdn020416/cera/internal/hc"
	"github.com/wlsdn020416/cera/internal/quota"
	"github.com/wlsdn020416/cera/internal/store"
)

// Config는 데몬 설정이다.
type Config struct {
	Socket  string     // 데몬 API 경로(기본 api.DefaultPath())
	Home    string     // 데몬 설정 폴더(기본: 사용자 설정 폴더/cera, Windows는 %AppData%\cera). 프로젝트의 .cera와 겹치지 않게 홈의 .cera는 쓰지 않는다
	HC      hc.Options // hc 연결 방법
	Version string
	Logger  *log.Logger
}

// Daemon은 사용자당 하나 도는 상주 프로세스다.
type Daemon struct {
	cfg     Config
	log     *log.Logger
	started time.Time
	stop    context.CancelFunc
	gate    Gate // 진행 중인 긴 요청
	quota   *quota.Service

	mu         sync.Mutex
	hcc        *hc.Client
	hcErr      string
	terms      map[string]hc.Terminal
	termsKnown bool                    // hc에서 터미널 목록을 한 번이라도 받았는지
	projects   map[string]*store.Store // 등록 경로 → 저장소 (복원 실패 시 nil)
	subs       map[*api.Conn]*subscription
	sent       *recent // worker.send 멱등성 키(최근 것만)
	liveSeq    uint64

	engines map[string]*engine.Engine     // 프로젝트 경로 → 엔진
	stops   map[string]context.CancelFunc // 프로젝트 경로 → 엔진·측정 루프 멈추기(목록에서 뺄 때)
	runCtx  context.Context
	loops   sync.WaitGroup
}

type liveEvent struct {
	Seq      uint64       `json:"seq,omitempty"`
	Type     string       `json:"type"` // terminal, terminal_removed, hc, missed
	Terminal *hc.Terminal `json:"terminal,omitempty"`
	Address  string       `json:"address,omitempty"`
	HC       *HCStatus    `json:"hc,omitempty"`
	Project  string       `json:"project,omitempty"` // tasks: 작업 상태가 바뀐 프로젝트
}

// HCStatus는 hc 연결 상태다.
type HCStatus struct {
	Connected bool   `json:"connected"`
	Version   string `json:"version,omitempty"`
	Error     string `json:"error,omitempty"`
}

func New(cfg Config) *Daemon {
	if cfg.Socket == "" {
		cfg.Socket = api.DefaultPath()
	}
	if cfg.Home == "" {
		cfg.Home = DefaultHome()
	}
	if cfg.Logger == nil {
		cfg.Logger = log.New(os.Stderr, "cera daemon: ", log.LstdFlags)
	}
	return &Daemon{cfg: cfg, log: cfg.Logger, quota: quota.New(quota.Config{Dir: cfg.Home, Version: cfg.Version, Logger: cfg.Logger, Log: meterLimits.get}), terms: map[string]hc.Terminal{}, projects: map[string]*store.Store{}, subs: map[*api.Conn]*subscription{}, sent: newRecent(512), engines: map[string]*engine.Engine{}}
}

// DefaultHome은 데몬 설정 폴더다. CERA_HOME으로 바꿀 수 있다.
func DefaultHome() string {
	if h := os.Getenv("CERA_HOME"); h != "" {
		return h
	}
	if dir, err := os.UserConfigDir(); err == nil {
		return filepath.Join(dir, "cera")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".config", "cera")
}

// ErrRunning은 데몬이 이미 떠 있을 때 돌려준다.
var ErrRunning = errors.New("cera daemon is already running")

// Run은 ctx가 끝나거나 daemon.stop을 받을 때까지 돈다.
func (d *Daemon) Run(ctx context.Context) error {
	if c, err := api.Dial(ctx, d.cfg.Socket); err == nil {
		c.Close()
		return ErrRunning
	} else if !errors.Is(err, api.ErrNotRunning) {
		return err
	}
	l, err := api.Listen(d.cfg.Socket)
	if err != nil {
		return fmt.Errorf("listen %s: %w", d.cfg.Socket, err)
	}
	defer l.Close()
	defer d.quota.Close() // 조회하려고 띄운 프로세스를 남기지 않는다
	ctx, d.stop = context.WithCancel(ctx)
	defer d.stop()
	d.mu.Lock()
	d.runCtx = ctx
	d.mu.Unlock()
	d.started = time.Now()
	if err := os.MkdirAll(d.cfg.Home, 0o755); err != nil {
		return err
	}
	if err := d.loadProjects(); err != nil {
		return fmt.Errorf("load projects: %w", err)
	}
	d.log.Printf("listening on %s (pid %d)", d.cfg.Socket, os.Getpid())

	var watcher sync.WaitGroup
	watcher.Go(func() { d.watchHC(ctx) })
	watcher.Go(func() { d.watchTrust(ctx) })
	if runtime.GOOS == "windows" {
		watcher.Go(func() { watchPath(ctx) })
	}
	srv := api.NewServer()
	srv.Begin = d.gate.Begin
	d.routes(srv)
	err = srv.Serve(ctx, l)
	d.stop()
	watcher.Wait()
	d.loops.Wait()
	d.mu.Lock()
	for _, s := range d.projects {
		if s != nil {
			s.Close()
		}
	}
	d.mu.Unlock()
	d.log.Printf("stopped")
	return err
}

// watchPath는 데몬이 뜬 뒤 설치한 hc, claude, codex를 데몬을 다시 켜지 않고 찾게 한다(Windows).
func watchPath(ctx context.Context) {
	t := time.NewTicker(10 * time.Second)
	defer t.Stop()
	for {
		envsetup.RefreshPath()
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// ---- hc 감시 ----

// watchHC는 hc에 붙어 터미널 상태를 따라간다. 끊기면 다시 붙는다.
func (d *Daemon) watchHC(ctx context.Context) {
	backoff := time.Second
	for ctx.Err() == nil {
		err := d.followHC(ctx)
		if ctx.Err() != nil {
			return
		}
		d.setHC(nil, err)
		d.log.Printf("hc: %v (retry in %s)", err, backoff)
		select {
		case <-time.After(backoff):
		case <-ctx.Done():
			return
		}
		backoff = min(backoff*2, 30*time.Second)
	}
}

func (d *Daemon) followHC(ctx context.Context) error {
	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	c, err := hc.Dial(cctx, d.cfg.HC)
	cancel()
	if err != nil {
		return err
	}
	defer c.Close()
	ev, snap, err := subscribeHC(ctx, c.Subscribe, 15*time.Second)
	if err != nil {
		return err
	}
	d.setHC(c, nil)
	d.resetTerms(snap.Terminals)
	go d.startEngines(ctx) // 목록을 받은 뒤, 이어 갈 실행이 있는 프로젝트의 엔진을 띄운다
	d.log.Printf("hc %s connected, %d terminals", c.Hello().Version, len(snap.Terminals))
	return d.readHC(ctx, c, ev.Next, 45*time.Second)
}

func subscribeHC(ctx context.Context, subscribe func(context.Context, map[string]any) (*hc.Events, hc.Snapshot, error), timeout time.Duration) (*hc.Events, hc.Snapshot, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return subscribe(ctx, map[string]any{})
}

func (d *Daemon) readHC(ctx context.Context, c *hc.Client, next func(context.Context) (hc.Notice, error), timeout time.Duration) error {
	for {
		wait, cancel := context.WithTimeout(ctx, timeout)
		err := d.untilHeartbeat(wait, c, next)
		cancel()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return fmt.Errorf("hc heartbeat: %w", err)
		}
		if err != nil {
			return err
		}
	}
}

// 일반 이벤트가 계속 와도 heartbeat 제한 시간은 갱신하지 않는다.
func (d *Daemon) untilHeartbeat(ctx context.Context, c *hc.Client, next func(context.Context) (hc.Notice, error)) error {
	// hc의 동기 쓰기 중에도 시간 만료 시 연결을 정리한다.
	if c != nil {
		stop := context.AfterFunc(ctx, func() { c.Close() })
		defer stop()
	}
	for ctx.Err() == nil {
		n, err := next(ctx)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			return err
		}
		switch {
		case n.Missed != nil:
			d.resetTerms(n.Missed.Terminals)
		case n.Event == nil:
			return nil // seq가 0인 heartbeat도 유효하다.
		case n.Event.Terminal != "":
			d.refreshTerm(ctx, c, n.Event)
		}
	}
	return ctx.Err()
}

func (d *Daemon) setHC(c *hc.Client, err error) {
	d.mu.Lock()
	d.hcc = c
	d.hcErr = ""
	if err != nil {
		d.hcErr = err.Error()
	}
	st := d.hcStatusLocked()
	d.broadcastLocked(liveEvent{Type: "hc", HC: &st}, "")
	d.mu.Unlock()
}

func (d *Daemon) hcStatusLocked() HCStatus {
	if d.hcc == nil {
		return HCStatus{Error: d.hcErr}
	}
	return HCStatus{Connected: true, Version: d.hcc.Hello().Version}
}

func (d *Daemon) resetTerms(list []hc.Terminal) {
	d.mu.Lock()
	defer d.mu.Unlock()
	old := d.terms
	d.termsKnown = true
	d.terms = make(map[string]hc.Terminal, len(list))
	for _, t := range list {
		d.terms[t.Address] = t
	}
	for addr, t := range old {
		if _, ok := d.terms[addr]; !ok {
			d.broadcastLocked(liveEvent{Type: "terminal_removed", Address: addr}, t.Labels["cera.project"])
		}
	}
	for _, t := range list {
		d.broadcastLocked(liveEvent{Type: "terminal", Terminal: &t}, t.Labels["cera.project"])
	}
	go func() {
		for addr, t := range old {
			if _, ok := d.liveTerm(addr); !ok {
				d.workerChanged(t, false)
			}
		}
		for _, t := range list {
			d.workerChanged(t, true)
		}
		d.reconcileAll()
	}()
}

// reconcileAll은 새 터미널 목록으로 이미 떠 있는 엔진들을 맞춘다.
func (d *Daemon) reconcileAll() {
	type pair struct {
		e *engine.Engine
		w []engine.Worker
	}
	d.mu.Lock()
	ctx := d.runCtx
	var all []pair
	for p, e := range d.engines {
		all = append(all, pair{e, d.workersLocked(p)})
	}
	d.mu.Unlock()
	if ctx == nil {
		return
	}
	for _, x := range all {
		x.e.Reconcile(ctx, x.w)
	}
}

func (d *Daemon) liveTerm(addr string) (hc.Terminal, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	t, ok := d.terms[addr]
	return t, ok
}

func (d *Daemon) removeTerm(addr string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	old := d.terms[addr]
	delete(d.terms, addr)
	d.broadcastLocked(liveEvent{Type: "terminal_removed", Address: addr}, old.Labels["cera.project"])
	if old.Address != "" {
		go d.workerChanged(old, false)
	}
}

// refreshTerm은 이벤트를 받은 터미널의 최신 정보를 다시 읽는다. 이벤트별 data 형식에 기대지 않는다.
func (d *Daemon) refreshTerm(ctx context.Context, c *hc.Client, e *hc.Event) {
	if e.Type == "removed" {
		d.removeTerm(e.Terminal)
		return
	}
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	t, err := c.Get(cctx, e.Terminal)
	cancel()
	if err != nil {
		if hc.IsKind(err, "not_found") {
			d.removeTerm(e.Terminal)
		}
		return
	}
	d.mu.Lock()
	t = keepTrustMark(d.terms[t.Address], t)
	d.terms[t.Address] = t
	d.broadcastLocked(liveEvent{Type: "terminal", Terminal: &t}, t.Labels["cera.project"])
	d.mu.Unlock()
	d.workerChanged(t, true)
}

type subscription struct {
	project string
	events  chan liveEvent
	missed  bool
}

func (d *Daemon) broadcastLocked(e liveEvent, project string) {
	d.liveSeq++
	e.Seq = d.liveSeq
	for _, sub := range d.subs {
		if sub.missed || (sub.project != "" && (project == "" || !sameProject(sub.project, project))) {
			continue
		}
		// 마지막 한 칸을 missed에 예약하고 소비할 때까지 유실을 하나로 합친다.
		if len(sub.events) == cap(sub.events)-1 {
			sub.missed = true
			sub.events <- liveEvent{Type: "missed"}
			continue
		}
		sub.events <- e
	}
}

// ---- 프로젝트 ----

func (d *Daemon) projectsFile() string { return filepath.Join(d.cfg.Home, "projects.json") }

func (d *Daemon) loadProjects() error {
	b, err := os.ReadFile(d.projectsFile())
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var paths []string
	if err := json.Unmarshal(b, &paths); err != nil {
		return err
	}
	for _, p := range paths {
		abs, err := filepath.Abs(p)
		if err != nil {
			abs = p
		}
		// 등록 자체는 열기 성공 여부와 무관하다. 복원 중에는 저장하지 않는다.
		abs = d.projectPath(abs)
		if _, ok := d.projects[abs]; ok {
			continue
		}
		d.projects[abs] = nil
		if _, err := d.openProject(abs, false); err != nil {
			d.log.Printf("project %s: %v", p, err)
		}
	}
	return nil
}

func (d *Daemon) saveProjectsLocked() error {
	paths := make([]string, 0, len(d.projects))
	for p := range d.projects {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	return saveJSON(d.projectsFile(), paths)
}

func saveJSON(path string, value any) error {
	b, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+"-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(b)
	if err := errors.Join(err, f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

// projectPath는 이미 등록한 경로의 표기를 유지한다. 호출 시 d.mu를 잡거나 단독으로 복원 중이어야 한다.
func (d *Daemon) projectPath(abs string) string {
	if _, ok := d.projects[abs]; ok {
		return abs
	}
	for p := range d.projects {
		if sameProject(p, abs) {
			return p
		}
	}
	return abs
}

// openProject는 프로젝트를 등록하고 저장소를 연다. 이미 열려 있으면 그대로 쓴다(멱등).
func (d *Daemon) openProject(path string, init bool) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	if home, _ := os.UserHomeDir(); home != "" && sameProject(abs, home) {
		return "", api.Errorf("bad_params", "the home folder cannot be a cera project: %s", abs)
	}
	if fi, err := os.Stat(abs); err != nil || !fi.IsDir() {
		return "", api.Errorf("not_found", "project folder not found: %s", abs)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	abs = d.projectPath(abs)
	cached, registered := d.projects[abs]
	if cached != nil {
		if init {
			return abs, ensureGitignore(abs)
		}
		return abs, nil
	}
	dir := filepath.Join(abs, ".cera")
	if _, err := os.Stat(dir); err != nil && !init {
		return "", api.Errorf("not_found", "not a cera project (run cera init): %s", abs)
	}
	s, err := store.Open(dir)
	if err != nil {
		return "", err
	}
	if init {
		if err := ensureGitignore(abs); err != nil {
			s.Close()
			return "", err
		}
	}
	d.projects[abs] = s
	if !registered {
		if err := d.saveProjectsLocked(); err != nil {
			delete(d.projects, abs)
			s.Close()
			return "", err
		}
	}
	return abs, nil
}

// ensureGitignore는 프로젝트의 .gitignore에 .cera/가 없으면 한 줄 더한다.
func ensureGitignore(root string) error {
	p := filepath.Join(root, ".gitignore")
	b, err := os.ReadFile(p)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	for _, line := range strings.Split(string(b), "\n") {
		if l := strings.TrimSpace(line); l == ".cera/" || l == ".cera" || l == "/.cera/" {
			return nil
		}
	}
	prefix := ""
	if len(b) > 0 && !strings.HasSuffix(string(b), "\n") {
		prefix = "\n"
	}
	f, err := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	_, err = f.WriteString(prefix + ".cera/\n")
	return errors.Join(err, f.Close())
}

func (d *Daemon) project(path string) (string, *store.Store, error) {
	if path == "" {
		return "", nil, api.Errorf("bad_params", "project is required")
	}
	abs, err := d.openProject(path, false)
	if err != nil {
		return "", nil, err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return abs, d.projects[abs], nil
}
