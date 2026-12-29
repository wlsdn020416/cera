package update

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const (
	stagePrefix = ".cera-update-"
	appExe      = "cera-app.exe"
	cliExe      = "cera.exe"
	runOnceKey  = `Software\Microsoft\Windows\CurrentVersion\RunOnce`
	runOnceName = "CeraUpdateRestore"
)

var installedFiles = []string{appExe, cliExe, "uninstall.exe"}

type nsis struct{}

func newPlatform() platform { return nsis{} }

func (nsis) target(exe string) (string, error) {
	dir := filepath.Dir(exe)
	for _, n := range []string{cliExe, "uninstall.exe"} {
		if _, err := os.Stat(filepath.Join(dir, n)); err != nil {
			return "", errors.New("설치된 앱이 아닙니다")
		}
	}
	probe, err := os.MkdirTemp(dir, stagePrefix)
	if err != nil {
		return "", errors.New("앱이 있는 폴더에 쓸 수 없습니다")
	}
	return dir, os.Remove(probe)
}

func (nsis) prepare(_ context.Context, j *Job, file string) error {
	j.Installer = file
	return backupFiles(j.App, backupDir(*j), installedFiles)
}

func backupDir(j Job) string { return filepath.Join(j.Work, "backup") }

// helper는 복사본을 쓴다. 실행 중인 파일은 설치파일이 바꿀 수 없다.
func (nsis) helper(j Job, exe string) (string, error) {
	to := filepath.Join(j.Work, "cera-update.exe")
	return to, copyFile(exe, to)
}

func (p nsis) apply(ctx context.Context, j Job) error {
	if err := VerifyFile(j.Installer, j.File); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	// 설치 도중 컴퓨터가 꺼지면 다음 로그인 때 이전 버전으로 되돌린다.
	_ = p.restoreLater(j)
	cmd := exec.CommandContext(ctx, j.Installer)
	// /D는 맨 끝에 따옴표 없이 와야 한다(NSIS 규칙).
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: `"` + j.Installer + `" /S /D=` + j.App}
	if err := cmd.Run(); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() == 2 {
			return errors.New("Cera가 아직 실행 중입니다. 창을 모두 닫고 다시 설치하세요")
		}
		return fmt.Errorf("설치파일 실행 실패: %w", err)
	}
	if err := p.installed(ctx, j); err != nil {
		return err
	}
	p.cancelRestore()
	return nil
}

func (nsis) installed(ctx context.Context, j Job) error {
	if _, err := os.Stat(filepath.Join(j.App, appExe)); err != nil {
		return err
	}
	cli := exec.CommandContext(ctx, filepath.Join(j.App, cliExe), "version")
	cli.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	out, err := cli.Output()
	if err != nil {
		return fmt.Errorf("설치된 버전을 확인하지 못했습니다: %w", err)
	}
	if got := strings.TrimSpace(string(out)); got != "cera "+j.Version {
		return fmt.Errorf("설치된 버전(%s)이 %s와 다릅니다", got, j.Version)
	}
	return nil
}

func (p nsis) restore(_ context.Context, j Job) error {
	if err := restoreFiles(backupDir(j), j.App, installedFiles); err != nil {
		return err
	}
	p.cancelRestore()
	return nil
}

func (nsis) launch(j Job) (<-chan struct{}, func(), error) {
	cmd := exec.Command(filepath.Join(j.App, appExe))
	cmd.Dir = j.App
	if err := cmd.Start(); err != nil {
		return nil, nil, err
	}
	exited := make(chan struct{})
	go func() { _ = cmd.Wait(); close(exited) }()
	return exited, func() {}, nil
}

// restoreLater는 RunOnce에 등록한다. Windows는 등록을 지운 뒤 도우미를 켜므로 또 실패하면 다시 불러야 한다.
func (nsis) restoreLater(j Job) error {
	helper := filepath.Join(j.Work, "cera-update.exe")
	line := `"` + helper + `" ` + HelperArg
	if len(line) > 260 { // RunOnce가 받는 길이
		return errors.New("도우미 경로가 너무 깁니다")
	}
	k, _, err := registry.CreateKey(registry.CURRENT_USER, runOnceKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	return k.SetStringValue(runOnceName, line)
}

func (nsis) cancelRestore() {
	if k, err := registry.OpenKey(registry.CURRENT_USER, runOnceKey, registry.SET_VALUE); err == nil {
		_ = k.DeleteValue(runOnceName)
		k.Close()
	}
}

func alive(pid int) bool {
	h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)
	s, err := windows.WaitForSingleObject(h, 0)
	return err == nil && s == uint32(windows.WAIT_TIMEOUT)
}

func detached(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.DETACHED_PROCESS | windows.CREATE_NEW_PROCESS_GROUP}
}
