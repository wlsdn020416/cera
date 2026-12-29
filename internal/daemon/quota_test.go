package daemon

import (
	"testing"

	"github.com/wlsdn020416/cera/internal/quota"
)

func TestQuotaRPC(t *testing.T) {
	t.Setenv("PATH", t.TempDir()) // 실제 codex를 부르지 않는다
	d := testDaemon(t)
	t.Cleanup(d.quota.Close)
	c := daemonClient(t, d)
	get := func(method string, params any) []quota.Agent {
		t.Helper()
		var out []quota.Agent
		if err := c.Call(t.Context(), method, params, &out); err != nil {
			t.Fatal(err)
		}
		if len(out) != 2 || out[0].Agent != "claude" || out[1].Agent != "codex" || out[0].Buckets == nil || out[1].Buckets == nil {
			t.Fatalf("%s: %+v", method, out)
		}
		return out
	}
	if out := get("quota.get", nil); out[0].State != quota.StateUnknown || out[1].State != quota.StateUnknown {
		t.Fatalf("%+v", out)
	}
	used := 12.5
	if err := c.Call(t.Context(), "quota.claude", map[string]any{"usage": []quota.Usage{{ID: "five_hour", UsedPercent: &used}}}, nil); err != nil {
		t.Fatal(err)
	}
	out := get("quota.refresh", map[string]any{"force": true})
	if out[0].State != quota.StateOK || out[0].Source != quota.SourceStatusLine || *out[0].Buckets[0].UsedPercent != used || out[1].State != quota.StateUnsupported {
		t.Fatalf("%+v", out)
	}
	if again := New(d.cfg).quota.Get(); again[0].State != quota.StateOK {
		t.Fatalf("다시 켠 뒤 %+v", again)
	}
}
