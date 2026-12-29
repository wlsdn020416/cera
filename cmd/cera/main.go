// cera: 데몬과 CLI를 함께 담은 단일 실행 파일.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/wlsdn020416/cera/internal/api"
	"github.com/wlsdn020416/cera/internal/daemon"
	"github.com/wlsdn020416/cera/internal/envsetup"
)

var version = "0.0.0-dev"

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	cmd, args := os.Args[1], os.Args[2:]
	var err error
	switch cmd {
	case "version", "--version", "-v":
		fmt.Println("cera", version)
	case "help", "--help", "-h":
		usage()
	case "daemon":
		err = cmdDaemon(args)
	case "init":
		err = cmdInit(args)
	case "status":
		err = cmdStatus(args)
	case "plan":
		err = cmdPlan(args)
	case "run":
		err = cmdRun(args, "run.start")
	case "remove":
		err = cmdRemove(args)
	case "land":
		err = cmdLand(args)
	case "sync":
		err = cmdSync(args)
	case "stop":
		err = cmdRun(args, "run.stop")
	case "cost":
		err = cmdCost(args)
	case "runs":
		err = cmdRuns(args)
	case "task":
		err = cmdTask(args)
	case "report":
		err = cmdReport(args)
	case "statusline": // Claude 작업자가 부르는 내부 명령(--settings의 statusLine)
		os.Exit(cmdStatusLine(args, os.Stdin, os.Stdout, os.Stderr))
	case "send":
		err = cmdSend(args)
	case "approve":
		err = cmdDecide(args, true)
	case "reject":
		err = cmdDecide(args, false)
	case "retry":
		err = cmdRetry(args)
	default:
		err = fmt.Errorf("알 수 없는 명령: %s (cera help)", cmd)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "cera:", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Println(`사용법: cera <명령>

  daemon                  데몬 실행(기본은 자동 시작)
  daemon status|stop      데몬 상태 확인·중지
  init [<폴더>]           프로젝트 등록(.cera/ 생성, .gitignore에 추가)
  status [--all] [--json] 작업·터미널 상태(--all: 모든 hc 터미널)
  plan "<목표>" [--yes]   계획 확인 후 실행(--yes: 확인 생략)
  run [<실행>]            실행 시작·재개
  run <실행> --branch <기존 브랜치> | --new-branch <새 이름>
                          합칠 브랜치를 골라 실행 시작
  stop [<실행>]           새 작업 배정 중지(진행 중인 작업은 계속)
  remove [<폴더>]         프로젝트 등록 해제(폴더와 .cera 기록 유지)
  land [<실행>] [--yes] [--keep]  합칠 브랜치에 병합(--keep: worktree·브랜치 유지)
  sync <실행> [--agent claude|codex|none] [--abort]  합칠 브랜치의 변경 사항 가져오기
  runs [--json]           실행과 작업 목록
  cost [실행] [--json]    작업·판단 토큰 사용량
  task <작업> [diff]      작업 상세, 변경 내용
  send <작업> "<글>"      프롬프트 전송
  approve <작업>          승인(실행 브랜치에 병합)
  reject <작업> --comment "<의견>"  반려 및 의견 전달
  retry <작업>            실패한 작업 재배정
  report <작업> --status done|blocked|failed --summary "<한 줄>" [--file 보고.md]
                          작업 결과 보고
  version                 버전`)
}

// ---- daemon ----

