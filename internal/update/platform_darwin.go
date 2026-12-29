package update

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

const stagePrefix = ".cera-update-"

type macApp struct{}

func newPlatform() platform { return macApp{} }

func (macApp) target(exe string) (string, error) {
	real, err := filepath.EvalSymlinks(exe)
	if err != nil {
		return "", err
	}
	app := filepath.Dir(filepath.Dir(filepath.Dir(real)))
	if filepath.Ext(app) != ".app" || filepath.Base(filepath.Dir(real)) != "MacOS" {
		return "", errors.New("설치된 앱이 아닙니다")
	}
	if strings.Contains(app, "/AppTranslocation/") {
		return "", errors.New("Cera를 Applications로 옮긴 뒤 다시 켜세요")
	}
	var fs unix.Statfs_t
	if err := unix.Statfs(app, &fs); err != nil {
		return "", err
	}
	if fs.Flags&unix.MNT_RDONLY != 0 {
		return "", errors.New("Cera를 Applications로 옮긴 뒤 다시 켜세요")
	}
	if unix.Access(app, unix.W_OK) != nil || unix.Access(filepath.Dir(app), unix.W_OK) != nil {
		return "", errors.New("앱이 있는 폴더에 쓸 수 없습니다")
	}
	return app, nil
}

// prepare는 dmg의 앱을 기존 앱 옆(같은 디스크)에 복사하고 확인한다.
func (macApp) prepare(ctx context.Context, j *Job, file string) (err error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	mount := filepath.Join(j.Work, "mount")
	if err := os.Mkdir(mount, 0o700); err != nil {
		return err
	}
	// 마운트 도중 취소돼도 붙어 있을 수 있으므로 성공과 실패 모두에서 떼어 낸다.
	defer func() {
		if e := detach(context.WithoutCancel(ctx), mount); e != nil && err == nil {
			err = e
		}
	}()
	if err := command(ctx, "/usr/bin/hdiutil", "attach", "-quiet", "-nobrowse", "-readonly", "-noautoopen", "-mountpoint", mount, file); err != nil {
		return fmt.Errorf("설치파일을 열지 못했습니다: %w", err)
	}
	src := filepath.Join(mount, "Cera.app")
	if fi, err := os.Lstat(src); err != nil || !fi.IsDir() {
		return errors.New("설치파일에 Cera.app이 없습니다")
	}
	stage, err := os.MkdirTemp(filepath.Dir(j.App), stagePrefix)
	if err != nil {
		return fmt.Errorf("앱이 있는 폴더에 쓸 수 없습니다: %w", err)
	}
	j.Staged = filepath.Join(stage, filepath.Base(j.App))
	if err := command(ctx, "/usr/bin/ditto", src, j.Staged); err != nil {
		return err
	}
	return checkBundle(ctx, *j)
}

func detach(ctx context.Context, mount string) error {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	var inner, outer unix.Stat_t
	if unix.Stat(mount, &inner) == nil && unix.Stat(filepath.Dir(mount), &outer) == nil && inner.Dev == outer.Dev {
		return nil // 마운트되지 않았다
	}
	if command(ctx, "/usr/bin/hdiutil", "detach", "-quiet", mount) == nil {
		return nil
	}
	return command(ctx, "/usr/bin/hdiutil", "detach", "-quiet", "-force", mount)
}

// checkBundle은 준비한 앱의 서명 상태, 버전, 앱 ID를 확인한다.
func checkBundle(ctx context.Context, j Job) error {
	if err := command(ctx, "/usr/bin/codesign", "--verify", "--deep", "--strict", j.Staged); err != nil {
		return fmt.Errorf("새 앱의 서명이 손상됐습니다: %w", err)
	}
	if v := plist(ctx, j.Staged, "CFBundleShortVersionString"); v != j.Version {
		return fmt.Errorf("새 앱의 버전(%s)이 %s와 다릅니다", v, j.Version)
	}
	if id := plist(ctx, j.Staged, "CFBundleIdentifier"); id == "" || id != plist(ctx, j.App, "CFBundleIdentifier") {
		return fmt.Errorf("설치파일이 다른 앱입니다: %s", id)
	}
	return nil
}

