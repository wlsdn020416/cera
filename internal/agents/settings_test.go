package agents

import "testing"

func TestLimitBanners(t *testing.T) {
	for _, line := range []string{"⎿  You've hit your limit · resets 5pm", "■ You've hit your usage limit. Upgrade to Plus", "Claude AI usage limit reached", "사용량 한도를 초과했습니다", "Error: usage_limit_reached", "You’ve reached your weekly limit"} {
		if !LimitNotice(line) {
			t.Errorf("missed: %s", line)
		}
	}
	for _, line := range []string{"❯ You've hit your limit", "HTTP 429 Too Many Requests", "rate limit exceeded", "503 Service unavailable", "5h 99% used", "explain usage_limit_reached", "context window exceeded", "Invalid API key"} {
		if LimitNotice(line) {
			t.Errorf("unexpected: %s", line)
		}
	}
}
