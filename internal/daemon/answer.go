package daemon

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

// answerKeys는 작업자 화면의 선택 창을 읽어 "예"/"아니오" 답을 누를 키를 정한다.
// 창마다 기본 선택이 달라서(예: Claude의 폴더 신뢰 창은 기본이 "No, exit") Enter만 보내면 반대로 답할 수 있다.
// 선택 표시(❯ › >)가 있는 줄과 같은 들여쓰기의 줄들을 선택지로 보고, 원하는 답으로 화살표를 옮긴 뒤 Enter.
// 선택 창을 못 찾으면 예 = Enter, 아니오 = Esc.
func answerKeys(screen, answer string) []string {
	want := yesRe
	fallback := []string{"enter"}
	if answer == "no" {
		want, fallback = noRe, []string{"escape"}
	} else if trustPrompt.MatchString(screen) {
		// 신뢰 창의 기본 선택은 "아니오(종료)"다: 예를 못 찾으면 Enter를 누르지 않는다(빈 목록 → 호출한 쪽이 오류).
		fallback = nil
	}
	lines := strings.Split(strings.ReplaceAll(screen, "\r", ""), "\n")
	sel, col := -1, 0
	for i := len(lines) - 1; i >= 0 && i >= len(lines)-60; i-- {
		if c, ok := selectedLine(lines[i]); ok {
			sel, col = i, c
			break
		}
	}
	if sel < 0 {
		return fallback
	}
	// 선택지 모으기: 위아래로 같은 칸에서 글자가 시작하는 줄. 더 깊게 들여쓴 줄은 앞 선택지의 줄바꿈으로 본다.
	var opts []int
	isOpt := func(i int) (bool, bool) { // (선택지인가, 계속 볼까)
		l := lines[i]
		if strings.TrimSpace(l) == "" {
			return false, false
		}
		start := textCol(l)
		switch {
		case start == col:
			return true, true
		case start > col:
			return false, true
		}
		return false, false
	}
	for i := sel - 1; i >= 0; i-- {
		ok, more := isOpt(i)
		if ok {
			opts = append([]int{i}, opts...)
		}
		if !more {
			break
		}
	}
	opts = append(opts, sel)
	for i := sel + 1; i < len(lines); i++ {
		ok, more := isOpt(i)
		if ok {
			opts = append(opts, i)
		}
		if !more {
			break
		}
	}
	cur, target := -1, -1
	for k, i := range opts {
		if i == sel {
			cur = k
		}
		if target < 0 && want.MatchString(optionText(lines[i], col)) {
			target = k
		}
	}
	if target < 0 || cur < 0 {
		return fallback
	}
	var keys []string
	for ; cur < target; cur++ {
		keys = append(keys, "down")
	}
	for ; cur > target; cur-- {
		keys = append(keys, "up")
	}
	return append(keys, "enter")
}

var (
	yesRe = regexp.MustCompile(`(?i)^(\d+[.)]\s*)?(yes|예|네|allow|trust|continue|proceed|approve)`)
	noRe  = regexp.MustCompile(`(?i)^(\d+[.)]\s*)?(no\b|아니|exit|quit|cancel|deny|reject)`)
)

// selectedLine은 "  ❯ 1. Yes" 같은 줄이면 선택지 글자가 시작하는 칸을 돌려준다.
func selectedLine(l string) (int, bool) {
	t := strings.TrimLeft(l, " ")
	for _, m := range []string{"❯", "›", ">"} {
		if strings.HasPrefix(t, m) {
			rest := strings.TrimPrefix(t, m)
			body := strings.TrimLeft(rest, " ")
			if body == "" || len(rest) == len(body) {
				return 0, false // 빈 입력창(❯ ) 또는 표시 뒤에 칸이 없음
			}
			return textCol(l), true
		}
	}
	return 0, false
}

// textCol은 줄 앞의 공백과 선택 표시를 건너뛴 첫 글자의 칸(글자 수)이다.
func textCol(l string) int {
	n := 0
	for _, r := range l {
		if r == ' ' || r == '❯' || r == '›' || (r == '>' && n < 8) {
			n++
			continue
		}
		break
	}
	return n
}

func optionText(l string, col int) string {
	if utf8.RuneCountInString(l) <= col {
		return ""
	}
	return strings.TrimSpace(string([]rune(l)[col:]))
}
