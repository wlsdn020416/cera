import { TerminalTail } from '../wailsjs/go/main/App'
import { words, type Words } from './i18n'
import { notify } from './notify'

// 앱(또는 CLI)에서 띄운 세션 터미널이 끝나면(예: 신뢰 창에서 종료) 마지막 화면을 알림으로 보여 주고
// 끝난 터미널을 정리한다. 사람이 "터미널 닫기"로 끝낸 것은 알리지 않는다.
export function sessionNotices() {
  const ended = new Set<string>()
  window.addEventListener('cera:session-closing', event => { ended.add((event as CustomEvent<string>).detail) })
  window.addEventListener('cera:session-ended', async event => {
    const { address, title } = (event as CustomEvent<{ address: string, title: string }>).detail
    if (ended.has(address)) return
    ended.add(address)
    let last = ''
    try { last = (await TerminalTail(address, true)).slice(-2).join(' · ') } catch { /* 이미 지워짐 */ }
    notify('ended:' + address, words().terminal.ended(title), last)
    const text: Words = m => m.terminal.ended(title) + (last ? ' — ' + last : '')
    window.dispatchEvent(new CustomEvent('cera:notice', { detail: { text, ms: 20000 } }))
  })
}
