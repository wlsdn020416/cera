package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/wlsdn020416/cera/internal/api"
	"github.com/wlsdn020416/cera/internal/daemon"
	"github.com/wlsdn020416/cera/internal/engine"
	"github.com/wlsdn020416/cera/internal/store"
)

// 실행·작업 명령. 모두 데몬 API를 부른다(설계 12장).

func needProject() (string, error) {
	p := findProject()
	if p == "" {
		return "", errors.New("cera 프로젝트 폴더가 아닙니다 (먼저 cera init)")
	}
	return p, nil
}

func call(timeout time.Duration, method string, params map[string]any, out any) error {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	c, err := connect(ctx)
	if err != nil {
		return err
	}
	defer c.Close()
	return c.Call(ctx, method, params, out)
}

func newKey() string {
	var b [12]byte
	_, _ = rand.Read(b[:])
	return fmt.Sprintf("%x", b)
}

// parseID는 첫 인자를 번호로 읽고 나머지(플래그)를 돌려준다.
func parseID(args []string, what string) (int64, []string, error) {
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		return 0, nil, fmt.Errorf("%s 번호가 필요합니다", what)
	}
	id, err := strconv.ParseInt(strings.TrimPrefix(args[0], "#"), 10, 64)
	if err != nil {
		return 0, nil, fmt.Errorf("%s 번호가 아닙니다: %s", what, args[0])
	}
	return id, args[1:], nil
}

