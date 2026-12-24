//go:build !windows

package api

import (
	"context"
	"net"
	"os"
	"path/filepath"
)

// DefaultPath는 데몬 API의 Unix 소켓 경로다. CERA_SOCKET으로 바꿀 수 있다(시험용).
func DefaultPath() string {
	if p := os.Getenv("CERA_SOCKET"); p != "" {
		return p
	}
	if d := os.Getenv("XDG_RUNTIME_DIR"); d != "" {
		return filepath.Join(d, "cera.sock")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".cera", "cera.sock")
}

// Listen은 소유자만 읽고 쓸 수 있는 Unix 소켓을 연다. 남아 있는 옛 소켓 파일은 지운다.
func Listen(path string) (net.Listener, error) {
	_ = os.MkdirAll(filepath.Dir(path), 0o700)
	if c, err := net.Dial("unix", path); err == nil {
		c.Close()
		return nil, &net.OpError{Op: "listen", Net: "unix", Err: os.ErrExist}
	}
	_ = os.Remove(path)
	l, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	_ = os.Chmod(path, 0o600)
	return l, nil
}

// DialConn은 데몬 소켓에 연결한다.
func DialConn(ctx context.Context, path string) (net.Conn, error) {
	var d net.Dialer
	return d.DialContext(ctx, "unix", path)
}
