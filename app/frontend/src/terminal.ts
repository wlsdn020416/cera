import { Terminal } from '@xterm/xterm'
import '@xterm/xterm/css/xterm.css'
import { TermInput, Watch, Unwatch } from '../wailsjs/go/main/App'
import { onEvent, errorText, type HcTerminal } from './bridge'
import { byId } from './ui'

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
  input: boolean
  retried?: boolean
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
  const expandButton = byId('expand')
  let automatic = false
  // 직접 입력: 사람이 켰을 때만 터미널에 입력할 수 있게 붙는다(설계: 직접 조작은 명시적 선택).
  const direct = byId<HTMLInputElement>('direct')
  const readonly = document.querySelector<HTMLElement>('.monitor .readonly')
  direct.onchange = () => {
    if (readonly) readonly.hidden = direct.checked
    if (direct.checked) expand()
    if (current) switchTo(current.address)
  }

  function expand(open = true) {
    automatic = false
    expandButton.setAttribute('aria-expanded', String(open))
    byId('chevron').textContent = open ? '⌄' : '⌃'
    byId('screen').classList.toggle('expanded', open)
  }
  expandButton.onclick = () => expand(expandButton.getAttribute('aria-expanded') !== 'true')

  // 관찰 중인 PTY 크기는 고정하고 짧은 미리보기 창만 커서 위치로 옮긴다.
  function follow() {
    const term = current?.term
    if (!term || term.buffer.active.viewportY !== term.buffer.active.baseY) return
    const bottom = host.clientHeight * (term.buffer.active.cursorY + 1) / term.rows
    viewport.scrollTop = bottom - viewport.clientHeight
  }
  new ResizeObserver(follow).observe(viewport)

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
    const info = await Watch(session.address, session.input)
    if (current !== session) return
    const style = getComputedStyle(host)
    const term = new Terminal({
      disableStdin: !session.input, cursorBlink: session.input, cursorInactiveStyle: session.input ? 'outline' : 'none',
      cursorStyle: 'bar', scrollback: 2000, minimumContrastRatio: 4.5,
      fontFamily: style.getPropertyValue('--font-mono').trim(), fontSize: 14,
      theme: { background: style.getPropertyValue('--base').trim(),
        foreground: style.getPropertyValue('--text').trim(), cursor: session.input ? style.getPropertyValue('--honey').trim() : 'transparent' },
    })
    session.term = term
    term.open(host)
    term.onWriteParsed(follow)
    if (session.input) {
      // 입력 순서를 지키려고 한 줄로 보낸다. 한글은 조합이 끝난 글자만 온다.
      let chain = Promise.resolve()
      term.onData(data => {
        chain = chain.then(() => TermInput(session.address, data)).catch(error => {
          if (current !== session) return
          // 입력 연결이 풀렸으면 한 번 다시 붙는다.
          if (!session.retried) {
            session.retried = true
            switchTo(session.address)
          } else showStatus(`입력 실패 · ${errorText(error)}`, true)
        })
      })
      term.focus()
    }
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
    const session: Session | undefined = address ? { address, buffer: [], state: 'waiting', input: direct.checked } : undefined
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

  onEvent('term:data', ({ address, data }: { address: string; data: string }) => {
    if (!current || current.address !== address || current.state !== 'watching') return
    const bytes = Uint8Array.from(atob(data), char => char.charCodeAt(0))
    if (current.term) current.term.write(bytes)
    else current.buffer.push(bytes)
  })
  onEvent('term:closed', ({ address, error }: { address: string; error: string }) => {
    if (!current || current.address !== address || current.state !== 'watching') return
    current.state = 'closed'
    showStatus(error ? `터미널 연결 종료 · ${error}` : '터미널 연결이 종료되었습니다.', true)
  })
  retry.addEventListener('click', () => switchTo(current?.address))

  return {
    expand,
    autoExpand(blocked: boolean) {
      if (blocked && expandButton.getAttribute('aria-expanded') !== 'true') {
        expand()
        automatic = true
      } else if (!blocked && automatic) expand(false)
    },
    select(address?: string, label?: string, empty?: string) {
      placeholder.textContent = empty || '연결된 작업자 터미널이 없습니다.'
      watching.textContent = label || address || ''
      watching.title = address || ''
      if (current?.address !== address) switchTo(address)
    },
    resize(t: HcTerminal) {
      if (current && current.address === t.address && current.state === 'watching') resize(current, t)
    },
  }
}
