package hc

import (
	"context"
	"sync"
)

// queue는 받는 쪽이 꺼낼 때까지 값을 쌓아 두는 무한 대기열이다.
// 읽기 루프가 느린 소비자 때문에 막히지 않게 한다. 터미널 스트림은 CREDIT을
// 꺼낼 때 돌려주므로, 실제로 쌓이는 양은 hc의 흐름 제어 창(256 KiB) 안으로 제한된다.
type queue[T any] struct {
	mu     sync.Mutex
	items  []T
	notify chan struct{}
	closed bool
	err    error
}

func newQueue[T any]() *queue[T] { return &queue[T]{notify: make(chan struct{}, 1)} }

func (q *queue[T]) push(v T) {
	q.mu.Lock()
	if !q.closed {
		q.items = append(q.items, v)
	}
	q.mu.Unlock()
	q.wake()
}

func (q *queue[T]) close(err error) {
	q.mu.Lock()
	if !q.closed {
		q.closed, q.err = true, err
	}
	q.mu.Unlock()
	q.wake()
}

func (q *queue[T]) wake() {
	select {
	case q.notify <- struct{}{}:
	default:
	}
}

// next는 값 하나를 꺼낸다. 닫혔고 남은 값이 없으면 닫힌 이유(없으면 ErrClosed)를 돌려준다.
func (q *queue[T]) next(ctx context.Context) (T, error) {
	var zero T
	for {
		q.mu.Lock()
		if len(q.items) > 0 {
			v := q.items[0]
			q.items[0] = zero
			q.items = q.items[1:]
			q.mu.Unlock()
			return v, nil
		}
		if q.closed {
			err := q.err
			q.mu.Unlock()
			if err == nil {
				err = ErrClosed
			}
			return zero, err
		}
		q.mu.Unlock()
		select {
		case <-q.notify:
		case <-ctx.Done():
			return zero, ctx.Err()
		}
	}
}
