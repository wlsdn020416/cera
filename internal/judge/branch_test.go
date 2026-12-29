package judge

import (
	"strings"
	"testing"
)

// 브랜치 제안이 없다고 판단을 다시 부르지 않는다.
func TestPlanBranchOptional(t *testing.T) {
	for in, want := range map[string]string{"": "", `"branch":null,`: "", `"branch":"feat/x",`: "feat/x"} {
		var p Plan
		data := strings.Replace(planJSON, `{`, `{`+in, 1)
		if err := planSchema.decode([]byte(data), &p, PlanInput{}); err != nil || p.Branch != want {
			t.Errorf("%s: %q %v", in, p.Branch, err)
		}
	}
	if err := planSchema.decode([]byte(strings.Replace(planJSON, `{`, `{"extra":1,`, 1)), new(Plan), PlanInput{}); err == nil {
		t.Error("모르는 칸을 받았다")
	}
}
