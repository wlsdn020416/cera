package hc

import (
	"bytes"
	"context"
	"os"
	"runtime"
	"testing"
	"time"
)

// 실제 hc로 하는 시험. CERA_HC_IT=1일 때만 돈다.
// 숨김 터미널(Herdr 화면 라벨 없음)을 하나 띄웠다가 지우므로 사용자의 터미널은 건드리지 않는다.
// CERA_HC_SESSION을 주면 그 hc 세션을 쓴다.
func TestIntegrationRealHC(t *testing.T) {
	if os.Getenv("CERA_HC_IT") != "1" {
		t.Skip("set CERA_HC_IT=1 to run against a real hc")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	c, err := Dial(ctx, Options{Session: os.Getenv("CERA_HC_SESSION")})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	t.Logf("core %s, features %v", c.Hello().Version, c.Hello().Features)

	argv := []string{"sh"}
	if runtime.GOOS == "windows" {
		argv = []string{"powershell", "-NoLogo", "-NoProfile"}
	}
	term, err := c.Run(ctx, RunSpec{Argv: argv, Name: "cera-it", Labels: map[string]string{"cera.test": "1"}})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("started %s", term.Address)
	defer func() {
		cctx, ccancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer ccancel()
		_ = c.Kill(cctx, term.Address)
		time.Sleep(300 * time.Millisecond)
		if err := c.Rm(cctx, term.Address); err != nil {
			t.Logf("rm: %v", err)
		}
	}()

	ev, snap, err := c.Subscribe(ctx, map[string]any{"terminal": term.Address})
	if err != nil {
		t.Fatal(err)
	}
	defer ev.Close()
	if len(snap.Terminals) != 1 {
		t.Fatalf("snapshot terminals = %d", len(snap.Terminals))
	}

	st, err := c.Attach(ctx, term.Address, 20)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if st.Terminal.Cols == 0 {
		t.Fatalf("attach terminal = %+v", st.Terminal)
	}

	r, err := c.Send(ctx, term.Address, "echo cera-it-ok", SendOpt{})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("send started=%v turn=%d", r.Started, r.Turn)

	var seen bytes.Buffer
	for !bytes.Contains(seen.Bytes(), []byte("cera-it-ok\r\n")) && !bytes.Contains(seen.Bytes(), []byte("cera-it-ok\n")) {
		b, err := st.Next(ctx)
		if err != nil {
			t.Fatalf("stream: %v (seen %d bytes)", err, seen.Len())
		}
		seen.Write(b)
	}
	t.Logf("stream ok, %d bytes", seen.Len())

	list, err := c.List(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, x := range list {
		found = found || x.Address == term.Address
	}
	if !found {
		t.Fatalf("%s not in list", term.Address)
	}
}
