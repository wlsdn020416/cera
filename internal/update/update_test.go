package update

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestVersion(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"0.10.0", "0.9.0", true},
		{"v1.0.0", "0.99.99", true},
		{"0.9.0", "0.10.0", false},
		{"1.2.3", "1.2.3", false},
		{"1.2.4", "0.0.0-dev", false},
		{"2.0.0-beta", "1.0.0", false},
		{"1.2", "1.0.0", false},
		{"1.+2.0", "1.0.0", false},
	} {
		if got := newer(c.a, c.b); got != c.want {
			t.Errorf("newer(%q, %q) = %v", c.a, c.b, got)
		}
	}
	if !IsDev("0.0.0-dev") || !IsDev("") || IsDev("0.1.0") {
		t.Error("개발 빌드 구분이 틀렸다")
	}
}

func TestLatestSkipsDraftAndPrerelease(t *testing.T) {
	r, ok := latest([]ghRelease{
		{Tag: "v0.9.0"}, {Tag: "v3.0.0", Draft: true}, {Tag: "v2.0.0", Prerelease: true},
		{Tag: "v0.10.0"}, {Tag: "nightly"}, {Tag: "v4.0.0-rc1"}, {Tag: "v0.2.0"},
	})
	if !ok || r.Tag != "v0.10.0" {
		t.Fatalf("%+v %v", r, ok)
	}
	if _, ok := latest([]ghRelease{{Tag: "v1.0.0", Draft: true}}); ok {
		t.Fatal("초안만 있는데 골랐다")
	}
}

const testAsset = "Cera-test.bin"

// fakeServer는 서명까지 갖춘 가짜 릴리스 서버다. 항목을 바꿔 잘못된 릴리스를 만든다.
type fakeServer struct {
	*httptest.Server
	key      ed25519.PrivateKey
	body     []byte
	release  ghRelease
	manifest Manifest
	badSig   bool
	noSig    bool
	routes   map[string]http.HandlerFunc
	hits     map[string]int
}

func newFakeServer(t *testing.T, version string) *fakeServer {
	t.Helper()
	_, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeServer{key: key, body: []byte("new app"), hits: map[string]int{}, routes: map[string]http.HandlerFunc{}}
	f.Server = httptest.NewTLSServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.Close)
	path := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(path, f.body, 0o600); err != nil {
		t.Fatal(err)
	}
	file, err := HashFile(path)
	if err != nil {
		t.Fatal(err)
	}
	file.Name = testAsset
	f.manifest = Manifest{Version: version, Files: []File{file}}
	f.release = ghRelease{Tag: "v" + version, Body: "바뀐 내용", URL: "https://github.com/wlsdn020416/cera/releases/tag/v" + version, Assets: []ghAsset{
		{Name: testAsset, Size: file.Size, URL: f.URL + "/file"},
		{Name: ManifestName, URL: f.URL + "/manifest"},
		{Name: SignatureName, URL: f.URL + "/sig"},
	}}
	return f
}

func (f *fakeServer) serve(w http.ResponseWriter, r *http.Request) {
	f.hits[r.URL.Path]++
	if h := f.routes[r.URL.Path]; h != nil {
		h(w, r)
		return
	}
	manifest, sig, _ := Sign(f.manifest, f.key)
	switch r.URL.Path {
	case "/api":
		rel := f.release
		if f.noSig {
			rel.Assets = rel.Assets[:1]
		}
		_ = json.NewEncoder(w).Encode([]ghRelease{rel, {Tag: "v99.0.0", Prerelease: true}})
	case "/manifest":
		_, _ = w.Write(manifest)
	case "/sig":
		if f.badSig {
			_, other, _ := ed25519.GenerateKey(nil)
			_, sig, _ = Sign(f.manifest, other)
		}
		_, _ = w.Write(sig)
	case "/file":
		_, _ = w.Write(f.body)
	default:
		http.NotFound(w, r)
	}
}

func (f *fakeServer) source() source {
	return source{client: newClient(f.Client().Transport), api: f.URL + "/api", asset: testAsset,
		publicKey: base64.StdEncoding.EncodeToString(f.key.Public().(ed25519.PublicKey))}
}

// fakePlatform은 파일 하나짜리 앱을 바꾼다.
type fakePlatform struct {
	targetErr, prepareErr, applyErr, launchErr error
	exited                                     chan struct{}
	onLaunch                                   func()
	launched                                   []string // 켤 때의 앱 내용
	partial                                    bool     // 실패하기 전에 앱을 망가뜨린다
	restoreErr, laterErr                       error
	later                                      bool // 다음 로그인 때 되돌리도록 예약했다
}

