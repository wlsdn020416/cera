package update

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// fakeApp은 스크립트로 된 앱을 만들고 ad-hoc 서명한다.
func fakeApp(t *testing.T, dir, version, id string) string {
	t.Helper()
	app := filepath.Join(dir, "Cera.app")
	bin := filepath.Join(app, "Contents", "MacOS")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	info := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>CFBundlePackageType</key><string>APPL</string>
<key>CFBundleExecutable</key><string>cera-app</string>
<key>CFBundleIdentifier</key><string>` + id + `</string>
<key>CFBundleShortVersionString</key><string>` + version + `</string>
</dict></plist>`
	if err := os.WriteFile(filepath.Join(app, "Contents", "Info.plist"), []byte(info), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "cera-app"), []byte("#!/bin/sh\necho "+version+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	run(t, "/usr/bin/codesign", "--force", "--sign", "-", app)
	return app
}

func run(t *testing.T, name string, args ...string) {
	t.Helper()
	if out, err := exec.Command(name, args...).CombinedOutput(); err != nil {
		t.Fatalf("%s: %v\n%s", name, err, out)
	}
}

func fakeDMG(t *testing.T, version, id string) string {
	t.Helper()
	src := t.TempDir()
	fakeApp(t, src, version, id)
	dmg := filepath.Join(t.TempDir(), "Cera.dmg")
	run(t, "/usr/bin/hdiutil", "create", "-quiet", "-volname", "CeraTest", "-srcfolder", src, "-fs", "HFS+", "-format", "UDZO", dmg)
	return dmg
}

func macJob(t *testing.T) *Job {
	t.Helper()
	t.Parallel() // dmg 만들기가 느리다
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	work := filepath.Join(dir, "work-1")
	if err := os.Mkdir(work, 0o700); err != nil {
		t.Fatal(err)
	}
	return &Job{From: "0.9.0", Version: "1.0.0", App: fakeApp(t, dir, "0.9.0", "com.test.cera"), Work: work}
}

func installed(j Job) string {
	return plist(context.Background(), j.App, "CFBundleShortVersionString")
}

func TestMacSwapAndRestore(t *testing.T) {
	ctx, p, j := context.Background(), macApp{}, macJob(t)
	exe := filepath.Join(j.App, "Contents", "MacOS", "cera-app")
	if app, err := p.target(exe); err != nil || app != j.App {
		t.Fatalf("%q %v", app, err)
	}
	if err := p.prepare(ctx, j, fakeDMG(t, "1.0.0", "com.test.cera")); err != nil {
		t.Fatal(err)
	}
	if installed(*j) != "0.9.0" {
		t.Fatal("준비만 했는데 앱이 바뀌었다")
	}
	if out, _ := exec.Command("/sbin/mount").Output(); strings.Contains(string(out), j.Work) {
		t.Fatal("dmg를 떼지 않았다")
	}
	if err := p.restore(ctx, *j); err != nil || installed(*j) != "0.9.0" {
		t.Fatalf("바꾸기 전 되돌리기가 앱을 바꿨다: %v", err)
	}
	if err := p.apply(ctx, *j); err != nil {
		t.Fatal(err)
	}
	if installed(*j) != "1.0.0" || plist(ctx, j.Staged, "CFBundleShortVersionString") != "0.9.0" {
		t.Fatal("맞바꾸지 않았다")
	}
	for range 2 { // 두 번 불러도 이전 버전이다
		if err := p.restore(ctx, *j); err != nil || installed(*j) != "0.9.0" {
			t.Fatalf("%s %v", installed(*j), err)
		}
	}
	run(t, "/usr/bin/codesign", "--verify", "--deep", "--strict", j.App)
}

func TestMacRejectsWrongApp(t *testing.T) {
	ctx := context.Background()
	for name, c := range map[string][3]string{"다른 버전": {"1.0.1", "com.test.cera", "버전"}, "다른 앱": {"1.0.0", "com.test.other", "다른 앱"}} {
		t.Run(name, func(t *testing.T) {
			j := macJob(t)
			if err := (macApp{}).prepare(ctx, j, fakeDMG(t, c[0], c[1])); err == nil || !strings.Contains(err.Error(), c[2]) {
				t.Fatalf("다른 이유이거나 받아들였다: %v", err)
			}
			if out, _ := exec.Command("/sbin/mount").Output(); strings.Contains(string(out), j.Work) {
				t.Fatal("dmg를 떼지 않았다")
			}
		})
	}
	t.Run("망가진 dmg", func(t *testing.T) {
		j := macJob(t)
		bad := filepath.Join(j.Work, "Cera.dmg")
		if err := os.WriteFile(bad, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if (macApp{}).prepare(ctx, j, bad) == nil || installed(*j) != "0.9.0" {
			t.Fatal("받아들였다")
		}
	})
	t.Run("준비한 뒤 바뀐 앱", func(t *testing.T) {
		j := macJob(t)
		if err := (macApp{}).prepare(ctx, j, fakeDMG(t, "1.0.0", "com.test.cera")); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(j.Staged, "Contents", "MacOS", "cera-app"), []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		if (macApp{}).apply(ctx, *j) == nil || installed(*j) != "0.9.0" {
			t.Fatal("손상된 앱으로 바꿨다")
		}
	})
}

func TestMacTargetRefusesUnusableLocations(t *testing.T) {
	dir := t.TempDir()
	if _, err := (macApp{}).target(filepath.Join(dir, "missing")); err == nil {
		t.Error("없는 파일")
	}
	bare := filepath.Join(dir, "cera-app")
	if err := os.WriteFile(bare, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := (macApp{}).target(bare); err == nil {
		t.Error("앱 묶음이 아닌 파일")
	}
	locked := filepath.Join(dir, "locked")
	if err := os.Mkdir(locked, 0o755); err != nil {
		t.Fatal(err)
	}
	app := fakeApp(t, locked, "0.9.0", "com.test.cera")
	if err := os.Chmod(locked, 0o555); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(locked, 0o755)
	if _, err := (macApp{}).target(filepath.Join(app, "Contents", "MacOS", "cera-app")); err == nil && os.Getuid() != 0 {
		t.Error("쓸 수 없는 폴더")
	}
}

func TestListsApp(t *testing.T) {
	const exe = "/Applications/Cera.app/Contents/MacOS/cera-app"
	ps := "    1 /sbin/launchd\n  120 " + exe + "\n"
	if !listsApp(ps, exe, 5) || listsApp(ps, exe, 120) || listsApp("7 "+exe+"-x\n", exe, 5) {
		t.Fatal("다른 창 찾기가 틀렸다")
	}
}
