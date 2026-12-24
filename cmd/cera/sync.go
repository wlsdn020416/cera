package main

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/wlsdn020416/cera/internal/daemon"
)

// cera sync <실행> [--agent claude|codex|none] [--abort]: main 최신 내용을 실행 브랜치로 받아온다.
// 충돌이 나면 실행 worktree에 해결 작업자를 띄운다(기본 claude).
func cmdSync(args []string) error {
	agent, abort := "claude", false
	var id int64
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "--abort":
			abort = true
		case a == "--agent" && i+1 < len(args):
			i++
			agent = args[i]
		default:
			n, _, err := parseID([]string{a}, "실행")
			if err != nil || n <= 0 || id != 0 {
				return errors.New("사용법: cera sync <실행번호> [--agent claude|codex|none] [--abort]")
			}
			id = n
		}
	}
	if id == 0 {
		return errors.New("사용법: cera sync <실행번호> [--agent claude|codex|none] [--abort]")
	}
	if agent == "none" {
		agent = ""
	}
	project, err := needProject()
	if err != nil {
		return err
	}
	if abort {
		if err := call(time.Minute, "run.sync_abort", map[string]any{"project": project, "run": id}, nil); err != nil {
			return err
		}
		fmt.Printf("실행 #%d: 받아오던 병합을 취소했습니다\n", id)
		return nil
	}
	var r daemon.SyncResult
	if err := call(2*time.Minute, "run.sync", map[string]any{"project": project, "run": id, "agent": agent}, &r); err != nil {
		return err
	}
	switch {
	case r.Already:
		fmt.Printf("실행 #%d는 이미 %s 최신 내용을 갖고 있습니다\n", id, r.Target)
	case len(r.Conflicts) == 0:
		fmt.Printf("실행 #%d에 %s 최신 내용을 받아왔습니다 (%s). 이제 cera land %d\n", id, r.Target, short(r.Commit), id)
	default:
		fmt.Printf("충돌 %d개: %s\n실행 worktree: %s\n", len(r.Conflicts), strings.Join(r.Conflicts, ", "), r.Worktree)
		if r.Resolver != nil {
			fmt.Printf("해결 작업자: %s (hc attach %s). 커밋이 끝나면 cera land %d\n", r.Resolver.Address, r.Resolver.Address, id)
		} else {
			fmt.Printf("그 폴더에서 충돌을 풀고 커밋하거나 cera sync %d --abort\n", id)
		}
	}
	return nil
}

func short(sha string) string {
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
}