func (p *fakePlatform) target(string) (string, error) { return "app", p.targetErr }
func (p *fakePlatform) prepare(_ context.Context, j *Job, file string) error {
	j.Installer = file
	return p.prepareErr
}
func (p *fakePlatform) helper(_ Job, exe string) (string, error) { return exe, nil }
func (p *fakePlatform) apply(_ context.Context, j Job) error {
	if p.applyErr != nil {
		if p.partial {
			_ = os.WriteFile(filepath.Join(j.App, "a"), []byte("half"), 0o600)
		}
		return p.applyErr
	}
	return os.WriteFile(filepath.Join(j.App, "a"), []byte("new"), 0o600)
}
func (p *fakePlatform) restore(_ context.Context, j Job) error {
	if p.restoreErr != nil {
		return p.restoreErr
	}
	return restoreFiles(filepath.Join(j.Work, "backup"), j.App, []string{"a"})
}
func (p *fakePlatform) restoreLater(Job) error {
	p.later = p.laterErr == nil
	return p.laterErr
}
func (p *fakePlatform) cancelRestore() { p.later = false }
func (p *fakePlatform) installed(_ context.Context, j Job) error {
	if b, _ := os.ReadFile(filepath.Join(j.App, "a")); string(b) != "new" {
		return errors.New("섞였다")
	}
	return nil
}
func (p *fakePlatform) launch(j Job) (<-chan struct{}, func(), error) {
	b, _ := os.ReadFile(filepath.Join(j.App, "a"))
	p.launched = append(p.launched, string(b))
	if len(p.launched) == 1 && string(b) == "new" {
		if p.launchErr != nil {
			return nil, nil, p.launchErr
		}
		if p.onLaunch != nil {
			p.onLaunch()
		}
	}
	return p.exited, func() {}, nil
}

type fixture struct {
	*Service
	p       *fakePlatform
	spawned [][]string
	quit    int
	busy    func(last bool) error
	unlocks int
}

func newFixture(t *testing.T, f *fakeServer, version string) *fixture {
	t.Helper()
	x := &fixture{p: &fakePlatform{}, busy: func(bool) error { return nil }}
	x.Service = New(Config{Version: version, Root: filepath.Join(t.TempDir(), "update"),
		Busy:   func(_ context.Context, last bool) error { return x.busy(last) },
		Unlock: func() { x.unlocks++ }, Quit: func() { x.quit++ }})
	x.Service.p = x.p
	x.spawn = func(exe string, args ...string) error { x.spawned = append(x.spawned, args); return nil }
	if f != nil {
		x.src = f.source()
	}
	return x
}

