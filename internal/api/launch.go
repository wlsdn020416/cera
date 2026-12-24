package api

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

var ErrNotRunning = errors.New("cera daemon is not running")

// Connect는 데몬에 연결한다. 없으면 exe(cera 실행 파일)로 `cera daemon`을 분리된 프로세스로 띄우고
// 준비될 때까지 최대 10초 기다린다. 데몬 출력은 logDir/daemon.log에 붙인다. CLI와 앱이 같이 쓴다.
func Connect(ctx context.Context, exe, logDir string) (*Client, error) {
	path := DefaultPath()
	if c, err := Dial(ctx, path); !errors.Is(err, ErrNotRunning) {
		return c, err
	}
	if exe == "" {
		return nil, fmt.Errorf("cera daemon is not running and no cera executable was found")
	}
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		return nil, err
	}
	logPath := filepath.Join(logDir, "daemon.log")
	logf, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(exe, "daemon")
	cmd.Stdout, cmd.Stderr = logf, logf
	detach(cmd)
	err = cmd.Start()
	logf.Close()
	if err != nil {
		return nil, fmt.Errorf("start cera daemon: %w", err)
	}
	_ = cmd.Process.Release()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(150 * time.Millisecond):
		}
		if c, err := Dial(ctx, path); !errors.Is(err, ErrNotRunning) {
			return c, err
		}
	}
	return nil, fmt.Errorf("cera daemon did not start within 10s (log: %s)", logPath)
}
