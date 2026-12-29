package update

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

// 설치 단계(Status.Phase).
const (
	PhaseIdle        = ""
	PhaseDownloading = "downloading"
	PhaseVerifying   = "verifying"
	PhaseInstalling  = "installing" // 교체 준비
	PhaseRestarting  = "restarting" // 앱을 끄고 도우미에게 넘김. 취소할 수 없다
)

const checkEvery = 24 * time.Hour

// Config는 앱이 넘기는 설정과 연결이다.
type Config struct {
	Version string // 지금 앱의 버전
	Root    string // 설정, 받은 파일, 결과를 두는 폴더
	// Busy는 설치를 막는 이유다. 막을 것이 없으면 nil. last면 종료 직전이므로 새 작업을 받지 않게 잠근다.
	Busy func(ctx context.Context, last bool) error
	// Unlock은 Busy가 잠근 것을 푼다(종료하지 못했을 때).
	Unlock   func()
	Quit     func()
	OnChange func(Status)
}

// Status는 화면에 보일 업데이트 상태 전부다.
type Status struct {
	Current    string   `json:"current"`
	Dev        bool     `json:"dev"`        // 개발 빌드라 확인하지 않는다
	AutoCheck  bool     `json:"auto_check"` // 켤 때와 24시간마다 확인
	Checking   bool     `json:"checking"`
	CheckedMs  int64    `json:"checked_ms"`            // 마지막으로 확인을 마친 시각(없으면 0)
	CheckError string   `json:"check_error,omitempty"` // 마지막 확인이 실패한 이유. 설정에만 보인다
	Release    *Release `json:"release,omitempty"`     // 새 버전(없으면 비어 있다)
	Phase      string   `json:"phase"`                 // "", downloading, verifying, installing, restarting
	Received   int64    `json:"received"`              // 받은 바이트. 전체는 release.size
	Error      string   `json:"error,omitempty"`       // 이번 설치가 실패한 이유
	Last       *Result  `json:"last,omitempty"`        // 지난 설치 결과
}

type settings struct {
	AutoOff   bool  `json:"auto_check_off"`
	CheckedMs int64 `json:"checked_ms"`
}

// Service는 확인과 설치를 맡는다. 사용자가 Install을 부르기 전에는 아무것도 내려받지 않는다.
type Service struct {
	cfg   Config
	src   source
	p     platform
	exe   string
	spawn func(exe string, args ...string) error

	mu     sync.Mutex
	st     Status
	set    settings
	cancel context.CancelFunc // 진행 중인 설치
}

// New는 서비스를 만든다. Start를 부르기 전에는 네트워크를 쓰지 않는다.
func New(cfg Config) *Service {
	exe, _ := os.Executable()
	s := &Service{cfg: cfg, p: newPlatform(), exe: exe, src: source{
		client: newClient(nil), api: releasesAPI, publicKey: PublicKey(), asset: AssetName(runtime.GOOS, runtime.GOARCH),
	}}
	s.spawn = s.startHelper
	_ = readJSON(s.settingsFile(), &s.set)
	s.st = Status{Current: cfg.Version, Dev: IsDev(cfg.Version), AutoCheck: !s.set.AutoOff, CheckedMs: s.set.CheckedMs}
	return s
}

func (s *Service) settingsFile() string { return filepath.Join(s.cfg.Root, "settings.json") }

// Status는 지금 상태의 복사본이다.
func (s *Service) Status() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.st
}

func (s *Service) update(fn func(*Status)) {
	s.mu.Lock()
	fn(&s.st)
	st := s.st
	s.mu.Unlock()
	if s.cfg.OnChange != nil {
		s.cfg.OnChange(st)
	}
}

