package store

import (
	"regexp"
	"strconv"
	"strings"
)

// 실행 제목은 저장하지 않고 목표 본문에서 만든다. 지난 실행에도 같은 규칙이 적용된다.
// 제목을 보여 주는 곳은 모두 Run.Title을 쓴다. 목표 본문(Run.Goal)은 바꾸지 않는다.

var (
	// '#' 하나는 뒤에 공백이 있어야 소제목이다("#12 고치기"는 내용).
	headingLine = regexp.MustCompile(`^(?:#{2,6}|#(?:\s|$))\s*`)
	headingTail = regexp.MustCompile(`\s+#+$`)
	ruleLine    = regexp.MustCompile("^(?:```|~~~|(?:-\\s*){3,}$|(?:\\*\\s*){3,}$|(?:_\\s*){3,}$|=+$)")
	blockPrefix = regexp.MustCompile(`^(?:>\s*|(?:[-*+]|\d{1,3}[.)])(?:\s+|$)|\[[ xX]\](?:\s+|$))`)
	codeSpan    = regexp.MustCompile("`([^`]+)`")
	codeMark    = regexp.MustCompile("\x00(\\d+)\x00")
)

// inlineMarks는 강조·링크 기호다. `**/*.go`, `__init__`, `a_b`, `C#` 같은 글자는 건드리지 않는다.
var inlineMarks = []struct {
	re   *regexp.Regexp
	with string
}{
	{regexp.MustCompile(`!?\[([^\[\]]+)\]\([^()\s]*\)`), "${1}"},
	{regexp.MustCompile(`(^|[^A-Za-z0-9_*/])\*\*([^\s*/.](?:[^*]*[^\s*/])?)\*\*`), "${1}${2}"},
	{regexp.MustCompile(`~~([^\s~](?:[^~]*[^\s~])?)~~`), "${1}"},
	{regexp.MustCompile(`(^|[\s(])\*([^\s*/.](?:[^*]*[^\s*/.])?)\*($|[\s).,:;!?]|[가-힣])`), "${1}${2}${3}"},
	// 밑줄은 식별자에 흔하므로 안에 공백이나 한글이 있을 때만 강조로 본다.
	{regexp.MustCompile(`(^|[\s(])__([^_]*[^\x00-\x7F_ ][^_]*|[^_\s][^_]* [^_]*[^_\s])__($|[\s).,:;!?]|[가-힣])`), "${1}${2}${3}"},
	{regexp.MustCompile(`(^|[\s(])_([^_\s](?:[^_]*[^_\s])?[가-힣][^_]*|[가-힣])_($|[\s).,:;!?])`), "${1}${2}${3}"},
}

// sectionLabels는 '#' 없이 한 줄로 쓰여도 소제목으로 보는 말이다.
var sectionLabels = map[string]bool{
	"목표": true, "만들 것": true, "할 일": true, "내용": true, "조건": true, "지켜야 할 조건": true,
	"정한 것": true, "하지 않을 것": true, "완료 기준": true, "완료 조건": true, "끝났다고 볼 기준": true,
}

// RunTitle은 목표 본문에서 처음 나오는 실제 내용 줄을 마크다운 기호 없이 돌려준다.
// 내용 줄 없이 소제목만 있으면 첫 소제목의 글자를 쓴다. 길이는 보여 주는 쪽에서 줄인다.
func RunTitle(goal string) string {
	fallback := ""
	for _, line := range strings.Split(goal, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || ruleLine.MatchString(line) {
			continue
		}
		heading := false
		for {
			if m := headingLine.FindString(line); m != "" {
				heading = true
				line = headingTail.ReplaceAllString(line[len(m):], "")
			} else if m := blockPrefix.FindString(line); m != "" {
				line = line[len(m):]
			} else {
				break
			}
		}
		text := plainInline(line)
		if text == "" {
			continue
		}
		if !heading && !sectionLabels[strings.TrimSpace(strings.TrimRight(text, ":："))] {
			return text
		}
		if fallback == "" {
			fallback = text
		}
	}
	if fallback == "" {
		return strings.Join(strings.Fields(goal), " ")
	}
	return fallback
}

func plainInline(s string) string {
	var code []string
	s = codeSpan.ReplaceAllStringFunc(s, func(m string) string {
		code = append(code, m[1:len(m)-1])
		return "\x00" + strconv.Itoa(len(code)-1) + "\x00"
	})
	for _, m := range inlineMarks {
		for prev := ""; prev != s; {
			prev, s = s, m.re.ReplaceAllString(s, m.with)
		}
	}
	s = codeMark.ReplaceAllStringFunc(s, func(m string) string {
		if i, err := strconv.Atoi(strings.Trim(m, "\x00")); err == nil && i < len(code) {
			return code[i]
		}
		return m
	})
	return strings.Join(strings.Fields(s), " ")
}
