package engine

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/wlsdn020416/cera/internal/store"
)

func (e *Engine) current(ctx context.Context, t store.TaskRow) bool {
	now, err := e.st.Task(ctx, t.ID)
	return err == nil && now.State == t.State && now.Attempt == t.Attempt
}

func (e *Engine) completedReport(ctx context.Context, t store.TaskRow) (store.Report, error) {
	r, err := e.st.TaskReport(ctx, t, false)
	if err == nil && r.Commit == "" {
		err = errors.New("완료 보고에 커밋 SHA가 없습니다")
	}
	return r, err
}

func (e *Engine) runTaskCheck(ctx context.Context, t store.TaskRow) {
	if !e.current(ctx, t) || !in(t.State, StReported, StTesting) {
		return
	}
	if t.State == StReported {
		nt, err := e.st.UpdateTask(ctx, t.ID, store.Change{From: []string{StReported}, Attempt: &t.Attempt, To: StTesting})
		if err != nil {
			return
		}
		t = nt
		e.notify()
	}
	r, err := e.completedReport(ctx, t)
	path := e.checkOutputPath(t)
	ok := true
	if err == nil && strings.TrimSpace(t.Check) != "" {
		ok, err = e.checkCommit(ctx, t, r.Commit, path)
	}
	if ctx.Err() != nil {
		return
	}
	c := store.Change{From: []string{StTesting}, Attempt: &t.Attempt, To: StTested, Set: map[string]any{"note": ""}, Data: map[string]any{"check": "pass", "commit": r.Commit, "output": path}}
	switch {
	case err != nil:
		c.To = StFailed
		c.Set["note"] = "검사 실행 오류: " + err.Error()
		c.Data = map[string]any{"error": err.Error()}
	case strings.TrimSpace(t.Check) == "":
		c.Set["note"] = "검사 명령 없음"
		c.Data = nil
	case !ok:
		c.Data = map[string]any{"check": "fail", "commit": r.Commit, "output": path}
		if t.Tries()+1 < e.cfg.MaxAttempts {
			e.mu.Lock()
			defer e.mu.Unlock()
			c.Type = "task.test_failed"
			if _, err := e.requestChanges(ctx, t, c, "test_failed", "완료 조건 검사가 실패했습니다. 출력: "+path); err != nil {
				e.log.Printf("task %d: %v", t.ID, err)
			}
			return
		}
		c.To = StFailed
		c.Set["note"] = fmt.Sprintf("검사 실패, 시도 한도(%d) 도달: %s", e.cfg.MaxAttempts, path)
	}
	if _, err := e.st.UpdateTask(ctx, t.ID, c); err != nil {
		e.log.Printf("check %d: %v", t.ID, err)
	}
}

func (e *Engine) checkCommit(ctx context.Context, t store.TaskRow, sha, path string) (bool, error) {
	env := os.Environ()
	sort.Strings(env)
	timeout := time.Duration(e.cfg.CheckTimeoutSec) * time.Second
	if timeout <= 0 {
		timeout = 10 * time.Minute
	}
	key := fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join([]string{sha, t.Check, runtime.GOOS, runtime.GOARCH, timeout.String(), strings.Join(env, "\x00")}, "\x00"))))
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return false, err
	}
	// 실패는 일시적일 수 있으므로 통과한 결과만 재사용한다(이미 저장된 실패 항목도 무시).
	cached, passed, err := e.st.CheckResult(ctx, key)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return false, err
	}
	if err == nil && passed {
		if b, err := os.ReadFile(cached); err == nil {
			return true, os.WriteFile(path, b, 0644)
		}
	}

	checkCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	dir, err := os.MkdirTemp(filepath.Dir(path), "work-")
	if err != nil {
		return false, err
	}
	if err := e.git.CheckWorktree(checkCtx, dir, sha); err != nil {
		_ = os.Remove(dir)
		return false, err
	}
	defer func() {
		cleanup, stop := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer stop()
		if err := e.removeWorktree(cleanup, dir, true); err != nil {
			e.log.Printf("remove check worktree %s: %v", dir, err)
		}
	}()
	if !e.current(checkCtx, t) {
		return false, store.ErrStale
	}
	if err := e.prepareWorktree(checkCtx, dir); err != nil {
		return false, err
	}
	output, passed, err := e.runChecks(checkCtx, dir, t.Check, timeout)
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	if checkCtx.Err() != nil {
		passed = false
		err = fmt.Errorf("검사 시간 초과(%s)", timeout)
	}
	if err != nil {
		passed = false
		output += "\n" + err.Error()
	}
	// 시도별 출력은 환경이 달라지면 덮어쓸 수 있으므로 캐시 파일은 키별로 보존한다.
	data := []byte("$ " + t.Check + "\n" + output)
	cached = filepath.Join(filepath.Dir(path), key+".txt")
	if err := os.WriteFile(cached, data, 0644); err != nil {
		return false, err
	}
	if err := e.st.SaveCheckResult(ctx, key, cached, passed); err != nil {
		return false, err
	}
	return passed, os.WriteFile(path, data, 0644)
}
