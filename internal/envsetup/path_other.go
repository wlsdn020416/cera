//go:build !windows

package envsetup

// RefreshPath는 Windows에서만 할 일이 있다. 다른 곳은 FixPath가 흔한 설치 위치를 미리 넣어 둔다.
func RefreshPath() {}