// Start는 끊긴 설치를 정리하고, 지금과 24시간마다 확인한다. ctx가 끝나면 멈춘다.
func (s *Service) Start(ctx context.Context) {
	s.recover()
	if IsDev(s.cfg.Version) {
		return
	}
	go func() {
		// 잠자기 동안 타이머가 멈추므로 자주 깨어 벽시계로 24시간을 잰다.
		t := time.NewTicker(10 * time.Minute)
		defer t.Stop()
		var last time.Time
		for {
			if now := time.Now().Round(0); s.Status().AutoCheck && now.Sub(last) >= checkEvery {
				last = now
				s.Check(ctx)
			}
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	}()
}

// SetAutoCheck는 자동 확인을 켜고 끈다. 직접 확인은 계속 할 수 있다.
func (s *Service) SetAutoCheck(on bool) error {
	s.mu.Lock()
	next := s.set
	next.AutoOff = !on
	err := writeJSON(s.settingsFile(), next)
	if err == nil {
		s.set = next
	}
	s.mu.Unlock()
	if err == nil {
		s.update(func(st *Status) { st.AutoCheck = on })
	}
	return err
}

// Check는 새 버전을 확인한다. 실패는 오류가 아니라 Status.CheckError로 남긴다.
func (s *Service) Check(ctx context.Context) Status {
	s.mu.Lock()
	skip := s.st.Dev || s.st.Checking || s.st.Phase != PhaseIdle
	if !skip {
		s.st.Checking = true
	}
	s.mu.Unlock()
	if skip {
		return s.Status()
	}
	s.update(func(*Status) {})
	r, err := s.src.find(ctx, s.cfg.Version)
	if err == nil && r != nil && r.Installable {
		if _, e := s.p.target(s.exe); e != nil {
			r.Installable, r.Reason = false, e.Error()
		}
	}
	s.update(func(st *Status) {
		st.Checking = false
		if err != nil {
			st.CheckError = "확인 실패: " + err.Error()
			return
		}
		st.CheckError, st.Release, st.CheckedMs = "", r, time.Now().UnixMilli()
		s.set.CheckedMs = st.CheckedMs
		_ = writeJSON(s.settingsFile(), s.set)
	})
	return s.Status()
}

// Install은 사용자가 누른 설치를 시작한다. 시작할 수 없으면 이유를 돌려주고, 그 뒤의 진행과 실패는 Status로 알린다.
func (s *Service) Install(ctx context.Context) error {
	if s.Status().Dev {
		return errors.New("개발 빌드는 업데이트하지 않습니다")
	}
	s.mu.Lock()
	r := s.st.Release
	switch {
	case s.cancel != nil || s.st.Phase != PhaseIdle:
		s.mu.Unlock()
		return errors.New("이미 설치하고 있습니다")
	case r == nil:
		s.mu.Unlock()
		return errors.New("설치할 새 버전이 없습니다")
	case !r.Installable:
		s.mu.Unlock()
		return errors.New(r.Reason)
	case !newer(r.Version, s.cfg.Version):
		s.mu.Unlock()
		return errors.New("현재보다 높은 버전만 설치할 수 있습니다")
	}
	ctx, cancel := context.WithCancel(ctx)
	s.cancel = cancel
	s.mu.Unlock()
	app, err := s.ready(ctx)
	if err != nil {
		s.done(cancel)
		return err
	}
	s.update(func(st *Status) { st.Phase, st.Received, st.Error = PhaseDownloading, 0, "" })
	go func() {
		err := s.install(ctx, r, app)
		canceled := errors.Is(ctx.Err(), context.Canceled)
		s.done(cancel)
		if err != nil {
			s.update(func(st *Status) {
				st.Phase, st.Received = PhaseIdle, 0
				if !canceled {
					st.Error = err.Error()
				}
			})
		}
	}()
	return nil
}

func (s *Service) done(cancel context.CancelFunc) {
	cancel()
	s.mu.Lock()
	s.cancel = nil
	s.mu.Unlock()
}

func (s *Service) ready(ctx context.Context) (string, error) {
	app, err := s.p.target(s.exe)
	if err != nil {
		return "", err
	}
	var j Job
	if readJSON(jobFile(s.cfg.Root), &j) == nil {
		if j.helperAlive() {
			return "", errors.New("다른 Cera 창에서 설치하고 있습니다")
		}
		if j.RestoreLater { // 지금 설치하면 섞인 파일이 새 백업이 된다
			return "", errors.New("지난 설치를 아직 되돌리지 못했습니다. 다시 로그인하거나 설치파일로 설치하세요")
		}
	}
	return app, s.cfg.Busy(ctx, false)
}

// Cancel은 앱을 끄기 전까지의 설치를 취소한다. 받은 파일은 지운다.
func (s *Service) Cancel() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cancel != nil && s.st.Phase != PhaseRestarting {
		s.cancel()
	}
}

