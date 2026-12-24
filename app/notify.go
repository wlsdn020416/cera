package main

import (
	"sync"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// Windows 알림. 처음 켤 때 Wails가 알림 등록을 HKCU 레지스트리에 쓴다(알림을 누르면 Cera를 앞으로 가져오기 위한
// 표준 등록). 그래서 사람이 설정 창에서 켰을 때만 초기화한다(화면 쪽 notify.ts가 켜짐 여부를 기억한다).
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

// EnableNotifications는 알림을 켠다(설정 창에서 켤 때). 확인용 알림을 하나 보낸다.
func (a *App) EnableNotifications() error {
	if err := a.initNotify(); err != nil {
		return err
	}
	return runtime.SendNotification(a.ctx, runtime.NotificationOptions{ID: "cera-enabled", Title: "Cera 알림을 켰습니다", Body: "작업자가 답을 기다리거나 확인이 필요하면 여기로 알려 드립니다."})
}

// Notify는 Windows 알림을 하나 보낸다. 켜졌는지는 화면 쪽이 판단한다.
func (a *App) Notify(id, title, body string) error {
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
