package daemon

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/wlsdn020416/cera/internal/store"
)

func TestGoalRPC(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("sh로 만든 가짜 claude가 필요하다")
	}
	c, root, st, _ := planClient(t)
	ctx := t.Context()
	bin := t.TempDir()
	seen := filepath.Join(bin, "seen")
	script := `#!/bin/sh
cat > '` + seen + `'
printf '%s' '{"structured_output":{"title":"반품","summary":"s","stages":[{"title":"업로드","goal":"g1","done_when":"d1","depends_on":[]},{"title":"분류","goal":"g2","done_when":"d2","depends_on":[1]}]},"usage":{"input_tokens":70,"output_tokens":30}}'
`
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":/usr/bin:/bin")
	doc := filepath.Join(root, "기획서.md")
	if err := os.WriteFile(doc, []byte("사진 다섯 장"), 0o644); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "비밀.md")
	if err := os.WriteFile(outside, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "link.md")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "big.md"), make([]byte, docsLimit+1), 0o644); err != nil {
		t.Fatal(err)
	}
	var g GoalView
	call := func(method string, params map[string]any) error {
		params["project"] = root
		g = GoalView{}
		return c.Call(ctx, method, params, &g)
	}
	for _, bad := range []string{outside, "link.md", "big.md", "없음.md", "."} {
		if err := call("goal.design", map[string]any{"goal": "g", "docs": []string{bad}}); err == nil {
			t.Errorf("받아들임: %s", bad)
		}
	}
	for range 2 { // 같은 키는 하나만 만든다
		if err := call("goal.design", map[string]any{"goal": "반품 판별", "docs": []string{doc}, "key": "k"}); err != nil {
			t.Fatal(err)
		}
	}
	if g.ID != 1 || g.State != "draft" || len(g.Stages) != 2 || g.TokenSum != 100 || !g.Stages[0].Ready || g.Stages[1].Ready {
		t.Fatalf("%+v", g)
	}
	if b, _ := os.ReadFile(seen); !strings.Contains(string(b), "사진 다섯 장") {
		t.Fatalf("%s", b)
	}
	one, two := g.Stages[0].ID, g.Stages[1].ID
	if err := call("stage.plan", map[string]any{"stage": one}); err == nil || !strings.Contains(err.Error(), "확정") {
		t.Fatal(err)
	}
	stages := []store.StageInput{{ID: one, Title: "업로드", Goal: "g1"}, {ID: two, Title: "분류", Goal: "g2", DependsOn: []int{1}}, {Title: "화면", Goal: "g3", DependsOn: []int{2}}}
	if err := call("goal.save", map[string]any{"goal": 1, "title": "반품", "stages": stages}); err != nil || g.State != "active" || len(g.Stages) != 3 {
		t.Fatalf("%+v %v", g, err)
	}
	if err := call("stage.plan", map[string]any{"stage": two}); err == nil || !strings.Contains(err.Error(), "먼저") {
		t.Fatal(err)
	}

	// 1단계 실행을 연결한다. 진행 중이면 완료할 수 없고, 합쳐져도 사람이 눌러야 완료된다.
	r, _, err := st.CreateRun(ctx, "x", "", root, []store.NewTask{{Title: "업로드 API"}}, func(int64) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	if err := st.LinkRun(ctx, r.ID, one); err != nil {
		t.Fatal(err)
	}
	if err := st.SetRun(ctx, r.ID, nil, "running", nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := call("stage.done", map[string]any{"stage": one, "done": true}); err == nil {
		t.Fatal("진행 중인데 완료됨")
	}
	if err := st.SetRun(ctx, r.ID, nil, "done", nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := st.MarkLanded(ctx, r.ID, "main", "abc", nil); err != nil {
		t.Fatal(err)
	}
	var list []GoalView
	if err := c.Call(ctx, "goal.list", map[string]any{"project": root}, &list); err != nil || len(list) != 1 || list[0].Done != 0 || !list[0].Stages[0].Runs[0].Landed {
		t.Fatalf("%+v %v", list, err)
	}
	if err := call("stage.done", map[string]any{"stage": one, "done": true}); err != nil || g.Done != 1 || !g.Stages[1].Ready || g.Stages[0].Result != "업로드 API" {
		t.Fatalf("%+v %v", g, err)
	}
	brief := stageBrief(g.Goal, []store.Stage{g.Stages[0].Stage, g.Stages[1].Stage, g.Stages[2].Stage}, g.Stages[1].Stage)
	for _, want := range []string{"이번 단계: 분류", "- 업로드: 업로드 API", "- 화면"} {
		if !strings.Contains(brief, want) {
			t.Errorf("%q 없음:\n%s", want, brief)
		}
	}
	// 시작한 단계는 뺄 수 없고, 앞 단계에만 기댈 수 있다.
	if err := call("goal.save", map[string]any{"goal": 1, "title": "반품", "stages": stages[1:2]}); err == nil {
		t.Fatal("잘못된 의존을 받아들임")
	}
	if err := call("goal.save", map[string]any{"goal": 1, "title": "반품", "stages": []store.StageInput{{ID: two, Title: "분류", Goal: "g"}}}); err == nil || !strings.Contains(err.Error(), "뺄 수 없습니다") {
		t.Fatal(err)
	}
	if err := call("stage.done", map[string]any{"stage": one, "done": false}); err != nil || g.Done != 0 || g.Stages[1].Ready {
		t.Fatalf("%+v %v", g, err)
	}
	if err := c.Call(ctx, "goal.archive", map[string]any{"project": root, "goal": 1}, nil); err != nil {
		t.Fatal(err)
	}
	if err := c.Call(ctx, "goal.list", map[string]any{"project": root}, &list); err != nil || len(list) != 0 {
		t.Fatal(list, err)
	}
}
