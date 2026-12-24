package main

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/mattn/go-isatty"
	"github.com/wlsdn020416/cera/internal/daemon"
)

func landMode(ff bool) string {
	if ff {
		return "앞으로 감기"
	}
	return "병합 커밋"
}

func cmdLand(args []string) error {
	var yes, keep bool
	var id int64
	for _, arg := range args {
		switch arg {
		case "--yes":
			yes = true
		case "--keep":
			keep = true
		default:
			n, _, err := parseID([]string{arg}, "실행")
			if err != nil || n <= 0 || id != 0 {
				return errors.New("사용법: cera land [실행번호] [--yes] [--keep]")
			}
			id = n
		}
	}
	project, err := needProject()
	if err != nil {
		return err
	}
	if id == 0 {
		var runs []daemon.RunView
		if err := call(time.Minute, "run.list", map[string]any{"project": project}, &runs); err != nil {
			return err
		}
		if len(runs) == 0 {
			return errors.New("대상 실행이 없습니다 (cera runs 로 목록 보기)")
		}
		id = runs[0].ID
	}
	params := map[string]any{"project": project, "run": id}
	var p daemon.LandPreview
	if err := call(30*time.Second, "run.land_preview", params, &p); err != nil {
		return err
	}
	fmt.Printf("실행 #%d · %s ← %s · %s\n", id, p.Target, p.Branch, landMode(p.FastForward))
	for i, c := range p.Commits {
		if i == 10 {
			fmt.Printf("  외 %d개\n", len(p.Commits)-i)
			break
		}
		fmt.Printf("  %.8s %s\n", c.SHA, c.Subject)
	}
	if p.Stat != "" {
		fmt.Println(strings.TrimRight(p.Stat, "\n"))
	}
	if p.Blocked != "" {
		for _, file := range p.ConflictFiles {
			fmt.Println("충돌:", file)
		}
		for _, file := range p.Dirty {
			fmt.Println("커밋 안 된 파일:", file)
		}
		return errors.New(p.Blocked)
	}
	if p.Already {
		fmt.Println("이미 합쳐져 있습니다")
		return nil
	}
	if !yes {
		fd := os.Stdin.Fd()
		if !isatty.IsTerminal(fd) && !isatty.IsCygwinTerminal(fd) {
			fmt.Println("표준 입력이 터미널이 아닙니다. 합치려면 --yes를 붙이세요.")
			return nil
		}
		if !keep {
			fmt.Println("합친 뒤 실행 worktree와 브랜치를 정리합니다.")
		}
		fmt.Print("합칠까요? [y/N] ")
		line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		if a := strings.ToLower(strings.TrimSpace(line)); a != "y" && a != "yes" && a != "ㅛ" {
			return nil
		}
	}
	params["cleanup"] = !keep
	params["key"] = newKey()
	var result daemon.LandResult
	if err := call(120*time.Second, "run.land", params, &result); err != nil {
		return err
	}
	if result.Already {
		fmt.Println("이미 합쳐져 있습니다")
		return nil
	}
	fmt.Printf("%s에 합침 · %.8s · %s\n", result.Target, result.Commit, landMode(result.FastForward))
	for _, item := range result.Cleaned {
		fmt.Println("정리:", item)
	}
	return nil
}
