package daemon

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/wlsdn020416/cera/internal/store"
)

func TestGoalChatRPC(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("sh로 만든 가짜 claude가 필요하다")
	}
	c, root, st, _ := planClient(t)
	ctx := t.Context()
	bin := t.TempDir()
	seen := filepath.Join(bin, "seen")
	// MustWrite이면 목표를 쓰고, 아니면 되묻는 가짜 claude.
	script := `#!/bin/sh
in=$(cat); printf '%s' "$in" > '` + seen + `'
case "$in" in *'"MustWrite":true'*) g=쿠폰을만든다;; *) g=;; esac
printf '{"structured_output":{"message":"할인 방식은요?","goal":"%s"},"usage":{"input_tokens":100,"output_tokens":20}}' "$g"
`
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":/usr/bin:/bin")
	path := func(int64) string { return "" }
	if _, _, err := st.CreateRun(ctx, "지난 목표", "", root, []store.NewTask{{Title: "메뉴판", Scope: []string{"menu.js"}}}, path); err != nil {
		t.Fatal(err)
	}

	type msg = map[string]string
	var v ChatView
	say := func(m ...msg) error {
		v = ChatView{}
		return c.Call(ctx, "goal.chat", map[string]any{"project": root, "chat": "c1", "messages": m}, &v)
	}
	u, a := msg{"role": "user", "text": "쿠폰"}, msg{"role": "assistant", "text": "질문"}
	long := []msg{u}
	for len(long) <= chatMessages {
		long = append(long, a, u)
	}
	if err := say(long...); err == nil || !strings.Contains(err.Error(), "현재 목표로 계획을 세우거나 새 대화를 시작하세요") {
		t.Fatalf("대화 한도 안내: %v", err)
	}
	if err := say(u); err != nil || v.Goal != "" || v.Message == "" || v.Tokens != 120 {
		t.Fatalf("%+v %v", v, err)
	}
	if b, _ := os.ReadFile(seen); !strings.Contains(string(b), "지난 목표") || !strings.Contains(string(b), "menu.js") {
		t.Fatalf("지난 실행이 없다: %s", b)
	}
	// 세 번째 말부터는 더 묻지 않는다.
	if err := say(u, a, u, a, u); err != nil || v.Goal == "" {
		t.Fatalf("%+v %v", v, err)
	}
	for _, bad := range [][]msg{{}, {a}, {{"role": "system", "text": "x"}, u}, {{"role": "user", "text": " "}}} {
		if err := say(bad...); err == nil {
			t.Errorf("받아들임: %v", bad)
		}
	}

	// 대화에 쓴 토큰은 그 대화로 만든 실행에만 붙는다.
	r, _, err := st.CreateRun(ctx, "쿠폰", "", root, []store.NewTask{{Title: "A"}}, path)
	if err != nil {
		t.Fatal(err)
	}
	for _, chat := range []string{"", "다른 대화"} {
		if err := st.ClaimChat(ctx, r.ID, chat); err != nil {
			t.Fatal(err)
		}
	}
	if cost, _ := st.CostOf(ctx, r.ID); cost.Wax.Total != 0 {
		t.Fatalf("%+v", cost)
	}
	if err := st.ClaimChat(ctx, r.ID, "c1"); err != nil {
		t.Fatal(err)
	}
	if err := st.ClaimChat(ctx, r.ID+1, "c1"); err != nil {
		t.Fatal(err)
	}
	if cost, _ := st.CostOf(ctx, r.ID); cost.ByRole["judge.chat"].Total != 240 || cost.ByRole["judge.chat"].Calls != 2 {
		t.Fatalf("%+v", cost)
	}
}
