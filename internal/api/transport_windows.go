package api

import (
	"context"
	"errors"
	"fmt"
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
	sid, err := currentUserSID()
	if err != nil {
		return ""
	}
	return `\\.\pipe\cera-` + sid
}

func localPipe(path string) bool {
	return strings.HasPrefix(strings.ToLower(path), `\\.\pipe\`)
}

// Listen은 현재 사용자만 접근할 수 있는 로컬 named pipe를 연다.
func Listen(path string) (net.Listener, error) {
	sid, err := currentUserSID()
	if err != nil {
		return nil, err
	}
	if !localPipe(path) {
		return nil, fmt.Errorf("expected local named pipe: %q", path)
	}
	sddl := "D:P(A;;GA;;;" + sid + ")"
	return winio.ListenPipe(path, &winio.PipeConfig{SecurityDescriptor: sddl, MessageMode: false, InputBufferSize: 64 << 10, OutputBufferSize: 64 << 10})
}

// DialConn은 데몬 pipe에 연결한다.
func DialConn(ctx context.Context, path string) (net.Conn, error) {
	sid, err := currentUserSID()
	if err != nil {
		return nil, err
	}
	if !localPipe(path) {
		return nil, fmt.Errorf("expected local named pipe: %q", path)
	}
	nc, err := winio.DialPipeContext(ctx, path)
	if errors.Is(err, windows.ERROR_FILE_NOT_FOUND) {
		return nil, fmt.Errorf("%w: %w", ErrNotRunning, err)
	}
	if err != nil {
		return nil, err
	}
	if err := checkPipeOwner(nc, sid); err != nil {
		nc.Close()
		return nil, fmt.Errorf("verify pipe server %s: %w", path, err)
	}
	return nc, nil
}

func checkPipeOwner(nc net.Conn, want string) error {
	f, ok := nc.(interface{ Fd() uintptr })
	if !ok {
		return errors.New("pipe handle unavailable")
	}
	var pid uint32
	if err := windows.GetNamedPipeServerProcessId(windows.Handle(f.Fd()), &pid); err != nil {
		return err
	}
	proc, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(proc)
	var token windows.Token
	if err := windows.OpenProcessToken(proc, windows.TOKEN_QUERY, &token); err != nil {
		return err
	}
	defer token.Close()
	user, err := token.GetTokenUser()
	if err != nil {
		return err
	}
	if user.User.Sid.String() != want {
		return fmt.Errorf("pipe server PID %d belongs to another user: %w", pid, os.ErrPermission)
	}
	return nil
}

func currentUserSID() (string, error) {
	tok := windows.GetCurrentProcessToken()
	u, err := tok.GetTokenUser()
	if err != nil {
		return "", err
	}
	return u.User.Sid.String(), nil
}
