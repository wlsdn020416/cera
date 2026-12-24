package daemon

import "sync"

// recent는 최근 키 n개의 결과를 기억한다(전송 멱등성). 데몬이 다시 뜨면 비워진다.
// 작업(task) 단위 메시지는 이후 messages 표에 남겨 재시작 뒤에도 중복을 막는다.
type recent struct {
	mu    sync.Mutex
	n     int
	order []string
	m     map[string]SendResult
}

func newRecent(n int) *recent { return &recent{n: n, m: map[string]SendResult{}} }

func (r *recent) get(k string) (SendResult, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	v, ok := r.m[k]
	return v, ok
}

func (r *recent) put(k string, v SendResult) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.m[k]; !ok {
		r.order = append(r.order, k)
		if len(r.order) > r.n {
			delete(r.m, r.order[0])
			r.order = r.order[1:]
		}
	}
	r.m[k] = v
}
