package store

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
)

func TestOpenMigrateEventsAndRequests(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if v, _ := s.Version(); v != len(migrations) {
		t.Fatalf("version = %d", v)
	}
	e1, err := s.AppendEvent(ctx, Event{Source: "engine", Type: "state", Key: "run:1/task:1/attempt:0", Data: json.RawMessage(`{"to":"ready"}`)})
	if err != nil {
		t.Fatal(err)
	}
	e2, _ := s.AppendEvent(ctx, Event{Source: "hc", Type: "status"})
	if e2.Seq != e1.Seq+1 {
		t.Fatalf("seq %d then %d", e1.Seq, e2.Seq)
	}
	got, err := s.EventsSince(ctx, e1.Seq-1, 10)
	if err != nil || len(got) != 2 || got[0].Key == "" || string(got[1].Data) != "{}" {
		t.Fatalf("events = %+v, %v", got, err)
	}

	// 멱등성: 같은 키는 한 번만 저장되고, 앞의 응답을 찾을 수 있다.
	if err := s.SaveRequest(ctx, "k1", "task.send", map[string]string{"delivered": "started"}); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveRequest(ctx, "k1", "task.send", map[string]string{"delivered": "other"}); !errors.Is(err, ErrDuplicate) {
		t.Fatalf("second save err = %v", err)
	}
	resp, ok, err := s.Request(ctx, "k1")
	if err != nil || !ok || string(resp) != `{"delivered":"started"}` {
		t.Fatalf("request = %s %v %v", resp, ok, err)
	}
	s.Close()

	// 다시 열어도 이전이 다시 돌지 않고 기록이 남아 있다.
	s2, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	if last, _ := s2.LastSeq(ctx); last != e2.Seq {
		t.Fatalf("last seq = %d", last)
	}
}
