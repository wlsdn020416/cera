// Package update는 새 버전을 찾고, 서명을 검증해 내려받고, 설치한 뒤 앱을 다시 켠다.
//
// 흐름: Service.Check → Service.Install(내려받기·검증·준비) → 앱 종료 → 도우미 프로세스(RunHelper)가
// 데몬을 멈추고 교체한 뒤 새 앱을 켠다. 새 앱이 화면을 띄우면 Service.Confirm으로 알리고,
// 그 전에 꺼지면 도우미가 이전 버전으로 되돌린다.
package update

import (
	"strconv"
	"strings"
)

type version [3]int

// parseVersion은 "1.2.3"이나 "v1.2.3"만 받는다. "-beta" 같은 꼬리표가 있으면 정식 버전이 아니다.
func parseVersion(s string) (version, bool) {
	var v version
	parts := strings.Split(strings.TrimPrefix(s, "v"), ".")
	if len(parts) != len(v) {
		return v, false
	}
	for i, p := range parts {
		if p == "" || strings.Trim(p, "0123456789") != "" {
			return v, false
		}
		n, err := strconv.Atoi(p)
		if err != nil {
			return v, false
		}
		v[i] = n
	}
	return v, true
}

func (v version) newer(than version) bool {
	for i := range v {
		if v[i] != than[i] {
			return v[i] > than[i]
		}
	}
	return false
}

func (v version) String() string {
	return strconv.Itoa(v[0]) + "." + strconv.Itoa(v[1]) + "." + strconv.Itoa(v[2])
}

// newer는 a가 b보다 높은 버전인지다. 둘 중 하나라도 정식 버전이 아니면 false다.
func newer(a, b string) bool {
	x, okA := parseVersion(a)
	y, okB := parseVersion(b)
	return okA && okB && x.newer(y)
}

// IsDev는 버전을 넣지 않은 개발 빌드인지다.
func IsDev(v string) bool {
	_, ok := parseVersion(v)
	return !ok
}
