package daemon

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/wlsdn020416/cera/internal/api"
	"github.com/wlsdn020416/cera/internal/engine"
)

func TestLanguageRPC(t *testing.T) {
	d := testDaemon(t)
	c := daemonClient(t, d)
	ctx := t.Context()
	check := func(want languageSettings) {
		t.Helper()
		var choice string
		if err := c.Call(ctx, "language.get", nil, &choice); err != nil || choice != want.Choice {
			t.Fatalf("language.get = %q, %v, want %q", choice, err, want.Choice)
		}
		if got := New(d.cfg).language(); got != want || d.resolvedLanguage() != want.Resolved {
			t.Fatalf("reloaded %+v, want %+v", got, want)
		}
	}
	fallback := languageSettings{"system", "ko"}
	check(fallback)
	for _, l := range []languageSettings{fallback, {"ko", "ko"}, {"en", "en"}, {"system", "en"}} {
		if err := c.Call(ctx, "language.set", l, nil); err != nil {
			t.Fatal(err)
		}
		check(l)
	}
	for _, bad := range []languageSettings{{"fr", "ko"}, {"", "en"}, {"ko", ""}, {"system", "system"}, {"en", "EN"}} {
		if err := c.Call(ctx, "language.set", bad, nil); !api.IsKind(err, "bad_params") {
			t.Fatalf("language.set %+v = %v", bad, err)
		}
		check(languageSettings{"system", "en"})
	}
	for _, bad := range []string{"{", `{"choice":"en"}`, `{"choice":"fr","resolved":"en"}`, `{"choice":"ko","resolved":"system"}`} {
		if err := os.WriteFile(d.languageFile(), []byte(bad), 0600); err != nil {
			t.Fatal(err)
		}
		check(fallback)
	}
}

func TestLanguagePrompts(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("sh로 만든 가짜 claude가 필요하다")
	}
	d := testDaemon(t)
	ctx := t.Context()
	root, err := d.openProject(t.TempDir(), true)
	if err != nil {
		t.Fatal(err)
	}
	if err := exec.Command("git", "init", root).Run(); err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	script := `#!/bin/sh
set -eu
while [ "$1" != --system-prompt ]; do shift; done
printf '%s' "$2" > "$SEEN/prompt"
printf '%s' "$4" > "$SEEN/schema"
cat > "$SEEN/input"
printf . >> "$SEEN/calls"
case "$4" in
  *'"message"'*) out='{"message":"ok","goal":"g"}';;
  *'"stages"'*) out='{"title":"t","summary":"s","stages":[{"title":"t","goal":"g","done_when":"d","depends_on":[]}]}';;
  *'"tasks"'*) out='{"summary":"s","branch":"feat/test","tasks":[{"title":"제목","spec":"본문","scope":["입력.txt"],"depends_on":[],"agent":"claude","check":"go test ./...","size":"small"}]}';;
  *'"verdict"'*) out='{"verdict":"pass","summary":"ok","findings":[]}';;
esac
printf '{"structured_output":%s}' "$out"
`
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	t.Setenv("SEEN", bin)
	var cancel context.CancelFunc
	d.runCtx, cancel = context.WithCancel(ctx)
	t.Cleanup(func() { cancel(); d.loops.Wait() })
	c := daemonClient(t, d)
	read := func(path string) string {
		t.Helper()
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	// 같은 엔진과 리뷰 객체로 언어만 바꿔 호출한다. 한국어는 다국어 적용 전 원문의 SHA-256이다.
	reviewer := judgeAdapter{d.newJudge(d.projects[root])}
	const user = "사용자 입력"
	for _, tc := range []struct{ method, koHash string }{
		{"goal.chat", "02a7e24663ab424475b81b79576db69b8fbe45ec9d8f6592e44f2c15fd7c59cf"},
		{"goal.design", "8bbc9f607775383e1547c00ebbde7aad7fbd596a21b0d0a626d5db1fbbd39781"},
		{"plan.create", "4bbd3f610ad4fd9a3bec3dd3a6b3721abf7802532e23ba794c3cfb013d458d45"},
		{"review", "b623862ad1e85228c7da1b969d6f0ee35d6d51c19d59ce202ef88430ff8ea74f"},
	} {
		var input, schema string
		for _, lang := range []string{"ko", "en", "ko"} {
			if err := c.Call(ctx, "language.set", languageSettings{"system", lang}, nil); err != nil {
				t.Fatal(err)
			}
			params := map[string]any{"project": root, "goal": user}
			var run RunView
			switch tc.method {
			case "review":
				_, err = reviewer.Review(ctx, 0, []engine.ReviewItem{{TaskID: 1, Report: user}})
			case "plan.create":
				err = c.Call(ctx, tc.method, params, &run)
			default:
				if tc.method == "goal.chat" {
					params["chat"] = "chat"
					params["messages"] = []map[string]string{{"role": "user", "text": user}}
				}
				err = c.Call(ctx, tc.method, params, nil)
			}
			if err != nil {
				t.Fatalf("%s %s: %v", tc.method, lang, err)
			}
			if tc.method == "plan.create" {
				spec := read(run.Tasks[0].SpecPath)
				if run.ID == 1 && fmt.Sprintf("%x", sha256.Sum256([]byte(spec))) != "2df41dd38a95e1f20413414fdd9a8ae811bde32aa60e8ce94eae94db4ba543a0" {
					t.Fatalf("한국어 지시 변경: %s", spec)
				}
				if lang == "en" {
					for _, want := range []string{"# Task 2: 제목", "본문", "입력.txt", "go test ./...", "cera/t2", "## Report", "--summary text in English", "--status done", "--status blocked", "--status failed"} {
						if !strings.Contains(spec, want) {
							t.Fatalf("%s 없음: %s", want, spec)
						}
					}
				}
			}
			// 세 번째 호출은 첫 번째와 입력·언어가 같아 캐시를 쓴다.
			if lang == "ko" && input != "" {
				continue
			}
			prompt := read(filepath.Join(bin, "prompt"))
			gotInput, gotSchema := read(filepath.Join(bin, "input")), read(filepath.Join(bin, "schema"))
			if lang == "ko" {
				if fmt.Sprintf("%x", sha256.Sum256([]byte(prompt))) != tc.koHash {
					t.Fatalf("%s 한국어 지시 변경: %s", tc.method, prompt)
				}
				input, schema = gotInput, gotSchema
			} else if !strings.Contains(prompt, "in English") || strings.Contains(prompt, "한국어") || input != gotInput || schema != gotSchema || !strings.Contains(gotInput, user) {
				t.Fatalf("%s: %s\n%s\n%s", tc.method, prompt, gotInput, gotSchema)
			}
		}
	}
	if n := len(read(filepath.Join(bin, "calls"))); n != 8 {
		t.Fatalf("AI calls = %d, want 8", n)
	}
}