func (s *Service) install(ctx context.Context, r *Release, app string) (err error) {
	if err := os.MkdirAll(s.cfg.Root, 0o700); err != nil {
		return err
	}
	// MkdirTemp는 본인만 쓸 수 있는(0700) 새 폴더를 만든다.
	work, err := os.MkdirTemp(s.cfg.Root, "work-")
	if err != nil {
		return err
	}
	j := Job{From: s.cfg.Version, Version: r.Version, App: app, Work: work, File: r.file, ParentPID: os.Getpid(), HelperPID: os.Getpid(), Phase: phaseWaiting, CreatedMs: time.Now().UnixMilli()}
	defer func() {
		if err != nil {
			s.clean(j)
		}
	}()

	file := filepath.Join(work, s.src.asset)
	var shown time.Time
	if err := s.src.download(ctx, r, file, func(n int64) {
		if now := time.Now(); n == r.file.Size || now.Sub(shown) >= 200*time.Millisecond {
			shown = now
			s.update(func(st *Status) { st.Received = n })
		}
	}); err != nil {
		return fmt.Errorf("내려받기 실패: %w", err)
	}
	s.update(func(st *Status) { st.Phase = PhaseVerifying })
	if err := VerifyFile(file, r.file); err != nil {
		return fmt.Errorf("검증 실패: %w", err)
	}
	s.update(func(st *Status) { st.Phase = PhaseInstalling })
	if err := s.p.prepare(ctx, &j, file); err != nil {
		return fmt.Errorf("설치 준비 실패: %w", err)
	}
	exe, err := s.p.helper(j, s.exe)
	if err != nil {
		return err
	}

	// 받는 동안 시작한 작업이 있는지 다시 보고, 그 뒤로는 새 작업을 받지 않는다.
	if err := s.cfg.Busy(ctx, true); err != nil {
		return err
	}
	// 취소와 넘기기가 엇갈리지 않게 같은 잠금 안에서 정한다.
	s.mu.Lock()
	if err := ctx.Err(); err != nil {
		s.mu.Unlock()
		s.cfg.Unlock()
		return err
	}
	s.st.Phase = PhaseRestarting
	s.mu.Unlock()
	s.update(func(*Status) {})
	if err := writeJSON(jobFile(s.cfg.Root), j); err != nil {
		s.cfg.Unlock()
		return err
	}
	if err := s.spawn(exe, HelperArg, jobFile(s.cfg.Root)); err != nil {
		os.Remove(jobFile(s.cfg.Root))
		s.cfg.Unlock()
		return fmt.Errorf("설치 도우미를 켜지 못했습니다: %w", err)
	}
	s.cfg.Quit()
	go s.watchQuit()
	return nil
}

// watchQuit은 앱이 끝내 꺼지지 않아 도우미가 포기했을 때 다시 쓸 수 있게 한다.
func (s *Service) watchQuit() {
	for range 90 {
		time.Sleep(time.Second)
		if _, err := os.Stat(jobFile(s.cfg.Root)); errors.Is(err, os.ErrNotExist) {
			break
		}
	}
	s.cfg.Unlock()
	last := s.lastResult()
	s.update(func(st *Status) {
		st.Phase, st.Last, st.Error = PhaseIdle, last, "앱이 종료되지 않아 설치하지 않았습니다"
	})
}

