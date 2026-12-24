// cera: 데몬과 CLI를 함께 담은 단일 실행 파일.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/wlsdn020416/cera/internal/api"
	"github.com/wlsdn020416/cera/internal/daemon"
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
	default:
		err = fmt.Errorf("아직 없는 명령입니다: %s (cera help)", cmd)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "cera:", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Println(`사용법: cera <명령>

명령:
  daemon                  데몬을 앞에서 띄운다(보통은 다른 명령이 자동으로 띄운다)
  daemon status|stop      데몬 상태, 멈추기
  init [<폴더>]           프로젝트 등록(.cera/ 만들기, .gitignore에 추가)
  status [--all] [--json] 작업과 작업자 상태(--all: Cera가 띄우지 않은 hc 터미널도)
  version                 버전

구현 예정: plan, run, stop, report, send, approve, reject, cost`)
}

// ---- daemon ----

func cmdDaemon(args []string) error {
	if len(args) > 0 {
		switch args[0] {
		case "status":
			c, err := api.Dial(context.Background(), api.DefaultPath())
			if err != nil {
				fmt.Println("데몬이 돌고 있지 않습니다.")
				return nil
			}
			defer c.Close()
			var st daemon.Status
			if err := c.Call(context.Background(), "daemon.status", nil, &st); err != nil {
				return err
			}
			fmt.Printf("데몬 %s (pid %d), %s부터\n", st.Version, st.PID, time.UnixMilli(st.StartedMs).Format("01-02 15:04:05"))
			fmt.Printf("hc: %s\n", hcLine(st.HC))
			fmt.Printf("프로젝트 %d개, hc 터미널 %d개\n", len(st.Projects), st.Terminals)
			for _, p := range st.Projects {
				fmt.Println("  -", p)
			}
			return nil
		case "stop":
			c, err := api.Dial(context.Background(), api.DefaultPath())
			if err != nil {
				fmt.Println("데몬이 돌고 있지 않습니다.")
				return nil
			}
			defer c.Close()
			if err := c.Call(context.Background(), "daemon.stop", nil, nil); err != nil {
				return err
			}
			fmt.Println("데몬을 멈췄습니다.")
			return nil
		default:
			return fmt.Errorf("daemon %s: 알 수 없는 하위 명령", args[0])
		}
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	d := daemon.New(daemon.Config{Version: version})
	err := d.Run(ctx)
	if errors.Is(err, daemon.ErrRunning) {
		fmt.Println("데몬이 이미 돌고 있습니다.")
		return nil
	}
	return err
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

// connect는 데몬에 연결한다. 없으면 분리된 프로세스로 띄우고 준비될 때까지 기다린다.
func connect(ctx context.Context) (*api.Client, error) {
	path := api.DefaultPath()
	if c, err := api.Dial(ctx, path); err == nil {
		return c, nil
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	logDir := daemon.DefaultHome()
	_ = os.MkdirAll(logDir, 0o755)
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
		return nil, fmt.Errorf("데몬을 띄우지 못했습니다: %w", err)
	}
	_ = cmd.Process.Release()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		time.Sleep(150 * time.Millisecond)
		if c, err := api.Dial(ctx, path); err == nil {
			return c, nil
		}
	}
	return nil, fmt.Errorf("데몬이 10초 안에 준비되지 않았습니다 (로그: %s)", logPath)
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
		if home != "" && strings.EqualFold(dir, home) {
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