func plist(ctx context.Context, app, key string) string {
	out, err := exec.CommandContext(ctx, "/usr/bin/plutil", "-extract", key, "raw", "-o", "-", filepath.Join(app, "Contents", "Info.plist")).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// helper는 지금 앱을 그대로 쓴다. 이름이 바뀌어도 실행 중인 파일은 유지된다.
func (macApp) helper(_ Job, exe string) (string, error) { return exe, nil }

// apply는 두 앱을 한 번에 맞바꾼다. 어느 순간에 꺼져도 앱 위치에는 온전한 앱이 있다.
func (macApp) apply(ctx context.Context, j Job) error {
	if others, err := runningFrom(ctx, j.App); err != nil {
		return err
	} else if others {
		return errors.New("다른 Cera 창이 열려 있습니다. 모두 닫고 다시 설치하세요")
	}
	if err := checkBundle(ctx, j); err != nil {
		return err
	}
	if err := unix.RenamexNp(j.Staged, j.App, unix.RENAME_SWAP); err != nil {
		return fmt.Errorf("앱을 교체하지 못했습니다: %w", err)
	}
	return nil
}

// runningFrom은 이 도우미 말고 app에서 켠 화면이 있는지 본다.
func runningFrom(ctx context.Context, app string) (bool, error) {
	out, err := exec.CommandContext(ctx, "/bin/ps", "-axwwo", "pid=,comm=").Output()
	if err != nil {
		return false, err
	}
	return listsApp(string(out), filepath.Join(app, "Contents", "MacOS", "cera-app"), os.Getpid()), nil
}

func listsApp(ps, exe string, self int) bool {
	for line := range strings.Lines(ps) {
		pid, comm, _ := strings.Cut(strings.TrimSpace(line), " ")
		if n, err := strconv.Atoi(pid); err == nil && n != self && strings.TrimSpace(comm) == exe {
			return true
		}
	}
	return false
}

func (macApp) restore(ctx context.Context, j Job) error {
	if j.Staged == "" || plist(ctx, j.App, "CFBundleShortVersionString") == j.From {
		return nil // 바꾸기 전이거나 이미 되돌렸다
	}
	return unix.RenamexNp(j.Staged, j.App, unix.RENAME_SWAP)
}

// macOS는 두 앱을 한 번에 맞바꿔 파일이 섞이지 않으므로 나중에 되돌릴 일이 없다.
func (macApp) restoreLater(Job) error {
	return errors.New("로그인할 때 되돌리기는 지원하지 않습니다")
}
func (macApp) cancelRestore() {}

func (macApp) installed(ctx context.Context, j Job) error {
	if v := plist(ctx, j.App, "CFBundleShortVersionString"); v != j.Version {
		return fmt.Errorf("설치된 버전(%s)이 %s와 다릅니다", v, j.Version)
	}
	return nil
}

func (macApp) launch(j Job) (<-chan struct{}, func(), error) {
	// -W: 앱이 꺼질 때까지 open이 기다린다. open을 끝내도 앱은 그대로다.
	cmd := exec.Command("/usr/bin/open", "-n", "-W", j.App)
	if err := cmd.Start(); err != nil {
		return nil, nil, err
	}
	exited := make(chan struct{})
	go func() { _ = cmd.Wait(); close(exited) }()
	return exited, func() {
		select {
		case <-exited:
		case <-time.After(5 * time.Second): // 켜 달라는 요청이 전달될 시간을 준다
			_ = cmd.Process.Kill()
		}
	}, nil
}

func command(ctx context.Context, name string, args ...string) error {
	out, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s: %w %s", filepath.Base(name), err, strings.TrimSpace(string(out)))
	}
	return nil
}