func (x *fixture) wait(t *testing.T) Status {
	t.Helper()
	for range 500 {
		x.mu.Lock()
		running := x.cancel != nil
		x.mu.Unlock()
		if st := x.Status(); !running && (st.Phase == PhaseIdle || st.Phase == PhaseRestarting) {
			return st
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("설치가 끝나지 않는다: %+v", x.Status())
	return Status{}
}

func (x *fixture) leftovers(t *testing.T) []string {
	t.Helper()
	got, _ := filepath.Glob(filepath.Join(x.cfg.Root, "work-*"))
	return got
}

func TestCheck(t *testing.T) {
	ctx := context.Background()
	t.Run("새 버전", func(t *testing.T) {
		x := newFixture(t, newFakeServer(t, "0.10.0"), "0.9.0")
		st := x.Check(ctx)
		if st.Release == nil || st.Release.Version != "0.10.0" || !st.Release.Installable || st.Release.Size != 7 || st.Release.Notes != "바뀐 내용" || st.CheckedMs == 0 || st.CheckError != "" {
			t.Fatalf("%+v %+v", st, st.Release)
		}
	})
	t.Run("같거나 낮은 버전", func(t *testing.T) {
		for _, v := range []string{"0.10.0", "0.11.0"} {
			x := newFixture(t, newFakeServer(t, "0.10.0"), v)
			if st := x.Check(ctx); st.Release != nil || st.CheckError != "" {
				t.Fatalf("%s: %+v", v, st)
			}
			if x.Install(ctx) == nil {
				t.Fatalf("%s: 설치를 시작했다", v)
			}
		}
	})
	t.Run("네트워크 실패", func(t *testing.T) {
		f := newFakeServer(t, "1.0.0")
		x := newFixture(t, f, "0.9.0")
		f.Close()
		if st := x.Check(ctx); st.CheckError == "" || st.Release != nil || st.Checking {
			t.Fatalf("%+v", st)
		}
	})
	t.Run("개발 빌드", func(t *testing.T) {
		f := newFakeServer(t, "1.0.0")
		x := newFixture(t, f, "0.0.0-dev")
		x.Start(ctx)
		if st := x.Check(ctx); !st.Dev || st.Release != nil || len(f.hits) != 0 || x.Install(ctx) == nil {
			t.Fatalf("%+v %v", st, f.hits)
		}
	})
	t.Run("설치할 수 없는 위치", func(t *testing.T) {
		x := newFixture(t, newFakeServer(t, "1.0.0"), "0.9.0")
		x.p.targetErr = errors.New("쓸 수 없음")
		if st := x.Check(ctx); st.Release.Installable || st.Release.Reason != "쓸 수 없음" {
			t.Fatalf("%+v", st.Release)
		}
	})
	t.Run("HTTP로 이동", func(t *testing.T) {
		f := newFakeServer(t, "1.0.0")
		plain := httptest.NewServer(http.HandlerFunc(f.serve))
		defer plain.Close()
		f.routes["/api"] = func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, plain.URL+"/api", http.StatusFound) }
		if st := newFixture(t, f, "0.9.0").Check(ctx); !strings.Contains(st.CheckError, "HTTPS") {
			t.Fatalf("%+v", st)
		}
	})
}

// 검증에 필요한 것이 하나라도 어긋나면 받지도 설치하지도 않고 다운로드 페이지만 안내한다.
func TestUnverifiedReleaseIsNotInstallable(t *testing.T) {
	for name, change := range map[string]func(*fakeServer, *Service){
		"빈 공개 키":    func(_ *fakeServer, s *Service) { s.src.publicKey = "" },
		"서명 없음":     func(f *fakeServer, _ *Service) { f.noSig = true },
		"잘못된 서명":    func(f *fakeServer, _ *Service) { f.badSig = true },
		"다른 버전의 목록": func(f *fakeServer, _ *Service) { f.manifest.Version = "0.9.5" },
		"다른 크기":     func(f *fakeServer, _ *Service) { f.manifest.Files[0].Size++ },
		"잘못된 체크섬":   func(f *fakeServer, _ *Service) { f.manifest.Files[0].SHA256 = "00" },
		"목록에 없는 파일": func(f *fakeServer, _ *Service) { f.manifest.Files[0].Name = "other" },
	} {
		t.Run(name, func(t *testing.T) {
			f := newFakeServer(t, "1.0.0")
			x := newFixture(t, f, "0.9.0")
			change(f, x.Service)
			st := x.Check(context.Background())
			if st.Release == nil || st.Release.Installable || st.Release.Reason == "" || !strings.HasPrefix(st.Release.PageURL, DownloadPage) {
				t.Fatalf("%+v", st.Release)
			}
			if x.Install(context.Background()) == nil || f.hits["/file"] != 0 || x.quit != 0 {
				t.Fatal("검증하지 못한 릴리스를 설치하려 했다")
			}
		})
	}
}

func TestInstallHandsOverToHelper(t *testing.T) {
	x := newFixture(t, newFakeServer(t, "1.0.0"), "0.9.0")
	x.Check(context.Background())
	if err := x.Install(context.Background()); err != nil {
		t.Fatal(err)
	}
	st := x.wait(t)
	if st.Phase != PhaseRestarting || st.Error != "" || st.Received != 7 || x.quit != 1 || len(x.spawned) != 1 {
		t.Fatalf("%+v quit=%d spawned=%v", st, x.quit, x.spawned)
	}
	var j Job
	if err := readJSON(x.spawned[0][1], &j); err != nil || j.From != "0.9.0" || j.Version != "1.0.0" || j.ParentPID != os.Getpid() {
		t.Fatalf("%+v %v", j, err)
	}
	if err := VerifyFile(j.Installer, j.File); err != nil {
		t.Fatal(err)
	}
}

