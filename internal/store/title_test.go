package store

import (
	"context"
	"testing"
)

func TestRunTitle(t *testing.T) {
	for _, tc := range []struct{ name, goal, want string }{
		{"목표 소제목", "## 목표\n로그인 화면에 비밀번호 보기 버튼을 넣는다.\n\n## 조건\n- 없음", "로그인 화면에 비밀번호 보기 버튼을 넣는다."},
		{"만들 것 소제목", "## 만들 것\n\n- 설정 창", "설정 창"},
		{"소제목 없음", "로그인 화면에 비밀번호 보기 버튼", "로그인 화면에 비밀번호 보기 버튼"},
		{"번호와 굵게", "## 목표\r\n1. **검색** 기능을 추가한다\r\n2. 다음", "검색 기능을 추가한다"},
		{"한글이 붙은 굵게", "- [ ] **알림**을 끈다", "알림을 끈다"},
		{"소제목 기호 없는 이름표", "**만들 것:**\n> `a_b.go` 정리", "a_b.go 정리"},
		{"링크와 취소선", "[문서](https://example.com) ~~옛~~ *새* 안내", "문서 옛 새 안내"},
		{"식별자 보존", "__init__.py의 MAX_RETRY_COUNT와 C# 코드, **/*.go, *.ts 검사", "__init__.py의 MAX_RETRY_COUNT와 C# 코드, **/*.go, *.ts 검사"},
		{"코드 안의 기호", "`**kwargs**` 처리", "**kwargs** 처리"},
		{"번호처럼 시작하는 말", "#12 버그를 1.5배 빠르게", "#12 버그를 1.5배 빠르게"},
		{"소제목만", "## 목표\n\n## 만들 것", "목표"},
		{"단계 실행", "결제 개편 · 2단계 영수증", "결제 개편 · 2단계 영수증"},
	} {
		if got := RunTitle(tc.goal); got != tc.want {
			t.Errorf("%s: RunTitle(%q) = %q, want %q", tc.name, tc.goal, got, tc.want)
		}
	}
}

// 제목 규칙이 생기기 전에 저장된 실행도 조회하면 고친 제목이 나오고 본문은 그대로다.
func TestStoredRunTitle(t *testing.T) {
	ctx := context.Background()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	goal := "## 목표\n**검색** 기능 추가"
	res, err := s.db.ExecContext(ctx, `INSERT INTO runs(goal, summary, repo, state, created_ms) VALUES(?,'','/r','done',1)`, goal)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	one, err := s.Run(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	all, err := s.Runs(ctx)
	if err != nil || len(all) != 1 {
		t.Fatalf("runs: %v %v", all, err)
	}
	for _, r := range []Run{one, all[0]} {
		if r.Title != "검색 기능 추가" || r.Goal != goal {
			t.Errorf("title %q, goal %q", r.Title, r.Goal)
		}
	}
}