func printRun(v daemon.RunView) {
	fmt.Printf("실행 #%d [%s] %s\n", v.ID, v.State, v.Title)
	if v.Summary != "" {
		fmt.Println("  " + v.Summary)
	}
	if v.Branch != "" {
		fmt.Printf("  실행 브랜치: %s\n", v.Branch)
	}
	if v.TargetBranch != "" {
		fmt.Printf("  합칠 브랜치: %s\n", v.TargetBranch)
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
	fmt.Fprintln(w, "  작업\t상태\t에이전트\t크기·모델\t의존\t제목\t안내")
	for _, t := range v.Tasks {
		deps := []string{}
		for _, d := range t.DependsOn {
			deps = append(deps, fmt.Sprintf("#%d", d))
		}
		size := t.Model
		if size == "" {
			size = t.Size
		}
		fmt.Fprintf(w, "  #%d\t%s\t%s\t%s\t%s\t%s\t%s\n", t.ID, t.State, t.Agent, dash(size), dash(strings.Join(deps, ",")), t.Title, dash(t.Note))
	}
	w.Flush()
}

func cmdPlan(args []string) error {
	fs := flag.NewFlagSet("plan", flag.ContinueOnError)
	yes := fs.Bool("yes", false, "확인 없이 바로 실행")
	if err := fs.Parse(args); err != nil {
		return err
	}
	goal := strings.TrimSpace(strings.Join(fs.Args(), " "))
	if goal == "" {
		return errors.New(`목표가 필요합니다: cera plan "로그인 화면에 비밀번호 보기 버튼"`)
	}
	project, err := needProject()
	if err != nil {
		return err
	}
	fmt.Println("계획 작성 중… (수십 초 소요)")
	var v daemon.RunView
	if err := call(10*time.Minute, "plan.create", map[string]any{"project": project, "goal": goal, "key": newKey()}, &v); err != nil {
		return err
	}
	printRun(v)
	for _, t := range v.Tasks {
		fmt.Printf("  지시 파일 #%d: %s\n", t.ID, t.SpecPath)
	}
	if !*yes {
		fmt.Printf("\n지시 파일을 먼저 수정할 수 있습니다. 지금 실행할까요? [y/N] ")
		line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		if a := strings.ToLower(strings.TrimSpace(line)); a != "y" && a != "yes" && a != "ㅛ" {
			fmt.Printf("실행하지 않았습니다. 나중에: cera run %d\n", v.ID)
			return nil
		}
	}
	return runOp("run.start", v.ID, project, nil)
}

func runOp(method string, id int64, project string, branch *engine.BranchChoice) error {
	var v daemon.RunView
	params := map[string]any{"project": project, "run": id}
	if branch != nil {
		params["branch"] = branch
	}
	if err := call(time.Minute, method, params, &v); err != nil {
		return err
	}
	printRun(v)
	return nil
}

func cmdRun(args []string, method string) error {
	project, err := needProject()
	if err != nil {
		return err
	}
	if len(args) == 0 {
		var runs []daemon.RunView
		if err := call(time.Minute, "run.list", map[string]any{"project": project}, &runs); err != nil {
			return err
		}
		for _, r := range runs {
			if (method == "run.start" && (r.State == "draft" || r.State == "queued" || r.State == "paused")) || (method == "run.stop" && r.State == "running") {
				return runOp(method, r.ID, project, nil)
			}
		}
		return errors.New("대상 실행이 없습니다 (cera runs로 확인)")
	}
	id, rest, err := parseID(args, "실행")
	if err != nil {
		return err
	}
	var branch *engine.BranchChoice
	if method == "run.start" {
		if branch, err = parseBranch(rest); err != nil {
			return err
		}
	}
	return runOp(method, id, project, branch)
}

// parseBranch는 cera run의 브랜치 옵션을 읽는다. 없으면 nil(지금 체크아웃된 브랜치).
func parseBranch(args []string) (*engine.BranchChoice, error) {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	existing := fs.String("branch", "", "결과를 합칠 기존 브랜치")
	created := fs.String("new-branch", "", "새로 만들어 결과를 합칠 브랜치")
	if err := fs.Parse(args); err != nil {
		return nil, err
	}
	if fs.NArg() > 0 {
		return nil, fmt.Errorf("알 수 없는 인자: %s", fs.Arg(0))
	}
	var out []*engine.BranchChoice
	fs.Visit(func(f *flag.Flag) { // 빈 값을 준 것도 고른 것으로 보고 데몬이 거절하게 한다
		if f.Name == "branch" {
			out = append(out, &engine.BranchChoice{Mode: engine.BranchExisting, Name: *existing})
		} else {
			out = append(out, &engine.BranchChoice{Mode: engine.BranchNew, Name: *created})
		}
	})
	switch len(out) {
	case 0:
		return nil, nil
	case 1:
		return out[0], nil
	}
	return nil, errors.New("--branch와 --new-branch는 함께 쓸 수 없습니다")
}

func cmdRuns(args []string) error {
	project, err := needProject()
	if err != nil {
		return err
	}
	var runs []daemon.RunView
	if err := call(time.Minute, "run.list", map[string]any{"project": project}, &runs); err != nil {
		return err
	}
	if len(args) > 0 && args[0] == "--json" {
		return json.NewEncoder(os.Stdout).Encode(runs)
	}
	if len(runs) == 0 {
		fmt.Println(`실행이 없습니다. cera plan "<목표>" 로 시작하세요.`)
	}
	for i, r := range runs {
		if i > 0 {
			fmt.Println()
		}
		printRun(r)
	}
	return nil
}

// cmdReport는 작업자가 부른다(설계 6.3). 거절되면 고칠 방법을 출력하고 종료 코드 2.
func cmdReport(args []string) error {
	id, rest, err := parseID(args, "작업")
	if err != nil {
		return fmt.Errorf(`%v. 예: cera report 7 --status done --summary "한 줄 요약"`, err)
	}
	fs := flag.NewFlagSet("report", flag.ContinueOnError)
	status := fs.String("status", "", "done | blocked | failed")
	summary := fs.String("summary", "", "한 줄 요약(200자 이하)")
	file := fs.String("file", "", "자세한 보고 마크다운 파일")
	commit := fs.String("commit", "", "커밋 SHA(비면 작업 브랜치의 마지막 커밋)")
	attempt := fs.Int("attempt", -1, "시도 번호(비면 현재 시도)")
	if err := fs.Parse(rest); err != nil {
		return err
	}
	project, err := needProject()
	if err != nil {
		return err
	}
	params := map[string]any{"project": project, "task": id, "status": *status, "summary": *summary, "file": absPath(*file), "commit": *commit}
	if *attempt >= 0 {
		params["attempt"] = *attempt
	}
	var r engine.ReportResult
	if err := call(time.Minute, "report.submit", params, &r); err != nil {
		return err
	}
	fmt.Println(r.Message)
	if len(r.OutScope) > 0 {
		fmt.Println("범위 밖 변경(리뷰 때 확인됩니다):", strings.Join(r.OutScope, ", "))
	}
	if !r.Accepted {
		os.Exit(2)
	}
	return nil
}

func absPath(p string) string {
	if p == "" {
		return ""
	}
	if a, err := absFile(p); err == nil {
		return a
	}
	return p
}

func cmdSend(args []string) error {
	id, rest, err := parseID(args, "작업")
	if err != nil {
		return err
	}
	text := strings.TrimSpace(strings.Join(rest, " "))
	if text == "" {
		return errors.New(`보낼 글이 필요합니다: cera send 7 "테스트도 추가해 주세요"`)
	}
	project, err := needProject()
	if err != nil {
		return err
	}
	var r engine.SendResult
	if err := call(time.Minute, "task.send", map[string]any{"project": project, "task": id, "text": text, "key": newKey()}, &r); err != nil {
		if api.IsKind(err, "blocked") {
			return errors.New("답변 대기 중입니다. 터미널에서 먼저 답하세요")
		}
		return err
	}
	fmt.Println(map[string]string{"started": "보냄(작업 시작)", "pasted": "입력함(시작 확인 안 됨)", "duplicate": "이미 보냄", "unknown": "보냈는지 알 수 없음(터미널 확인)"}[r.Delivered])
	return nil
}

func cmdDecide(args []string, approve bool) error {
	id, rest, err := parseID(args, "작업")
	if err != nil {
		return err
	}
	fs := flag.NewFlagSet("decide", flag.ContinueOnError)
	comment := fs.String("comment", "", "의견(반려 때 작업자에게 전달)")
	if err := fs.Parse(rest); err != nil {
		return err
	}
	if *comment == "" && len(fs.Args()) > 0 {
		*comment = strings.Join(fs.Args(), " ")
	}
	if !approve && strings.TrimSpace(*comment) == "" {
		return errors.New(`반려 의견이 필요합니다: cera reject 7 --comment "무엇을 고칠지"`)
	}
	project, err := needProject()
	if err != nil {
		return err
	}
	decision := "reject"
	if approve {
		decision = "approve"
	}
	var t store.TaskRow
	if err := call(time.Minute, "task.decide", map[string]any{"project": project, "task": id, "decision": decision, "comment": *comment, "key": newKey()}, &t); err != nil {
		return err
	}
	fmt.Printf("작업 #%d: %s\n", t.ID, t.State)
	return nil
}

func cmdTask(args []string) error {
	id, rest, err := parseID(args, "작업")
	if err != nil {
		return err
	}
	project, err := needProject()
	if err != nil {
		return err
	}
	if len(rest) > 0 && rest[0] == "diff" {
		var d engine.TaskDiff
		if err := call(time.Minute, "task.diff", map[string]any{"project": project, "task": id}, &d); err != nil {
			return err
		}
		fmt.Println(d.Stat)
		fmt.Println(d.Diff)
		if d.Truncated {
			fmt.Println("…(잘림)")
		}
		return nil
	}
	var d engine.TaskDetail
	if err := call(time.Minute, "task.get", map[string]any{"project": project, "task": id}, &d); err != nil {
		return err
	}
	t := d.Task
	fmt.Printf("작업 #%d [%s] %s (시도 %d, %s)\n", t.ID, t.State, t.Title, t.Attempt, t.Agent)
	if t.Note != "" {
		fmt.Println("안내:", t.Note)
	}
	fmt.Printf("지시: %s\n브랜치: %s\nworktree: %s\n터미널: %s\n", t.SpecPath, dash(t.Branch), dash(t.Worktree), dash(t.Terminal))
	for _, r := range d.Reports {
		fmt.Printf("보고(시도 %d) %s: %s\n", r.Attempt, r.Status, r.Summary)
	}
	for _, e := range d.Events {
		fmt.Printf("  %s %s %s\n", time.UnixMilli(e.Ms).Format("15:04:05"), e.Type, string(e.Data))
	}
	return nil
}

// cmdRetry: cera retry <작업>. 실패한 작업을 다음 시도로 다시 배정한다.
func cmdRetry(args []string) error {
	id, _, err := parseID(args, "작업")
	if err != nil {
		return err
	}
	project, err := needProject()
	if err != nil {
		return err
	}
	var t store.TaskRow
	if err := call(time.Minute, "task.retry", map[string]any{"project": project, "task": id, "key": newKey()}, &t); err != nil {
		return err
	}
	fmt.Printf("작업 #%d: %s (시도 %d)\n", t.ID, t.State, t.Attempt)
	return nil
}
