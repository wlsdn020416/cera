package gitx

import (
	"path"
	"strings"
)

func OutOfScope(files, globs []string) []string {
	if len(globs) == 0 {
		return nil
	}
	patterns := make([][]string, len(globs))
	for i, glob := range globs {
		patterns[i] = strings.Split(glob, "/")
	}
	var outside []string
filesLoop:
	for _, file := range files {
		parts := strings.Split(file, "/")
		for _, pattern := range patterns {
			if match(pattern, parts) {
				continue filesLoop
			}
		}
		outside = append(outside, file)
	}
	return outside
}

// **는 경로 요소 0개 이상을 소비한다. 나머지는 OS와 무관하게 path.Match로 비교한다.
func match(pattern, parts []string) bool {
	star, retry := -1, 0
	i, j := 0, 0
	for j < len(parts) {
		if i < len(pattern) {
			if pattern[i] == "**" {
				star, retry = i, j
				i++
				continue
			}
			if ok, _ := path.Match(pattern[i], parts[j]); ok {
				i++
				j++
				continue
			}
		}
		if star < 0 {
			return false
		}
		retry++
		i, j = star+1, retry
	}
	for i < len(pattern) && pattern[i] == "**" {
		i++
	}
	return i == len(pattern)
}
