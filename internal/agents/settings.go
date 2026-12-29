// Package agents contains the shared routing policy for workers and judgments.
package agents

import (
	"errors"
	"regexp"
	"strings"
)

type Settings struct {
	Chat       string `json:"chat"`
	Plan       string `json:"plan"`
	Review     string `json:"review"`
	Worker     string `json:"worker"`
	AutoSwitch bool   `json:"auto_switch"`
}

func Defaults() Settings {
	return Settings{Chat: "claude", Plan: "claude", Review: "claude", Worker: "auto"}
}

func Other(agent string) string {
	switch agent {
	case "claude":
		return "codex"
	case "codex":
		return "claude"
	}
	return ""
}

func (s Settings) Valid() bool {
	return Other(s.Chat) != "" && Other(s.Plan) != "" && Other(s.Review) != "" && (s.Worker == "auto" || Other(s.Worker) != "")
}

func (s Settings) For(kind string) string {
	switch kind {
	case "chat":
		return s.Chat
	case "review":
		return s.Review
	default:
		return s.Plan // Includes milestone planning.
	}
}

var ErrLimit = errors.New("사용 한도 초과 / Usage limit reached")

// Do not switch on a bare 429, a transient rate limit, or low remaining quota.
const pattern = `(?i)(?:you(?:['’]ve| have) (?:hit|reached|exceeded) (?:your |the )?(?:claude |codex )?(?:usage |session |weekly |5.hour )?limit\b|(?:claude|codex) (?:ai |code )?(?:usage )?limit (?:reached|exceeded)|usage_limit_reached|(?:weekly|session|usage) limit (?:exceeded|reached)|사용(?:량)? 한도(?:를|가)? (?:초과|소진)|한도에 도달했)`

var limit = regexp.MustCompile(pattern)
var notice = regexp.MustCompile(`(?i)^(?:(?:api )?error:\s*|(?:claude|codex):\s*)?` + pattern)

// LimitNotice accepts a provider banner, not the same words inside code,
// quoted user input or a summary of a previous attempt.
func LimitNotice(line string) bool {
	line = strings.TrimLeft(line, " ⎿●•✖⚠!■⏺⏵⏸")
	return notice.MatchString(line)
}

func IsLimit(text string) bool {
	return limit.MatchString(strings.Join(strings.Fields(text), " "))
}
