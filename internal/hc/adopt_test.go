package hc

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"testing"
	"time"
)

// 읽기 루프 없이 프레임 처리만 시험하는 클라이언트.
func bareClient() *Client {
	pr, _ := io.Pipe() // 읽기 루프는 영원히 기다린다
	return newClient(pr, io.Discard)
}

func seqFrame(ch uint32, n uint32) Frame {
	return Frame{Channel: ch, Kind: KindData, Payload: binary.LittleEndian.AppendUint32(nil, n)}
}

// 응답 전에 온 데이터를 넘기는 동안 새 데이터가 계속 와도 도착 순서가 그대로여야 한다.
func TestAdoptKeepsOrderUnderConcurrentFrames(t *testing.T) {
	const early, live = 200, 200
	for round := 0; round < 200; round++ {
		c := bareClient()
		ch := uint32(7)
		for i := uint32(0); i < early; i++ {
			c.handleFrame(seqFrame(ch, i))
		}
		s := &Stream{Channel: ch, q: newQueue[[]byte](), c: c}
		done := make(chan struct{})
		go func() { // 읽기 루프 역할: 한 고루틴이 순서대로 넣는다
			for i := uint32(early); i < early+live; i++ {
				c.handleFrame(seqFrame(ch, i))
			}
			close(done)
		}()
		c.adoptStream(s)
		<-done
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		for want := uint32(0); want < early+live; want++ {
			b, err := s.q.next(ctx)
			if err != nil {
				t.Fatalf("round %d: next: %v", round, err)
			}
			if got := binary.LittleEndian.Uint32(b); got != want {
				t.Fatalf("round %d: got %d, want %d", round, got, want)
			}
		}
		cancel()
	}
}

// 채널 등록 전에 CLOSE가 오면, 앞의 데이터를 다 넘긴 뒤 스트림이 끝나야 한다(무한 대기 금지).
func TestAdoptAfterEarlyClose(t *testing.T) {
	c := bareClient()
	ch := uint32(9)
	c.handleFrame(seqFrame(ch, 1))
	c.handleFrame(Frame{Channel: ch, Kind: KindClose})
	s := &Stream{Channel: ch, q: newQueue[[]byte](), c: c}
	c.adoptStream(s)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	b, err := s.q.next(ctx)
	if err != nil || binary.LittleEndian.Uint32(b) != 1 {
		t.Fatalf("first = %v, %v", b, err)
	}
	if _, err := s.q.next(ctx); !errors.Is(err, io.EOF) {
		t.Fatalf("after close err = %v, want EOF", err)
	}
	c.mu.Lock()
	_, registered := c.streams[ch]
	c.mu.Unlock()
	if registered {
		t.Fatal("closed channel must not stay registered")
	}

	// 이벤트 채널도 같다.
	e := &Events{Channel: 11, q: newQueue[Notice](), c: c}
	c.handleFrame(Frame{Channel: 11, Kind: KindClose})
	c.adoptEvents(e)
	if _, err := e.q.next(ctx); !errors.Is(err, io.EOF) {
		t.Fatalf("events after close err = %v", err)
	}
}
