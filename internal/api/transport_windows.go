package api

import (
	"context"
	"net"
	"os"
	"strings"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
)

// DefaultPath는 데몬 API의 named pipe 경로다. CERA_SOCKET으로 바꿀 수 있다(시험용).
func DefaultPath() string {
	if p := os.Getenv("CERA_SOCKET"); p != "" {
		return p
	}
	user := strings.NewReplacer(`\`, "-", " ", "-").Replace(os.Getenv("USERNAME"))
	if user == "" {
		user = "default"
	}
	return `\\.\pipe\cera-` + user
}

// Listen은 현재 사용자만 접근할 수 있는 named pipe를 연다. TCP 포트는 열지 않는다.
func Listen(path string) (net.Listener, error) {
	sddl := "D:P(A;;GA;;;OW)"
	if sid, err := currentUserSID(); err == nil {
		sddl = "D:P(A;;GA;;;" + sid + ")"
	}
	return winio.ListenPipe(path, &winio.PipeConfig{SecurityDescriptor: sddl, MessageMode: false, InputBufferSize: 64 << 10, OutputBufferSize: 64 << 10})
}

// DialConn은 데몬 pipe에 연결한다.
func DialConn(ctx context.Context, path string) (net.Conn, error) {
	return winio.DialPipeContext(ctx, path)
}

func currentUserSID() (string, error) {
	tok := windows.GetCurrentProcessToken()
	u, err := tok.GetTokenUser()
	if err != nil {
		return "", err
	}
	return u.User.Sid.String(), nil
}
