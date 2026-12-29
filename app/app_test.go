package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFindCera(t *testing.T) {
	name := "cera"
	if os.PathSeparator == '\\' {
		name = "cera.exe"
	}
	touch := func(parts ...string) string {
		p := filepath.Join(parts...)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o755); err != nil {
			t.Fatal(err)
		}
		return p
	}
	check := func(what, self, want string) {
		t.Helper()
		if got := findCeraFor(self); got != want {
			t.Errorf("%s: %q, want %q", what, got, want)
		}
	}
	installed, repo, onPath := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("CERA_BIN", "")
	t.Setenv("PATH", onPath)

	app := touch(installed, "cera-app")
	check("아무 데도 없음", app, "")
	pathCera := touch(onPath, name)
	check("PATH", app, pathCera)
	bundled := touch(installed, name)
	check("앱 옆이 PATH보다 먼저", app, bundled)

	touch(repo, "go.mod")
	repoCera := touch(repo, "bin", name)
	check("개발 저장소", touch(repo, "app", "build", "bin", "cera-app"), repoCera)

	// 앱 자신은 어느 경로로 찾아도 고르지 않는다.
	check("앱 옆의 자기 자신", bundled, pathCera)
	check("PATH의 자기 자신", pathCera, "")
	t.Setenv("CERA_BIN", app)
	check("CERA_BIN이 자기 자신", app, bundled)
	t.Setenv("CERA_BIN", repoCera)
	check("CERA_BIN", app, repoCera)
}
