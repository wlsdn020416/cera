package update

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"
)

// HelperArg로 켠 앱은 화면을 띄우지 않고 설치 도우미로 돈다. 뒤에 job.json 경로가 온다.
const HelperArg = "--cera-update-helper"

const (
	phaseWaiting   = "waiting"   // 앱이 꺼지기를 기다림. 아직 바꾼 것이 없다
	phaseApplying  = "applying"  // 교체 중
	phaseLaunching = "launching" // 교체를 마치고 새 앱이 화면을 띄우기를 기다림
)

// Job은 도우미에게 넘기는 설치 하나다. 새 앱이 화면을 띄우면 파일을 지운다.
type Job struct {
	From      string `json:"from"`
	Version   string `json:"version"`
	App       string `json:"app"`                 // macOS: Cera.app, Windows: 설치 폴더
	Staged    string `json:"staged,omitempty"`    // macOS: 준비한 새 앱(교체 뒤에는 이전 앱)
	Installer string `json:"installer,omitempty"` // Windows: 검증한 설치파일
	File      File   `json:"file"`
	Work      string `json:"work"` // 받은 파일과 백업을 두는 폴더
	ParentPID int    `json:"parent_pid"`
	HelperPID int    `json:"helper_pid"`
	Phase     string `json:"phase"`
	// RestoreLater면 되돌리지 못해 다음 로그인 때 다시 한다. 그때까지 백업을 지우지 않는다.
	RestoreLater bool  `json:"restore_later,omitempty"`
	CreatedMs    int64 `json:"created_ms"`
}

// Result는 지난 설치의 결과다.
type Result struct {
	From    string `json:"from"`
	Version string `json:"version"`
	OK      bool   `json:"ok"`
	Error   string `json:"error,omitempty"`
	AtMs    int64  `json:"at_ms"`
}

// platform은 운영체제마다 다른 설치 방법이다.
type platform interface {
	// target은 바꿀 앱을 찾는다. 바로 설치할 수 없는 곳이면 이유를 돌려준다.
	target(exe string) (string, error)
	// prepare는 검증한 file로 교체 준비를 한다. 기존 앱은 건드리지 않는다.
	prepare(ctx context.Context, j *Job, file string) error
	// helper는 도우미로 켤 실행 파일이다.
	helper(j Job, exe string) (string, error)
	apply(ctx context.Context, j Job) error
	// restore는 바뀐 것이 있을 때만 이전 버전으로 되돌린다. 여러 번 불러도 된다.
	restore(ctx context.Context, j Job) error
	// restoreLater는 다음 로그인 때 다시 되돌리도록 예약한다. 할 수 없으면 오류다.
	restoreLater(j Job) error
	cancelRestore()
	// installed는 j.Version이 온전히 설치돼 있는지 확인한다.
	installed(ctx context.Context, j Job) error
	// launch는 앱을 켠다. exited는 그 앱이 꺼지면 닫히고, release는 앱을 두고 기다리기만 그만둔다.
	launch(j Job) (exited <-chan struct{}, release func(), err error)
}

func jobFile(root string) string    { return filepath.Join(root, "job.json") }
func resultFile(root string) string { return filepath.Join(root, "result.json") }

