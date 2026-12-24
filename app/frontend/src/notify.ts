import { EnableNotifications, Notify } from '../wailsjs/go/main/App'

// Windows 알림. 기본은 꺼짐: 처음 켤 때 Windows에 Cera 알림을 등록하므로(HKCU) 사람이 설정 창에서 켠다.
// 창을 보고 있을 때는 보내지 않는다(가운데 팝업으로 충분하다).
const key = 'cera:notify'

export function notifyEnabled() {
  try { return localStorage.getItem(key) === '1' } catch { return false }
}

export async function setNotifyEnabled(on: boolean) {
  if (on) await EnableNotifications()
  try { localStorage.setItem(key, on ? '1' : '0') } catch { /* 기억 못 해도 이번 실행에는 적용된다 */ }
}

const sent = new Set<string>()

export function notify(id: string, title: string, body: string) {
  if (!notifyEnabled() || document.hasFocus() || sent.has(id)) return
  sent.add(id)
  void Notify(id, title, body.length > 240 ? body.slice(0, 238) + '…' : body).catch(() => { /* 알림 실패는 조용히 넘긴다 */ })
}
