import { OpenTerminal } from '../wailsjs/go/main/App'
import { errorText } from './bridge'
import { byId } from './ui'

// 터미널 줄: 고른 작업자·세션의 이름과 "터미널 열기". 화면은 앱 안에 그리지 않고
// 진짜 터미널 창(Windows Terminal)을 열어 같은 hc 터미널에 붙인다. 창을 닫아도 에이전트는 계속 돈다.
export function terminalBar() {
  const watching = byId('watching')
  const openers = [byId<HTMLButtonElement>('open-terminal'), byId<HTMLButtonElement>('show-terminal')]
  let address = ''
  let label = ''

  async function open() {
    if (!address) return
    try {
      await OpenTerminal(address, label)
    } catch (e) {
      window.dispatchEvent(new CustomEvent('cera:notice', { detail: '터미널 열기 실패 · ' + errorText(e) }))
    }
  }
  for (const b of openers) b.onclick = () => void open()

  return {
    open,
    // 터미널이 아직 없거나(배정 전) 정리됐으면 note를 보여 준다.
    select(next?: string, name?: string, note?: string) {
      address = next || ''
      label = name || ''
      watching.textContent = address ? label : note || '작업자나 터미널을 고르면 터미널 창으로 열 수 있습니다.'
      watching.title = watching.textContent
      for (const b of openers) b.disabled = !address
    },
  }
}
