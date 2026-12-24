//go:build !windows

package api

import (
	"net"
	"os"
	"sync"
	"testing"
)

func TestSocketRaceAndStaleRecovery(t *testing.T) {
	path := testPath(t)
	stale, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	stale.SetUnlinkOnClose(false)
	stale.Close()
	start := make(chan struct{})
	var wg sync.WaitGroup
	listeners := make(chan net.Listener, 10)
	for range cap(listeners) {
		wg.Go(func() {
			<-start
			if l, err := Listen(path); err == nil {
				listeners <- l
			}
		})
	}
	close(start)
	wg.Wait()
	close(listeners)
	count := len(listeners)
	for l := range listeners {
		defer l.Close()
	}
	if count != 1 {
		t.Fatalf("%d listeners", count)
	}
	c, err := DialConn(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	c.Close()
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
}
