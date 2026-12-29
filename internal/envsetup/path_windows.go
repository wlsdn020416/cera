package envsetup

import (
	"os"
	"path/filepath"

	"golang.org/x/sys/windows/registry"
)

// RefreshPath는 켜진 뒤에 설치한 프로그램의 경로를 PATH에 더한다. Windows에서는 설치 프로그램이 레지스트리의
// PATH만 바꾸고, 이미 떠 있는 앱과 데몬의 환경 변수는 그대로다.
func RefreshPath() {
	old := os.Getenv("PATH")
	path := old
	for _, k := range []struct {
		root registry.Key
		name string
	}{
		{registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Control\Session Manager\Environment`},
		{registry.CURRENT_USER, `Environment`},
	} {
		path = mergePath(path, filepath.SplitList(registryPath(k.root, k.name))...)
	}
	if path != old {
		_ = os.Setenv("PATH", path)
	}
}

func registryPath(root registry.Key, name string) string {
	k, err := registry.OpenKey(root, name, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer k.Close()
	v, typ, err := k.GetStringValue("Path")
	if err != nil {
		return ""
	}
	if typ == registry.EXPAND_SZ {
		if x, err := registry.ExpandString(v); err == nil {
			return x
		}
	}
	return v
}
