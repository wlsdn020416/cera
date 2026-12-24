package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"

	"github.com/wailsapp/wails/v2/pkg/runtime"
	"github.com/wlsdn020416/cera/internal/daemon"
)

// Windows 알림. 처음 켤 때 Wails가 알림 등록을 HKCU 레지스트리에 쓴다(알림을 누르면 Cera를 앞으로 가져오기 위한
// 표준 등록). 그래서 사람이 설정 창에서 켰을 때만 초기화한다. 켜짐 여부는 %AppData%\cera\app.json에 둔다
// (창이 여러 개여도 같은 값을 본다).
type notifier struct {
	mu    sync.Mutex
	ready bool
}

func (a *App) initNotify() error {
	a.notes.mu.Lock()
	defer a.notes.mu.Unlock()
	if a.notes.ready {
		return nil
	}
	if err := runtime.InitializeNotifications(a.ctx); err != nil {
		return err
	}
	runtime.OnNotificationResponse(a.ctx, func(r runtime.NotificationResult) {
		a.bringToFront()
		runtime.EventsEmit(a.ctx, "cera:notification", r.Response.ID)
	})
	a.notes.ready = true
	return nil
}

type appSettings struct {
	Notifications bool `json:"notifications"`
}

func appSettingsFile() string { return filepath.Join(daemon.DefaultHome(), "app.json") }

func loadAppSettings() appSettings {
	var s appSettings
	if b, err := os.ReadFile(appSettingsFile()); err == nil {
		_ = json.Unmarshal(b, &s)
	}
	return s
}

// NotificationsEnabled는 Windows 알림이 켜져 있는지다.
func (a *App) NotificationsEnabled() bool { return loadAppSettings().Notifications }

// SetNotifications는 알림을 켜고 끈다(설정 창). 켤 때 등록하고 확인용 알림을 하나 보낸다.
func (a *App) SetNotifications(on bool) error {
	if on {
		if err := a.initNotify(); err != nil {
			return err
		}
	}
	s := loadAppSettings()
	s.Notifications = on
	b, _ := json.MarshalIndent(s, "", "  ")
	if err := os.MkdirAll(filepath.Dir(appSettingsFile()), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(appSettingsFile(), b, 0o644); err != nil {
		return err
	}
	if !on {
		return nil
	}
	return runtime.SendNotification(a.ctx, runtime.NotificationOptions{ID: "cera-enabled", Title: "Cera 알림을 켰습니다", Body: "작업자가 답을 기다리거나 확인이 필요하면 여기로 알려 드립니다."})
}

// Notify는 Windows 알림을 하나 보낸다. 꺼져 있으면 아무것도 하지 않는다(등록도 하지 않는다).
func (a *App) Notify(id, title, body string) error {
	if !loadAppSettings().Notifications {
		return nil
	}
	if err := a.initNotify(); err != nil {
		return err
	}
	return runtime.SendNotification(a.ctx, runtime.NotificationOptions{ID: id, Title: title, Body: body})
}

// bringToFront는 창을 보이게 하고 맨 앞으로 가져온다(알림을 눌렀을 때).
func (a *App) bringToFront() {
	runtime.WindowUnminimise(a.ctx)
	runtime.WindowShow(a.ctx)
	runtime.WindowSetAlwaysOnTop(a.ctx, true)
	runtime.WindowSetAlwaysOnTop(a.ctx, false)
}