func cmdDaemon(args []string) error {
	if len(args) > 0 {
		if args[0] != "status" && args[0] != "stop" {
			return fmt.Errorf("daemon %s: 알 수 없는 하위 명령", args[0])
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		c, err := api.Dial(ctx, api.DefaultPath())
		if errors.Is(err, api.ErrNotRunning) {
			fmt.Println("데몬이 돌고 있지 않습니다.")
			return nil
		}
		if err != nil {
			return err
		}
		defer c.Close()
		if args[0] == "stop" {
			if err := stopDaemon(ctx, c); err != nil {
				return err
			}
			fmt.Println("데몬을 멈췄습니다.")
			return nil
		}
		var st daemon.Status
		if err := c.Call(ctx, "daemon.status", nil, &st); err != nil {
			return err
		}
		fmt.Printf("데몬 %s (pid %d), %s부터\n", st.Version, st.PID, time.UnixMilli(st.StartedMs).Format("01-02 15:04:05"))
		fmt.Printf("hc: %s\n", hcLine(st.HC))
		fmt.Printf("프로젝트 %d개, hc 터미널 %d개\n", len(st.Projects), st.Terminals)
		for _, p := range st.Projects {
			fmt.Println("  -", p)
		}
		return nil
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	envsetup.FixPath()
	d := daemon.New(daemon.Config{Version: version})
	err := d.Run(ctx)
	if errors.Is(err, daemon.ErrRunning) {
		fmt.Println("데몬이 이미 돌고 있습니다.")
		return nil
	}
	return err
}

func stopDaemon(ctx context.Context, c *api.Client) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := c.Call(ctx, "daemon.stop", nil, nil); err != nil {
		return err
	}
	select {
	case <-c.Done():
		return nil
	case <-ctx.Done():
		return fmt.Errorf("5초 안에 데몬 연결이 종료되지 않았습니다: %w", ctx.Err())
	}
}

func hcLine(h daemon.HCStatus) string {
	if h.Connected {
		return "연결됨 (herdr-core " + h.Version + ")"
	}
	if h.Error != "" {
		return "연결 안 됨: " + h.Error
	}
	return "연결 중"
}

// connect는 데몬에 연결한다. 없으면 이 실행 파일로 데몬을 띄운다.
func connect(ctx context.Context) (*api.Client, error) {
	exe, _ := os.Executable()
	return api.Connect(ctx, exe, daemon.DefaultHome())
}

// ---- init ----

func cmdInit(args []string) error {
	dir := "."
	if len(args) > 0 {
		dir = args[0]
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	c, err := connect(ctx)
	if err != nil {
		return err
	}
	defer c.Close()
	abs, _ := filepath.Abs(dir)
	var out struct{ Project string }
	if err := c.Call(ctx, "project.open", map[string]any{"path": abs, "init": true}, &out); err != nil {
		return err
	}
	fmt.Println("프로젝트를 등록했습니다:", out.Project)
	return nil
}

func cmdRemove(args []string) error {
	dir := "."
	if len(args) > 0 {
		dir = args[0]
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	c, err := connect(ctx)
	if err != nil {
		return err
	}
	defer c.Close()
	abs, _ := filepath.Abs(dir)
	var out struct{ Removed string }
	if err := c.Call(ctx, "project.remove", map[string]any{"path": abs}, &out); err != nil {
		return err
	}
	fmt.Println("목록에서 뺐습니다(폴더와 .cera 기록은 그대로):", out.Removed)
	return nil
}

// ---- status ----

func cmdStatus(args []string) error {
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
	all := fs.Bool("all", false, "Cera가 띄우지 않은 hc 터미널도 보여 준다")
	asJSON := fs.Bool("json", false, "JSON으로 출력")
	if err := fs.Parse(args); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	c, err := connect(ctx)
	if err != nil {
		return err
	}
	defer c.Close()

	project := findProject()
	var st daemon.State
	if err := c.Call(ctx, "state.get", map[string]any{"project": project, "all": *all}, &st); err != nil {
		return err
	}
	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(st)
	}
	if st.Project != "" {
		fmt.Println("프로젝트:", st.Project)
	} else {
		fmt.Println("프로젝트: 없음 (이 폴더에서 cera init)")
	}
	fmt.Println("hc:", hcLine(st.HC))
	fmt.Println()
	if len(st.Tasks) == 0 {
		fmt.Println("작업: 없음")
	} else {
		w := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
		fmt.Fprintln(w, "작업\t상태\t에이전트\t터미널\t제목")
		for _, t := range st.Tasks {
			fmt.Fprintf(w, "#%d\t%s\t%s\t%s\t%s\n", t.ID, t.State, t.Agent, dash(t.Terminal), t.Title)
		}
		w.Flush()
	}
	fmt.Println()
	if len(st.Workers) == 0 {
		if *all {
			fmt.Println("작업자: 없음")
		} else {
			fmt.Println("작업자: 없음 (--all: 다른 hc 터미널까지)")
		}
		return nil
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
	fmt.Fprintln(w, "터미널\t이름\t에이전트\t상태\t차례\t위치")
	for _, x := range st.Workers {
		status := dash(x.Status)
		if x.Kind != "" {
			status += "(" + x.Kind + ")"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%d\t%s\n", x.Address, dash(x.Name), dash(x.Agent), status, x.Turn, dash(x.Where))
	}
	return w.Flush()
}

// findProject는 현재 폴더부터 위로 .cera가 있는 폴더를 찾는다. 홈 폴더는 프로젝트로 보지 않는다.
func findProject() string {
	dir, err := os.Getwd()
	if err != nil {
		return ""
	}
	home, _ := os.UserHomeDir()
	for {
		if home != "" && (dir == home || runtime.GOOS == "windows" && strings.EqualFold(dir, home)) {
			return ""
		}
		if fi, err := os.Stat(filepath.Join(dir, ".cera")); err == nil && fi.IsDir() {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

func dash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "-"
	}
	return s
}

func absFile(p string) (string, error) { return filepath.Abs(p) }
