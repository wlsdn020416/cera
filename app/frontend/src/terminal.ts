import { Terminal } from '@xterm/xterm'
import '@xterm/xterm/css/xterm.css'
import { Watch, Unwatch } from '../wailsjs/go/main/App'
import type { daemon } from '../wailsjs/go/models'
import { EventsOn } from '../wailsjs/runtime/runtime'
import { errorText, type HcTerminal } from './bridge'

interface Size {
  cols: number
  rows: number
}

interface Session {
  address: string
  term?: Terminal
  size?: Size
  buffer: Uint8Array[]
  state: 'waiting' | 'watching' | 'closed'
}

export function terminalView() {
  const host = document.querySelector<HTMLElement>('#terminal')!
  const viewport = document.querySelector<HTMLElement>('#viewport')!
  const placeholder = document.querySelector<HTMLElement>('#placeholder')!
  const watching = document.querySelector<HTMLElement>('#watching')!
  const size = document.querySelector<HTMLElement>('#size')!
  const status = document.querySelector<HTMLElement>('#stream-status')!
  const retry = document.querySelector<HTMLButtonElement>('#retry')!
  let current: Session | undefined
  let transition = Promise.resolve()

  function showStatus(message: string, canRetry: boolean) {
    status.hidden = !message
    status.querySelector('span')!.textContent = message
    retry.hidden = !canRetry
  }

  function resize(session: Session, next: Size) {
    if (!(next.cols > 0 && next.rows > 0)) return
    session.size = { cols: next.cols, rows: next.rows }
    if (!session.term) return
    if (session.term.cols !== next.cols || session.term.rows !== next.rows) {
      session.term.resize(next.cols, next.rows)
    }
    size.textContent = `${next.cols} × ${next.rows}`
  }

  async function attach(session: Session) {
    session.state = 'watching'
    const info = await Watch(session.address)
    if (current !== session) return
    const term = new Terminal({
      disableStdin: true, cursorBlink: false, cursorInactiveStyle: 'none',
      cursorStyle: 'bar', scrollback: 2000, minimumContrastRatio: 4.5,
      fontFamily: 'Consolas, "Malgun Gothic", monospace', fontSize: 14,
      theme: { background: '#110f0c', foreground: '#f5ebd6', cursor: 'transparent' },
    })
    session.term = term
    term.open(host)
    const latest = session.size
    resize(session, info)
    if (latest) resize(session, latest)
    // Go에서 Watch 응답보다 첫 출력이 먼저 도착할 수 있다.
    for (const bytes of session.buffer) term.write(bytes)
    session.buffer.length = 0
    if (current.state === 'watching') showStatus('', false)
  }

  function switchTo(address?: string) {
    const previous = current
    const session: Session | undefined = address ? { address, buffer: [], state: 'waiting' } : undefined
    current = session
    previous?.term?.dispose()
    host.replaceChildren()
    viewport.hidden = !address
    placeholder.hidden = !!address
    size.textContent = ''
    showStatus(address ? '터미널에 연결하는 중…' : '', false)

    // 같은 주소를 빠르게 다시 선택해도 이전 Unwatch가 새 스트림을 닫지 않게 한다.
    transition = transition.then(async () => {
      if (previous && previous.state !== 'waiting') await Unwatch(previous.address).catch(console.warn)
      if (session && session === current) await attach(session)
    }).catch(error => {
      if (current !== session || !session) return
      session.state = 'closed'
      showStatus(`터미널 연결 실패 · ${errorText(error)}`, true)
    })
  }

  EventsOn('term:data', ({ address, data }: { address: string; data: string }) => {
    if (!current || current.address !== address || current.state !== 'watching') return
    const bytes = Uint8Array.from(atob(data), char => char.charCodeAt(0))
    if (current.term) current.term.write(bytes)
    else current.buffer.push(bytes)
  })
  EventsOn('term:closed', ({ address, error }: { address: string; error: string }) => {
    if (!current || current.address !== address || current.state !== 'watching') return
    current.state = 'closed'
    showStatus(error ? `터미널 연결 종료 · ${error}` : '터미널 연결이 종료되었습니다.', true)
  })
  retry.addEventListener('click', () => switchTo(current?.address))

  return {
    select(worker?: daemon.Worker) {
      watching.textContent = worker?.name || worker?.address || ''
      if (current?.address !== worker?.address) switchTo(worker?.address)
    },
    resize(t: HcTerminal) {
      if (current && current.address === t.address && current.state === 'watching') resize(current, t)
    },
  }
}
