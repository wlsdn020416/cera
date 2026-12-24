package engine

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func TestWindowsCheckKillsChild(t *testing.T) {
	dir := t.TempDir()
	script := "[IO.File]::WriteAllText('child.pid', [string]$PID); Start-Sleep -Seconds 20\r\n"
	if err := os.WriteFile(filepath.Join(dir, "child.txt"), []byte(script), 0600); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	out, ok, err := runCheck(t.Context(), dir, "powershell.exe -NoProfile -NonInteractive -Command - < child.txt", 3*time.Second)
	if ok || err == nil || !strings.Contains(err.Error(), "시간 초과") || time.Since(start) > 10*time.Second {
		t.Fatal(out, ok, err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "child.pid"))
	if err != nil {
		t.Fatal(err, out)
	}
	pid, err := strconv.Atoi(string(b))
	if err != nil {
		t.Fatal(err)
	}
	h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err == windows.ERROR_INVALID_PARAMETER {
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(h)
	if result, err := windows.WaitForSingleObject(h, 1000); err != nil || result != windows.WAIT_OBJECT_0 {
		t.Fatalf("child still running: %d, %v", result, err)
	}
}