func readJSON(path string, v any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

// writeJSON은 중간에 꺼져도 반쯤 쓴 파일이 남지 않게 이름을 바꿔 넣는다.
func writeJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := fmt.Sprintf("%s.%d", path, os.Getpid())
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// helperAlive는 설치가 아직 진행 중인지다. PID가 재사용될 수 있어 오래된 설치는 끝난 것으로 본다.
func (j Job) helperAlive() bool {
	return time.Since(time.UnixMilli(j.CreatedMs)) < time.Hour && alive(j.HelperPID)
}

// ProcessAlive는 PID의 프로세스가 아직 있는지다.
func ProcessAlive(pid int) bool { return alive(pid) }

type helper struct {
	p       platform
	root    string
	stop    func(context.Context) error // 데몬 멈추기. 진행 중인 작업이 있으면 오류
	alive   func(int) bool
	poll    time.Duration
	exit    time.Duration // 앱이 꺼지기를 기다리는 시간
	confirm time.Duration // 새 앱이 화면을 띄우기를 기다리는 시간
	log     *log.Logger
}

// RunHelper는 도우미 프로세스의 본체다. args는 HelperArg 뒤의 인자다.
// job.json 경로가 없으면 Windows가 로그인할 때 켠 것이고, 교체하다 끊긴 설치를 되돌린다.
func RunHelper(ctx context.Context, args []string, stop func(context.Context) error) error {
	path, resume := "", len(args) == 0
	if resume {
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		path = jobFile(filepath.Dir(filepath.Dir(exe)))
	} else {
		path = args[0]
	}
	var j Job
	if err := readJSON(path, &j); err != nil {
		return err
	}
	root := filepath.Dir(path)
	h := helper{p: newPlatform(), root: root, stop: stop, alive: alive, poll: 200 * time.Millisecond, exit: time.Minute, confirm: 2 * time.Minute, log: log.New(os.Stderr, "cera update: ", log.LstdFlags)}
	if f, err := os.OpenFile(filepath.Join(root, "helper.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
		defer f.Close()
		h.log.SetOutput(f)
	}
	if resume {
		if j.Phase != phaseApplying {
			return nil
		}
		// 그 사이에 켠 앱이 끝난 설치로 보고 백업을 지우지 않게, 진행 중임을 먼저 남긴다.
		j.CreatedMs = time.Now().UnixMilli()
		if err := h.save(&j, phaseApplying); err != nil {
			return err
		}
		return h.fail(ctx, j, errors.New("설치가 중간에 끊겼습니다"))
	}
	return h.run(ctx, j)
}

func (h helper) save(j *Job, phase string) error {
	j.Phase, j.HelperPID = phase, os.Getpid()
	return writeJSON(jobFile(h.root), j)
}

func (h helper) run(ctx context.Context, j Job) error {
	h.log.Printf("%s → %s", j.From, j.Version)
	if err := h.save(&j, phaseWaiting); err != nil {
		return err
	}
	for deadline := time.Now().Add(h.exit); h.alive(j.ParentPID); time.Sleep(h.poll) {
		if time.Now().After(deadline) {
			// 앱이 아직 떠 있으므로 새로 켜지 않는다.
			return h.finish(j, errors.New("앱이 종료되지 않아 설치하지 않았습니다"))
		}
	}
	// 앱을 끄는 사이 CLI로 시작한 작업이 있으면 여기서 멈춘다. 확인과 데몬 종료를 바로 이어서 한다.
	if err := h.stop(ctx); err != nil {
		return h.fail(ctx, j, err)
	}
	if err := h.save(&j, phaseApplying); err != nil {
		return h.fail(ctx, j, err)
	}
	if err := h.p.apply(ctx, j); err != nil {
		return h.fail(ctx, j, err)
	}
	if err := h.save(&j, phaseLaunching); err != nil {
		return h.fail(ctx, j, err)
	}
	exited, release, err := h.p.launch(j)
	if err != nil {
		return h.fail(ctx, j, fmt.Errorf("새 버전을 켜지 못했습니다: %w", err))
	}
	defer release()
	timeout := time.After(h.confirm)
	tick := time.NewTicker(h.poll)
	defer tick.Stop()
	for {
		select {
		case <-tick.C:
			if h.confirmed() {
				h.log.Printf("done")
				return nil
			}
		case <-exited:
			if h.confirmed() {
				return nil
			}
			return h.fail(ctx, j, errors.New("새 버전이 켜지자마자 종료됐습니다"))
		case <-timeout:
			// 떠 있지만 느리다. 켜진 앱을 끄고 되돌리지 않는다. 이전 앱은 새 앱이 확인한 뒤 지운다.
			h.log.Printf("not confirmed yet; leaving %s running", j.Version)
			return nil
		}
	}
}

// confirmed는 새 앱이 화면을 띄우고 job.json을 지웠는지다.
func (h helper) confirmed() bool {
	_, err := os.Stat(jobFile(h.root))
	return errors.Is(err, os.ErrNotExist)
}

// fail은 이전 버전을 되돌려 다시 켠다.
func (h helper) fail(ctx context.Context, j Job, cause error) error {
	if j.Phase == phaseLaunching {
		_ = h.stop(ctx) // 새 버전이 띄운 데몬이 있으면 되돌리기 전에 멈춘다
	}
	err := h.p.restore(ctx, j)
	for i := 0; err != nil && i < 4; i++ { // 백신 검사처럼 잠깐 잠긴 파일은 곧 풀린다
		time.Sleep(10 * h.poll)
		err = h.p.restore(ctx, j)
	}
	j.RestoreLater = false
	if err != nil {
		h.log.Printf("restore: %v", err)
		cause = fmt.Errorf("%w. 이전 버전으로 되돌리지 못했습니다: %w", cause, err)
		if later := h.p.restoreLater(j); later != nil {
			h.log.Printf("restore later: %v", later)
		} else {
			j.RestoreLater = true
			cause = fmt.Errorf("%w. 다음 로그인 때 다시 되돌립니다", cause)
		}
	}
	err = h.finish(j, cause)
	_, release, launchErr := h.p.launch(j)
	if launchErr != nil {
		return errors.Join(err, launchErr)
	}
	release()
	return err
}

// finish는 다음에 켠 앱이 읽을 실패 이유를 남긴다. 나중에 되돌릴 것이 있으면 job.json도 남긴다.
func (h helper) finish(j Job, cause error) error {
	h.log.Printf("failed: %v", cause)
	err := writeJSON(resultFile(h.root), Result{From: j.From, Version: j.Version, Error: cause.Error(), AtMs: time.Now().UnixMilli()})
	if j.RestoreLater {
		return errors.Join(cause, err, h.save(&j, phaseApplying))
	}
	return errors.Join(cause, err, os.Remove(jobFile(h.root)))
}

// ---- 이전 파일 보관(Windows) ----

// backupFiles는 dir의 names를 to에 복사한다. 없는 파일은 건너뛴다.
func backupFiles(dir, to string, names []string) error {
	if err := os.MkdirAll(to, 0o700); err != nil {
		return err
	}
	for _, n := range names {
		if err := copyFile(filepath.Join(dir, n), filepath.Join(to, n)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

// restoreFiles는 보관한 것과 달라진 파일만 되돌린다.
func restoreFiles(from, dir string, names []string) error {
	var errs []error
	for _, n := range names {
		old, err := HashFile(filepath.Join(from, n))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			errs = append(errs, err)
			continue
		}
		dst := filepath.Join(dir, n)
		if now, err := HashFile(dst); err == nil && now == old {
			continue
		}
		tmp := dst + ".restore"
		if err := copyFile(filepath.Join(from, n), tmp); err != nil {
			errs = append(errs, err)
			continue
		}
		if err := os.Rename(tmp, dst); err != nil {
			os.Remove(tmp)
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func copyFile(from, to string) error {
	b, err := os.ReadFile(from)
	if err != nil {
		return err
	}
	return os.WriteFile(to, b, 0o755)
}
