package daemon

import (
	"sync"

	"github.com/wlsdn020416/cera/internal/api"
)

// longCalls는 끝날 때까지 실행·작업 기록에 보이지 않는 요청과, 그동안 설치를 막는 이유다.
var longCalls = map[string]string{
	"goal.chat":      "답변을 기다리는 중입니다",
	"goal.design":    "단계를 나누는 중입니다",
	"plan.create":    "계획을 세우는 중입니다",
	"stage.plan":     "계획을 세우는 중입니다",
	"plan.accept":    "실행을 시작하는 중입니다",
	"run.start":      "실행을 시작하는 중입니다",
	"run.land":       "결과를 합치는 중입니다",
	"run.sync":       "최신 내용을 받아오는 중입니다",
	"run.sync_abort": "최신 내용 받아오기를 취소하는 중입니다",
	"task.decide":    "승인·반려를 처리하는 중입니다",
	"task.retry":     "작업을 다시 시작하는 중입니다",
	"task.switch":    "에이전트를 전환하는 중입니다",
}

// Gate는 진행 중인 긴 요청을 세고, 업데이트를 설치하려고 끄기 직전에는 새 요청을 막는다.
// 앱은 자기 창의 요청에, 데몬은 CLI를 포함한 모든 요청에 쓴다.
type Gate struct {
	mu     sync.Mutex
	active map[string]int
	locked bool
}

// Begin은 요청 하나를 시작한다. 끝나면 end를 부른다.
func (g *Gate) Begin(method string) (end func(), err error) {
	if _, ok := longCalls[method]; !ok {
		return func() {}, nil
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.locked {
		return nil, api.Errorf("updating", "업데이트를 설치하고 있습니다")
	}
	if g.active == nil {
		g.active = map[string]int{}
	}
	g.active[method]++
	return func() {
		g.mu.Lock()
		g.active[method]--
		g.mu.Unlock()
	}, nil
}

// Busy는 진행 중인 요청의 설명이다. 없으면 "".
func (g *Gate) Busy() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.busyLocked()
}

func (g *Gate) busyLocked() string {
	for method, n := range g.active {
		if n > 0 {
			return longCalls[method]
		}
	}
	return ""
}

// Lock은 진행 중인 요청이 없을 때만 새 요청을 막는다. 막지 못했으면 이유를 돌려준다.
func (g *Gate) Lock() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.locked {
		return "업데이트를 설치하고 있습니다"
	}
	why := g.busyLocked()
	g.locked = why == ""
	return why
}

// Unlock은 Lock을 푼다.
func (g *Gate) Unlock() {
	g.mu.Lock()
	g.locked = false
	g.mu.Unlock()
}
