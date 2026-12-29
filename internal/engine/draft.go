package engine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/wlsdn020416/cera/internal/store"
)

// PlanEdit은 초안 작업 하나에 대한 변경이다. task, other, depends_on은 모두 작업 ID다.
// update에서 생략한 필드는 유지하고 depends_on: []는 선행 작업을 모두 지운다.
// merge는 other를 task에 합치고 task의 작업자와 크기를 유지한다.
type PlanEdit struct {
	Check     *string `json:"check,omitempty"`
	Op        string  `json:"op"` // update | remove | merge
	Task      int64   `json:"task"`
	Other     int64   `json:"other,omitempty"`
	Title     *string `json:"title,omitempty"`
	Spec      *string `json:"spec,omitempty"`
	Size      *string `json:"size,omitempty"`
	Agent     *string `json:"agent,omitempty"`
	DependsOn []int64 `json:"depends_on"`
}

// EditPlan은 확정·시작과 같은 잠금 안에서 초안을 읽고 저장한다.
func (e *Engine) EditPlan(ctx context.Context, runID int64, edit PlanEdit) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	run, err := e.st.Run(ctx, runID)
	if errors.Is(err, store.ErrNotFound) {
		return errors.New("실행을 찾을 수 없습니다")
	}
	if err != nil {
		return err
	}
	if run.State != "draft" {
		return errors.New("확정 전인 초안만 편집할 수 있습니다")
	}
	tasks, err := e.st.RunTasks(ctx, runID)
	if err != nil {
		return err
	}
	tasks, removed, err := edit.apply(tasks)
	if err != nil {
		return err
	}
	if err := e.st.SaveDraft(ctx, runID, tasks, removed); err != nil {
		if errors.Is(err, store.ErrStale) {
			return errors.New("계획 상태가 바뀌어 편집할 수 없습니다")
		}
		return err
	}
	// DB가 원본이다. 지시 파일은 확정 시에도 다시 쓰므로 저장된 편집을 재시도하지 않는다.
	for _, t := range tasks {
		if t.ID == edit.Task {
			if err := e.writeSpec(t, e.language()); err != nil {
				e.log.Printf("작업 %d 지시 파일 갱신 실패: %v", t.ID, err)
			}
		}
	}
	if removed != 0 {
		if err := os.Remove(e.specPath(removed)); err != nil && !errors.Is(err, os.ErrNotExist) {
			e.log.Printf("작업 %d 지시 파일 삭제 실패: %v", removed, err)
		}
	}
	e.notify()
	return nil
}

func (p PlanEdit) apply(tasks []store.TaskRow) ([]store.TaskRow, int64, error) {
	i := slices.IndexFunc(tasks, func(t store.TaskRow) bool { return t.ID == p.Task })
	if i < 0 {
		return nil, 0, fmt.Errorf("초안에 해당 작업이 없습니다(작업 ID %d)", p.Task)
	}
	var replacement int64
	switch p.Op {
	case "update":
		return tasks, 0, p.update(&tasks[i])
	case "remove":
	case "merge":
		j := slices.IndexFunc(tasks, func(t store.TaskRow) bool { return t.ID == p.Other })
		if j < 0 || j == i {
			return nil, 0, errors.New("같은 초안에서 서로 다른 두 작업을 선택하세요")
		}
		if err := mergeDraftTask(&tasks[i], tasks[j]); err != nil {
			return nil, 0, err
		}
		replacement, i = p.Task, j
	default:
		return nil, 0, errors.New("알 수 없는 계획 편집 방식입니다")
	}

	removed := tasks[i].ID
	tasks = slices.Delete(tasks, i, i+1)
	for i, t := range tasks {
		deps := []int64{}
		for _, id := range t.DependsOn {
			if id == removed {
				id = replacement
			}
			if id != 0 && id != t.ID && !slices.Contains(deps, id) {
				deps = append(deps, id)
			}
		}
		tasks[i].DependsOn = deps
	}
	return tasks, removed, nil
}

func (p PlanEdit) update(t *store.TaskRow) error {
	if p.Check == nil && p.Title == nil && p.Spec == nil && p.Size == nil && p.Agent == nil && p.DependsOn == nil {
		return errors.New("수정할 항목을 지정하세요")
	}
	if p.Check != nil {
		if strings.ContainsRune(*p.Check, 0) {
			return errors.New("검사 명령에 NUL 문자를 사용할 수 없습니다")
		}
		t.Check = strings.TrimSpace(*p.Check)
	}
	if p.Title != nil {
		t.Title = strings.TrimSpace(*p.Title)
		if t.Title == "" {
			return errors.New("작업 제목을 입력하세요")
		}
	}
	if p.Spec != nil {
		if strings.TrimSpace(*p.Spec) == "" {
			return errors.New("작업 내용을 입력하세요")
		}
		t.SpecBody = p.Spec
	}
	if p.Size != nil {
		if !slices.Contains(store.Sizes, *p.Size) {
			return errors.New("작업 크기는 small, medium, large 중 하나여야 합니다")
		}
		t.Size = *p.Size
	}
	if p.Agent != nil {
		if !in(*p.Agent, "claude", "codex") {
			return errors.New("작업자는 claude 또는 codex여야 합니다")
		}
		t.Agent = *p.Agent
	}
	if p.DependsOn != nil {
		t.DependsOn = []int64{}
		for _, id := range p.DependsOn {
			if !slices.Contains(t.DependsOn, id) {
				t.DependsOn = append(t.DependsOn, id)
			}
		}
	}
	return nil
}

func mergeDraftTask(dst *store.TaskRow, src store.TaskRow) error {
	a, err := specBody(*dst)
	if err != nil {
		return err
	}
	b, err := specBody(src)
	if err != nil {
		return err
	}
	dst.Title += " + " + src.Title
	dst.SpecBody = new(a + "\n\n" + b)
	dst.DependsOn = append(dst.DependsOn, src.DependsOn...)
	if len(dst.Scope) == 0 || len(src.Scope) == 0 {
		dst.Scope = []string{} // 빈 범위는 제한 없음
	} else {
		for _, path := range src.Scope {
			if !slices.Contains(dst.Scope, path) {
				dst.Scope = append(dst.Scope, path)
			}
		}
	}
	if strings.TrimSpace(dst.Check) == "" {
		dst.Check = src.Check
	} else if strings.TrimSpace(src.Check) != "" && dst.Check != src.Check {
		dst.Check = "(" + dst.Check + ") && (" + src.Check + ")"
	}
	return nil
}
