package main

import (
	"testing"

	"github.com/wlsdn020416/cera/internal/engine"
)

func TestParseBranch(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want *engine.BranchChoice
		bad  bool
	}{
		{nil, nil, false},
		{[]string{"--branch", "dev"}, &engine.BranchChoice{Mode: engine.BranchExisting, Name: "dev"}, false},
		{[]string{"--new-branch=feat/x"}, &engine.BranchChoice{Mode: engine.BranchNew, Name: "feat/x"}, false},
		{[]string{"--branch", ""}, &engine.BranchChoice{Mode: engine.BranchExisting}, false}, // 데몬이 거절한다
		{[]string{"--branch", "dev", "--new-branch", "x"}, nil, true},
		{[]string{"dev"}, nil, true},
	} {
		got, err := parseBranch(tc.args)
		if (err != nil) != tc.bad || (got == nil) != (tc.want == nil) || got != nil && *got != *tc.want {
			t.Errorf("%q: %+v %v", tc.args, got, err)
		}
	}
}