func (s *Service) startHelper(exe string, args ...string) error {
	cmd := exec.Command(exe, args...)
	cmd.Dir = s.cfg.Root // 바꿀 앱 폴더를 붙잡지 않게 한다
	detached(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

func (s *Service) lastResult() *Result {
	var r Result
	if readJSON(resultFile(s.cfg.Root), &r) != nil {
		return nil
	}
	return &r
}

// recover는 도우미가 끝내지 못한 설치를 정리하고 지난 결과를 읽는다.
func (s *Service) recover() {
	var j Job
	if readJSON(jobFile(s.cfg.Root), &j) == nil && j.Version != s.cfg.Version && !j.helperAlive() && !(j.RestoreLater && j.From == s.cfg.Version) {
		if j.RestoreLater {
			s.p.cancelRestore() // 다른 버전을 직접 설치했으므로 되돌리지 않는다
		}
		_ = writeJSON(resultFile(s.cfg.Root), Result{From: j.From, Version: j.Version, Error: "설치가 중간에 끊겨 이전 버전을 유지했습니다", AtMs: time.Now().UnixMilli()})
		os.Remove(jobFile(s.cfg.Root))
		go s.clean(j)
	}
	go s.sweep()
	last := s.lastResult()
	s.update(func(st *Status) { st.Last = last })
}

// Confirm은 화면이 떴음을 알린다. 방금 설치한 버전이면 설치를 마치고 이전 버전을 지운다.
func (s *Service) Confirm() {
	var j Job
	if readJSON(jobFile(s.cfg.Root), &j) != nil || j.Version != s.cfg.Version || (j.Phase != phaseLaunching && j.helperAlive()) {
		return
	}
	if j.RestoreLater {
		// 되돌리지 못해 파일이 섞였을 수 있다. 모두 새 버전일 때만 설치된 것으로 본다.
		if s.p.installed(context.Background(), j) != nil {
			return
		}
		s.p.cancelRestore()
	}
	r := &Result{From: j.From, Version: j.Version, OK: true, AtMs: time.Now().UnixMilli()}
	_ = writeJSON(resultFile(s.cfg.Root), r)
	if err := os.Remove(jobFile(s.cfg.Root)); err != nil {
		return
	}
	s.update(func(st *Status) { st.Last = r })
	go s.clean(j)
}

// clean은 설치 하나가 남긴 폴더를 지운다. Windows에서는 도우미가 꺼질 때까지 지워지지 않아 다시 해 본다.
func (s *Service) clean(j Job) {
	dirs := []string{}
	if filepath.Dir(j.Work) == filepath.Clean(s.cfg.Root) {
		dirs = append(dirs, j.Work)
	}
	if stage := filepath.Dir(j.Staged); j.Staged != "" && strings.HasPrefix(filepath.Base(stage), stagePrefix) {
		dirs = append(dirs, stage)
	}
	for _, d := range dirs {
		for i := 0; os.RemoveAll(d) != nil && i < 10; i++ {
			time.Sleep(time.Second)
		}
	}
}

// sweep은 앱이 갑자기 꺼져 남은 폴더를 지운다. 다른 창이 쓰는 중일 수 있어 하루 지난 것만 지운다.
func (s *Service) sweep() {
	var j Job
	_ = readJSON(jobFile(s.cfg.Root), &j)
	old, _ := filepath.Glob(filepath.Join(s.cfg.Root, "work-*"))
	if app, err := s.p.target(s.exe); err == nil && !IsDev(s.cfg.Version) {
		stages, _ := filepath.Glob(filepath.Join(filepath.Dir(app), stagePrefix+"*"))
		old = append(old, stages...)
	}
	for _, d := range old {
		fi, err := os.Lstat(d)
		if err == nil && fi.IsDir() && time.Since(fi.ModTime()) > 24*time.Hour && d != j.Work && d != filepath.Dir(j.Staged) {
			_ = os.RemoveAll(d)
		}
	}
}