// 설치하지 못하면 앱을 끄지 않고 받은 파일도 남기지 않는다.
func TestInstallFailures(t *testing.T) {
	respond := func(b string) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, b) }
	}
	for name, c := range map[string]struct {
		change func(*fakeServer, *fixture)
		want   string
	}{
		"해시가 다름":  {func(f *fakeServer, _ *fixture) { f.routes["/file"] = respond("NEW APP") }, "체크섬"},
		"짧음":      {func(f *fakeServer, _ *fixture) { f.routes["/file"] = respond("new") }, "크기"},
		"김":       {func(f *fakeServer, _ *fixture) { f.routes["/file"] = respond("new app and more") }, "크기"},
		"네트워크 실패": {func(f *fakeServer, _ *fixture) { f.routes["/file"] = http.NotFound }, "내려받기 실패"},
		"준비 실패":   {func(_ *fakeServer, x *fixture) { x.p.prepareErr = errors.New("dmg") }, "설치 준비 실패"},
		"받는 동안 시작한 작업": {func(_ *fakeServer, x *fixture) {
			x.busy = func(last bool) error {
				if last {
					return errors.New("실행 중")
				}
				return nil
			}
		}, "실행 중"},
		"도우미 실패": {func(_ *fakeServer, x *fixture) {
			x.spawn = func(string, ...string) error { return errors.New("spawn") }
		}, "도우미"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFakeServer(t, "1.0.0")
			x := newFixture(t, f, "0.9.0")
			x.Check(context.Background())
			c.change(f, x)
			if err := x.Install(context.Background()); err != nil {
				t.Fatal(err)
			}
			st := x.wait(t)
			// 상태가 idle로 바뀌는 것은 goroutine의 마지막 단계다.
			for i := 0; st.Error == "" && i < 200; i++ {
				time.Sleep(5 * time.Millisecond)
				st = x.Status()
			}
			if st.Phase != PhaseIdle || !strings.Contains(st.Error, c.want) || x.quit != 0 {
				t.Fatalf("%+v quit=%d", st, x.quit)
			}
			if got := x.leftovers(t); len(got) != 0 {
				t.Fatalf("받은 파일이 남았다: %v", got)
			}
			if _, err := os.Stat(jobFile(x.cfg.Root)); err == nil {
				t.Fatal("job.json이 남았다")
			}
		})
	}
}

func TestInstallBlockedWhileBusy(t *testing.T) {
	f := newFakeServer(t, "1.0.0")
	x := newFixture(t, f, "0.9.0")
	x.Check(context.Background())
	x.busy = func(bool) error { return errors.New("실행 #1 진행 중") }
	if err := x.Install(context.Background()); err == nil || err.Error() != "실행 #1 진행 중" {
		t.Fatal(err)
	}
	if f.hits["/file"] != 0 || x.Status().Phase != PhaseIdle {
		t.Fatal("막혔는데 내려받았다")
	}
	x.busy = func(bool) error { return nil }
	if err := x.Install(context.Background()); err != nil {
		t.Fatalf("막힌 뒤 다시 설치할 수 없다: %v", err)
	}
	x.wait(t)
}

func TestCancelDownload(t *testing.T) {
	f := newFakeServer(t, "1.0.0")
	started := make(chan struct{})
	f.routes["/file"] = func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "new")
		w.(http.Flusher).Flush()
		close(started)
		<-r.Context().Done()
	}
	x := newFixture(t, f, "0.9.0")
	x.Check(context.Background())
	if err := x.Install(context.Background()); err != nil {
		t.Fatal(err)
	}
	<-started
	if x.Install(context.Background()) == nil {
		t.Fatal("두 번 시작했다")
	}
	x.Cancel()
	for i := 0; x.Status().Phase != PhaseIdle && i < 500; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	if st := x.Status(); st.Phase != PhaseIdle || st.Error != "" || x.quit != 0 || len(x.leftovers(t)) != 0 {
		t.Fatalf("%+v quit=%d %v", st, x.quit, x.leftovers(t))
	}
}

func TestSettingsPersist(t *testing.T) {
	x := newFixture(t, nil, "0.9.0")
	if !x.Status().AutoCheck {
		t.Fatal("기본값은 켜짐이다")
	}
	if err := x.SetAutoCheck(false); err != nil {
		t.Fatal(err)
	}
	if again := New(x.cfg); again.Status().AutoCheck {
		t.Fatal("끈 설정이 남지 않았다")
	}
}

// ---- 도우미 ----

type helperRun struct {
	h   helper
	p   *fakePlatform
	j   Job
	app string
}

