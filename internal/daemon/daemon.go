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
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/wlsdn020416/cera/internal/api"
	"github.com/wlsdn020416/cera/internal/hc"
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

	mu       sync.Mutex
	hcc      *hc.Client
	hcErr    string
	terms    map[string]hc.Terminal
	projects map[string]*store.Store // 절대 경로 → 저장소
	subs     map[*api.Conn]chan liveEvent
	sent     *recent // worker.send 멱등성 키(최근 것만)
	liveSeq  uint64
}

type liveEvent struct {
	Seq      uint64       `json:"seq"`
	Type     string       `json:"type"` // terminal, terminal_removed, hc
	Terminal *hc.Terminal `json:"terminal,omitempty"`
	Address  string       `json:"address,omitempty"`
	HC       *HCStatus    `json:"hc,omitempty"`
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
	return &Daemon{cfg: cfg, log: cfg.Logger, terms: map[string]hc.Terminal{}, projects: map[string]*store.Store{}, subs: map[*api.Conn]chan liveEvent{}, sent: newRecent(512)}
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
	}
	l, err := api.Listen(d.cfg.Socket)
	if err != nil {
		return fmt.Errorf("listen %s: %w", d.cfg.Socket, err)
	}
	ctx, d.stop = context.WithCancel(ctx)
	d.started = time.Now()
	if err := os.MkdirAll(d.cfg.Home, 0o755); err != nil {
		return err
	}
	d.loadProjects()
	d.log.Printf("listening on %s (pid %d)", d.cfg.Socket, os.Getpid())

	go d.watchHC(ctx)
	srv := api.NewServer()
	d.routes(srv)
	err = srv.Serve(ctx, l)
	d.mu.Lock()
	for _, s := range d.projects {
		s.Close()
	}
	if d.hcc != nil {
		d.hcc.Close()
	}
	d.mu.Unlock()
	d.log.Printf("stopped")
	return err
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
	ev, snap, err := c.Subscribe(ctx, map[string]any{})
	if err != nil {
		return err
	}
	d.setHC(c, nil)
	d.resetTerms(snap.Terminals)
	d.log.Printf("hc %s connected, %d terminals", c.Hello().Version, len(snap.Terminals))
	for {
		n, err := ev.Next(ctx)
		if err != nil {
			return err
		}
		switch {
		case n.Missed != nil:
			d.resetTerms(n.Missed.Terminals)
		case n.Event != nil && n.Event.Terminal != "":
			d.refreshTerm(ctx, c, n.Event)
		}
	}
}

func (d *Daemon) setHC(c *hc.Client, err error) {
	d.mu.Lock()
	d.hcc = c
	d.hcErr = ""
	if err != nil {
		d.hcErr = err.Error()
	}
	st := d.hcStatusLocked()
	d.mu.Unlock()
	d.broadcast(liveEvent{Type: "hc", HC: &st})
}

func (d *Daemon) hcStatusLocked() HCStatus {
	if d.hcc == nil {
		return HCStatus{Error: d.hcErr}
	}
	return HCStatus{Connected: true, Version: d.hcc.Hello().Version}
}

func (d *Daemon) resetTerms(list []hc.Terminal) {
	d.mu.Lock()
	d.terms = map[string]hc.Terminal{}
	for _, t := range list {
		d.terms[t.Address] = t
	}
	d.mu.Unlock()
	for _, t := range list {
		t := t
		d.broadcast(liveEvent{Type: "terminal", Terminal: &t})
	}
}

// refreshTerm은 이벤트를 받은 터미널의 최신 정보를 다시 읽는다. 이벤트별 data 형식에 기대지 않는다.
func (d *Daemon) refreshTerm(ctx context.Context, c *hc.Client, e *hc.Event) {
	if e.Type == "removed" {
		d.mu.Lock()
		delete(d.terms, e.Terminal)
		d.mu.Unlock()
		d.broadcast(liveEvent{Type: "terminal_removed", Address: e.Terminal})
		return
	}
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	t, err := c.Get(cctx, e.Terminal)
	cancel()
	if err != nil {
		if hc.IsKind(err, "not_found") {
			d.mu.Lock()
			delete(d.terms, e.Terminal)
			d.mu.Unlock()
			d.broadcast(liveEvent{Type: "terminal_removed", Address: e.Terminal})
		}
		return
	}
	d.mu.Lock()
	d.terms[t.Address] = t
	d.mu.Unlock()
	d.broadcast(liveEvent{Type: "terminal", Terminal: &t})
}

func (d *Daemon) broadcast(e liveEvent) {
	d.mu.Lock()
	d.liveSeq++
	e.Seq = d.liveSeq
	for _, ch := range d.subs {
		select {
		case ch <- e:
		default: // 느린 구독자는 건너뛴다. 클라이언트는 seq 틈을 보고 state.get으로 맞춘다
		}
	}
	d.mu.Unlock()
}

// ---- 프로젝트 ----

func (d *Daemon) projectsFile() string { return filepath.Join(d.cfg.Home, "projects.json") }

func (d *Daemon) loadProjects() {
	b, err := os.ReadFile(d.projectsFile())
	if err != nil {
		return
	}
	var paths []string
	if json.Unmarshal(b, &paths) != nil {
		return
	}
	for _, p := range paths {
		if _, err := d.openProject(p, false); err != nil {
			d.log.Printf("project %s: %v", p, err)
		}
	}
}

func (d *Daemon) saveProjectsLocked() {
	paths := make([]string, 0, len(d.projects))
	for p := range d.projects {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	b, _ := json.MarshalIndent(paths, "", "  ")
	_ = os.WriteFile(d.projectsFile(), b, 0o644)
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
	if _, ok := d.projects[abs]; ok {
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
		ensureGitignore(abs)
	}
	d.projects[abs] = s
	d.saveProjectsLocked()
	return abs, nil
}

// ensureGitignore는 프로젝트의 .gitignore에 .cera/가 없으면 한 줄 더한다.
func ensureGitignore(root string) {
	p := filepath.Join(root, ".gitignore")
	b, _ := os.ReadFile(p)
	for _, line := range strings.Split(string(b), "\n") {
		if l := strings.TrimSpace(line); l == ".cera/" || l == ".cera" || l == "/.cera/" {
			return
		}
	}
	prefix := ""
	if len(b) > 0 && !strings.HasSuffix(string(b), "\n") {
		prefix = "\n"
	}
	f, err := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	f.WriteString(prefix + ".cera/\n")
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
