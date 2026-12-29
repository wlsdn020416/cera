package engine

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// WorktreeSetup은 작업자·검사 worktree를 만든 뒤 할 준비다. worktree에는 git에 올라간 파일만 있으므로
// git에 없는 빌드 준비물(node_modules, 생성 코드, 빌드 결과 자리)을 여기서 채운다. .cera/config.json의 "worktree".
//
//	"worktree": {
//	  "links": ["app/frontend/node_modules"],
//	  "run":   ["cd app && wails generate module"]
//	}
type WorktreeSetup struct {
	// Links: 원본 폴더의 이 경로(프로젝트 기준 상대 경로)를 worktree의 같은 자리에 연결한다.
	// 폴더는 Windows에서 junction, 그 밖에서는 symlink로 연결하고(내려받지 않고 바로 쓴다), 파일은 복사한다.
	Links []string `json:"links"`
	// Run: 연결한 뒤 worktree 안에서 차례로 실행할 명령. 검사 명령과 같은 셸(Windows cmd, 그 밖 sh)로 돈다.
	Run []string `json:"run"`
}

func (s WorktreeSetup) empty() bool { return len(s.Links) == 0 && len(s.Run) == 0 }

func (s WorktreeSetup) hash() string {
	b, _ := json.Marshal(s)
	return fmt.Sprintf("%x", sha256.Sum256(b))
}

// cleanLink는 links 항목을 프로젝트 안의 상대 경로로 확인한다.
func cleanLink(p string) (string, error) {
	c := filepath.Clean(filepath.FromSlash(p))
	// 다른 OS에서 작성한 설정도 드라이브 경로로 연결하지 않는다.
	drive := len(c) >= 2 && c[1] == ':' && (c[0] >= 'A' && c[0] <= 'Z' || c[0] >= 'a' && c[0] <= 'z')
	if drive || c == "." || filepath.IsAbs(c) || strings.HasPrefix(c, string(filepath.Separator)) || filepath.VolumeName(c) != "" || c == ".." || strings.HasPrefix(c, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("worktree.links %q: 프로젝트 안의 상대 경로여야 합니다", p)
	}
	if first := strings.Split(c, string(filepath.Separator))[0]; first == ".git" || first == ".cera" {
		return "", fmt.Errorf("worktree.links %q: .git, .cera는 연결할 수 없습니다", p)
	}
	return c, nil
}

// prepareWorktree는 worktree에 준비를 적용한다. 같은 worktree에 같은 설정은 한 번만 한다(데몬을 다시 켜면 다시 한다).
// 실패하면 무엇이 안 됐는지 오류로 돌려준다(배정 실패 사유로 화면에 보인다).
func (e *Engine) prepareWorktree(ctx context.Context, dir string) error {
	setup := e.cfg.Worktree
	if setup.empty() {
		return nil
	}
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(e.cfg.Root, dir)
	}
	key := setup.hash()
	e.prepMu.Lock()
	done := e.prepared[dir] == key
	e.prepMu.Unlock()
	if done {
		return nil
	}
	for _, l := range setup.Links {
		rel, err := cleanLink(l)
		if err != nil {
			return err
		}
		if err := linkPath(filepath.Join(e.cfg.Root, rel), filepath.Join(dir, rel)); err != nil {
			return fmt.Errorf("worktree 준비(%s): %w", l, err)
		}
	}
	timeout := time.Duration(e.cfg.CheckTimeoutSec) * time.Second
	if timeout <= 0 {
		timeout = 10 * time.Minute
	}
	for _, line := range setup.Run {
		out, ok, err := e.runChecks(ctx, dir, line, timeout)
		if !ok {
			if err == nil {
				err = fmt.Errorf("실패")
			}
			return fmt.Errorf("worktree 준비 명령 %q: %v\n%s", line, err, tail(out, 1500))
		}
	}
	e.prepMu.Lock()
	e.prepared[dir] = key
	e.prepMu.Unlock()
	return nil
}

// unlinkWorktree는 worktree를 지우기 전에 연결(junction·symlink)만 떼어 낸다.
// 연결된 채로 지우면 도구에 따라 원본 폴더의 내용까지 지울 수 있다. 연결이 아닌 진짜 폴더·파일은 건드리지 않는다.
func (e *Engine) unlinkWorktree(dir string) {
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(e.cfg.Root, dir)
	}
	e.prepMu.Lock()
	delete(e.prepared, dir)
	e.prepMu.Unlock()
	for _, l := range e.cfg.Worktree.Links {
		rel, err := cleanLink(l)
		if err != nil {
			continue
		}
		p := filepath.Join(dir, rel)
		if isLink(p) {
			if err := os.Remove(p); err != nil {
				e.log.Printf("unlink %s: %v", p, err)
			}
		}
	}
}

// removeWorktree는 연결을 먼저 떼고 worktree를 지운다.
func (e *Engine) removeWorktree(ctx context.Context, dir string, force bool) error {
	e.unlinkWorktree(dir)
	return e.git.RemoveWorktree(ctx, dir, force)
}

func isLink(p string) bool {
	fi, err := os.Lstat(p)
	return err == nil && fi.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0
}

func linkPath(src, dst string) error {
	if _, err := os.Lstat(dst); err == nil {
		return nil // 이미 있다(연결했거나 git에 올라간 파일)
	}
	fi, err := os.Stat(src)
	if err != nil {
		return fmt.Errorf("원본에 없습니다: %s", src)
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
		return err
	}
	if !fi.IsDir() {
		return copyFile(src, dst)
	}
	if runtime.GOOS == "windows" {
		// junction은 관리자 권한·개발자 모드 없이 만들 수 있다.
		cmd := exec.Command("cmd", "/C", "mklink", "/J", dst, src)
		hideConsole(cmd)
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("junction: %v %s", err, strings.TrimSpace(string(out)))
		}
		return nil
	}
	return os.Symlink(src, dst)
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}
