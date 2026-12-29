package main

import (
	"context"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/wlsdn020416/cera/internal/api"
	"github.com/wlsdn020416/cera/internal/claudeinv"
	"github.com/wlsdn020416/cera/internal/daemon"
	"github.com/wlsdn020416/cera/internal/quota"
)

// cmdStatusLine은 Claude 작업자의 statusLine이다. 데몬이 없어도 띄우지 않고, 원래 statusLine의 출력과 종료 코드를 그대로 돌려준다.
func cmdStatusLine(args []string, in io.Reader, out, errOut io.Writer) int {
	// Claude는 새 갱신이 오면 실행 중인 명령을 취소한다. 원래 명령도 함께 끝낸다.
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	return quota.StatusLineRun{
		Args: args, In: in, Out: out, Err: errOut,
		ClaudeHome: claudeinv.Home(),
		Dir:        filepath.Join(daemon.DefaultHome(), "statusline"),
		Send: func(ctx context.Context, usage []quota.Usage) error {
			c, err := api.Dial(ctx, api.DefaultPath())
			if err != nil {
				return err
			}
			defer c.Close()
			return c.Call(ctx, "quota.claude", map[string]any{"usage": usage}, nil)
		},
	}.Run(ctx)
}
