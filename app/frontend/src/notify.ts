import { NotificationsEnabled, Notify, SetNotifications } from '../wailsjs/go/main/App'

// Windows 알림. 기본은 꺼짐: 처음 켤 때 Windows에 Cera 알림을 등록하므로(HKCU) 사람이 설정 창에서 켠다.
// 켜짐 여부는 앱 쪽(%AppData%\cera\app.json)에 있다. 창을 보고 있을 때는 보내지 않는다(대화의 카드와 "확인 필요"로 충분하다).

export const notifyEnabled = () => NotificationsEnabled().catch(() => false)

export const setNotifyEnabled = (on: boolean) => SetNotifications(on)

const sent = new Set<string>()

export function notify(id: string, title: string, body: string) {
  if (document.hasFocus() || sent.has(id)) return
  sent.add(id)
  void Notify(id, title, body.length > 240 ? body.slice(0, 238) + '…' : body).catch(() => { /* 알림 실패는 조용히 넘긴다 */ })
}
