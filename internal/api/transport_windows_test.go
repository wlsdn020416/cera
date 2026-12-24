package api

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"
)

func TestPipeOwnerAndOverride(t *testing.T) {
	t.Setenv("CERA_SOCKET", "")
	sid, err := currentUserSID()
	if err != nil || DefaultPath() != `\\.\pipe\cera-`+sid {
		t.Fatalf("default %q, SID %q: %v", DefaultPath(), sid, err)
	}
	path := testPath(t)
	t.Setenv("CERA_SOCKET", path)
	l, err := Listen(path)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	done := t.Context().Done()
	go func() {
		if c, err := l.Accept(); err == nil {
			<-done
			c.Close()
		}
	}()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	c, err := DialConn(ctx, DefaultPath())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err := checkPipeOwner(c, "S-1-0-0"); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("wrong SID: %v", err)
	}
}
