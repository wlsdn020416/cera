package daemon

import (
	"reflect"
	"testing"

	"github.com/wlsdn020416/cera/internal/hc"
)

func TestAnswerKeys(t *testing.T) {
	trust := " Trust this repository?\n C:/x\n\n Files here can run code.\n\n ❯ No, exit\n   Yes, I trust this repository\n\n enter to confirm · esc to cancel\n"
	perm := " Do you want to proceed?\n ❯ 1. Yes\n   2. Yes, allow reading from /c/x during\n      this session\n   3. No\n tab to amend\n"
	codex := "  Do you trust the contents of this directory?\n\n› 1. Yes, continue\n  2. No, quit\n\n  Press enter to continue\n"
	cases := []struct {
		screen, answer string
		want           []string
	}{
		{trust, "yes", []string{"down", "enter"}},
		{trust, "no", []string{"enter"}},
		{perm, "yes", []string{"enter"}},
		{perm, "no", []string{"down", "down", "enter"}},
		{codex, "yes", []string{"enter"}},
		{codex, "no", []string{"down", "enter"}},
		{"plain output\n❯ \n", "yes", []string{"enter"}},
		{"plain output\n", "no", []string{"escape"}},
	}
	for i, c := range cases {
		if got := answerKeys(c.screen, c.answer); !reflect.DeepEqual(got, c.want) {
			t.Errorf("case %d (%s): got %v, want %v", i, c.answer, got, c.want)
		}
	}
}

// hc terminal.read는 화면을 JSON({"text": ...})으로 준다. 그대로 넘기면 줄을 못 나눠 Enter만 눌러 "No, exit"이 골라졌다(버그).
func TestAnswerKeysFromHCJSON(t *testing.T) {
	raw := []byte(`{"complete":true,"how":"screen","text":" Trust this folder?\n C:\\Users\\x\\cera\n Files here can run code without asking.\n ❯ No, exit\n   Yes, I trust this folder\n enter to confirm · esc to cancel\n"}`)
	if got := answerKeys(screenText(raw), "yes"); !reflect.DeepEqual(got, []string{"down", "enter"}) {
		t.Fatalf("yes from hc JSON: %v", got)
	}
	// 신뢰 창인데 선택지를 못 읽으면 Enter(= 종료)를 보내지 않는다.
	if got := answerKeys(" Trust this folder?\n (화면이 깨짐)\n", "yes"); len(got) != 0 {
		t.Fatalf("unreadable trust prompt: %v", got)
	}
	if !trustPrompt.MatchString(screenText(raw)) || claudeTrusted(t.TempDir()) {
		t.Fatal("trust helpers")
	}
}

func TestKeepTrustMark(t *testing.T) {
	mark := hc.Terminal{Address: "t1", State: "live", Status: &hc.Status{State: "blocked", Kind: trustKind}}
	if got := keepTrustMark(mark, hc.Terminal{Address: "t1", State: "live"}); got.Status == nil || got.Status.Kind != trustKind {
		t.Fatal("trust mark dropped on a status-less refresh")
	}
	real := hc.Terminal{Address: "t1", State: "live", Status: &hc.Status{State: "working"}}
	if got := keepTrustMark(mark, real); got.Status.State != "working" {
		t.Fatal("real status must win")
	}
	if got := keepTrustMark(mark, hc.Terminal{Address: "t1", State: "finished"}); got.Status != nil {
		t.Fatal("finished terminal keeps trust mark")
	}
}
