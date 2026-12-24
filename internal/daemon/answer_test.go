package daemon

import (
	"reflect"
	"testing"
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
