import { OpenTerminal } from '../wailsjs/go/main/App'
import { errorText } from './bridge'
import { byId } from './ui'

// 터미널 줄: 고른 작업자·세션의 이름과 "터미널 열기". 화면은 앱 안에 그리지 않고
// 진짜 터미널 창(Windows Terminal)을 열어 같은 hc 터미널에 붙인다. 창을 닫아도 에이전트는 계속 돈다.
export function terminalBar() {
  const watching = byId('watching')
  const opener = byId<HTMLButtonElement>('open-terminal')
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
  opener.onclick = () => void open()

  return {
    // 터미널이 아직 없거나(배정 전) 정리됐으면 note를 보여 준다.
    select(next?: string, name?: string, note?: string) {
      address = next || ''
      label = name || ''
      watching.textContent = address ? '' : note || '' // 이름은 바로 위 선택 상자에 보인다
      watching.title = watching.textContent
      opener.disabled = !address
    },
  }
}
