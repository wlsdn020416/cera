import { OpenTerminal, StopSession } from '../wailsjs/go/main/App'
import { errorText } from './bridge'
import { say, type Messages, type Words } from './i18n'
import { byId } from './ui'

// 설정의 터미널 구역: 고른 작업자·세션의 터미널을 열거나, 앱에서 연 터미널을 닫는다. 화면은 앱 안에 그리지 않고
// 진짜 터미널 창을 열어 같은 hc 터미널에 붙인다. 창을 닫아도 에이전트는 계속 돈다.
export function terminalBar() {
  const watching = byId('watching')
  const error = byId('terminal-error')
  const opener = byId<HTMLButtonElement>('open-terminal')
  const closer = byId<HTMLButtonElement>('close-session')
  let address = ''
  let label = () => '' // 여는 창의 제목. 열 때의 언어로 만든다

  // 메인은 팝업에 가려지므로 오류를 두 곳에 모두 보인다.
  async function run(failed: (m: Messages, error: string) => string, action: () => Promise<void>) {
    if (!address) return
    say(error, '')
    try {
      await action()
    } catch (e) {
      const text: Words = m => failed(m, errorText(e))
      say(error, text)
      window.dispatchEvent(new CustomEvent('cera:notice', { detail: text }))
    }
  }
  opener.onclick = () => void run((m, e) => m.terminal.openFailed(e), () => OpenTerminal(address, label()))
  closer.onclick = async () => {
    closer.disabled = true
    window.dispatchEvent(new CustomEvent('cera:session-closing', { detail: address }))
    await run((m, e) => m.terminal.closeFailed(e), () => StopSession(address))
    closer.disabled = false
  }

  return {
    // 터미널이 아직 없거나(배정 전) 정리됐으면 note를 보여 준다. session이면 앱에서 연 터미널이라 닫을 수 있다.
    select(next?: string, name = () => '', note: Words | '' = '', session = false) {
      if ((next || '') !== address) say(error, '')
      address = next || ''
      label = name
      say(watching, address ? '' : note) // 이름은 바로 위 선택 상자에 보인다
      opener.disabled = !address
      closer.hidden = !address || !session
    },
  }
}