func newHelperRun(t *testing.T) *helperRun {
	t.Helper()
	root := t.TempDir()
	r := &helperRun{p: &fakePlatform{exited: make(chan struct{})}, app: filepath.Join(root, "app")}
	r.j = Job{From: "0.9.0", Version: "1.0.0", App: r.app, Work: filepath.Join(root, "work-1"), ParentPID: 1, CreatedMs: time.Now().UnixMilli()}
	if err := os.MkdirAll(r.app, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(r.app, "a"), []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := backupFiles(r.app, filepath.Join(r.j.Work, "backup"), []string{"a", "missing"}); err != nil {
		t.Fatal(err)
	}
	r.h = helper{p: r.p, root: root, stop: func(context.Context) error { return nil }, alive: func(int) bool { return false },
		poll: time.Millisecond, exit: 20 * time.Millisecond, confirm: 50 * time.Millisecond, log: log.New(io.Discard, "", 0)}
	return r
}

func (r *helperRun) content(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(r.app, "a"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestHelperSuccess(t *testing.T) {
	r := newHelperRun(t)
	s := New(Config{Version: "1.0.0", Root: r.h.root})
	r.p.onLaunch = s.Confirm // 새 앱이 화면을 띄웠다
	if err := r.h.run(context.Background(), r.j); err != nil {
		t.Fatal(err)
	}
	if r.content(t) != "new" || len(r.p.launched) != 1 {
		t.Fatalf("%q %v", r.content(t), r.p.launched)
	}
	if last := s.lastResult(); last == nil || !last.OK || last.Version != "1.0.0" {
		t.Fatalf("%+v", last)
	}
}

func TestHelperRestoresPreviousVersion(t *testing.T) {
	for name, c := range map[string]struct {
		change func(*helperRun)
		want   string
	}{
		"설치 실패":    {func(r *helperRun) { r.p.applyErr, r.p.partial = errors.New("nsis"), true }, "nsis"},
		"켜기 실패":    {func(r *helperRun) { r.p.launchErr = errors.New("open") }, "켜지 못했습니다"},
		"켜지자마자 꺼짐": {func(r *helperRun) { close(r.p.exited) }, "종료됐습니다"},
		"진행 중인 작업": {func(r *helperRun) {
			r.h.stop = func(context.Context) error { return errors.New("실행 #1 진행 중") }
		}, "실행 #1"},
	} {
		t.Run(name, func(t *testing.T) {
			r := newHelperRun(t)
			c.change(r)
			if err := r.h.run(context.Background(), r.j); err == nil {
				t.Fatal("실패를 알리지 않았다")
			}
			if got := r.content(t); got != "old" {
				t.Fatalf("이전 버전이 아니다: %q", got)
			}
			if n := len(r.p.launched); n == 0 || r.p.launched[n-1] != "old" {
				t.Fatalf("이전 버전을 다시 켜지 않았다: %v", r.p.launched)
			}
			s := New(Config{Version: "0.9.0", Root: r.h.root})
			s.recover()
			if last := s.Status().Last; last == nil || last.OK || !strings.Contains(last.Error, c.want) {
				t.Fatalf("%+v", last)
			}
		})
	}
}

// 되돌리지 못하면 기록과 백업을 남겨 다음 로그인 때 되돌린다.
func TestHelperRestoresLater(t *testing.T) {
	broken := func(t *testing.T) *helperRun {
		r := newHelperRun(t)
		r.p.applyErr, r.p.partial, r.p.restoreErr = errors.New("nsis"), true, errors.New("잠긴 파일")
		if err := r.h.run(context.Background(), r.j); err == nil || !strings.Contains(err.Error(), "다음 로그인") {
			t.Fatal(err)
		}
		if err := readJSON(jobFile(r.h.root), &r.j); err != nil || !r.p.later || !r.j.RestoreLater || r.j.Phase != phaseApplying {
			t.Fatalf("다시 되돌릴 기록이 없다: %v %+v", err, r.j)
		}
		r.j.HelperPID = 0 // 도우미가 끝났다
		if err := writeJSON(jobFile(r.h.root), r.j); err != nil {
			t.Fatal(err)
		}
		return r
	}
	open := func(r *helperRun, version string) *Service {
		s := New(Config{Version: version, Root: r.h.root, Busy: func(context.Context, bool) error { return nil }})
		s.p = r.p
		s.recover()
		s.Confirm()
		return s
	}
	pending := func(r *helperRun) bool {
		_, job := os.Stat(jobFile(r.h.root))
		_, backup := os.Stat(filepath.Join(r.j.Work, "backup", "a"))
		return job == nil && backup == nil && r.p.later
	}
	t.Run("다음 로그인", func(t *testing.T) {
		r := broken(t)
		for _, v := range []string{"0.9.0", "1.0.0"} { // 섞인 채로 켜도 백업을 지키고 새로 설치하지 않는다
			s := open(r, v)
			if !pending(r) {
				t.Fatalf("%s를 켜자 되돌릴 수 없게 됐다", v)
			}
			if _, err := s.ready(context.Background()); err == nil {
				t.Fatal("되돌리기 전에 새 설치를 시작했다")
			}
		}
		r.p.restoreErr = nil
		_ = r.h.fail(context.Background(), r.j, errors.New("끊김"))
		if _, err := os.Stat(jobFile(r.h.root)); err == nil || r.content(t) != "old" {
			t.Fatalf("되돌리지 못했다: %q", r.content(t))
		}
	})
	t.Run("새 버전을 직접 설치", func(t *testing.T) {
		r := broken(t)
		if err := os.WriteFile(filepath.Join(r.app, "a"), []byte("new"), 0o600); err != nil {
			t.Fatal(err)
		}
		if s := open(r, "1.0.0"); pending(r) || r.p.later || !s.Status().Last.OK {
			t.Fatal("직접 설치한 뒤에도 되돌리려 한다")
		}
	})
	t.Run("다른 버전을 직접 설치", func(t *testing.T) {
		r := broken(t)
		if open(r, "1.1.0"); pending(r) || r.p.later {
			t.Fatal("직접 설치한 뒤에도 되돌리려 한다")
		}
	})
	t.Run("예약할 수 없음", func(t *testing.T) {
		r := newHelperRun(t)
		r.p.applyErr, r.p.restoreErr, r.p.laterErr = errors.New("a"), errors.New("b"), errors.New("c")
		_ = r.h.run(context.Background(), r.j)
		if _, err := os.Stat(jobFile(r.h.root)); err == nil {
			t.Fatal("할 수 없는 예약을 남겨 다음 설치를 막는다")
		}
	})
}

func TestHelperKeepsAppThatDoesNotQuit(t *testing.T) {
	r := newHelperRun(t)
	r.h.alive = func(int) bool { return true }
	if err := r.h.run(context.Background(), r.j); err == nil {
		t.Fatal("켜진 앱을 바꿨다")
	}
	if r.content(t) != "old" || len(r.p.launched) != 0 {
		t.Fatalf("%q %v", r.content(t), r.p.launched)
	}
}

// 늦게 뜨는 새 앱은 끄지 않는다. 나중에 화면이 뜨면 그 앱이 설치를 마친다.
func TestHelperLeavesSlowApp(t *testing.T) {
	r := newHelperRun(t)
	if err := r.h.run(context.Background(), r.j); err != nil {
		t.Fatal(err)
	}
	if r.content(t) != "new" {
		t.Fatal("되돌렸다")
	}
	s := New(Config{Version: "1.0.0", Root: r.h.root})
	s.recover()
	if s.Status().Last != nil {
		t.Fatal("확인 전에 끝난 것으로 봤다")
	}
	s.Confirm()
	if last := s.Status().Last; last == nil || !last.OK {
		t.Fatalf("%+v", last)
	}
}

func TestRecoverInterruptedInstall(t *testing.T) {
	r := newHelperRun(t)
	r.j.HelperPID, r.j.Phase = 0, phaseApplying // 도우미가 사라졌다
	if err := writeJSON(jobFile(r.h.root), r.j); err != nil {
		t.Fatal(err)
	}
	s := New(Config{Version: "0.9.0", Root: r.h.root})
	s.recover()
	if last := s.Status().Last; last == nil || last.OK || last.Error == "" {
		t.Fatalf("%+v", last)
	}
	if _, err := os.Stat(jobFile(r.h.root)); err == nil {
		t.Fatal("job.json이 남았다")
	}
}

func TestDefaultBuildHasNoKey(t *testing.T) {
	if PublicKey() != "" {
		t.Skip("배포 키가 들어 있다")
	}
	if s := New(Config{Version: "0.1.0", Root: t.TempDir()}); s.src.publicKey != "" {
		t.Fatal("키가 없는데 자동 설치가 켜졌다")
	}
}
