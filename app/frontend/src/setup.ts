import { CheckSetup, FixSetup } from '../wailsjs/go/main/App'
import type { envsetup } from '../wailsjs/go/models'
import { BrowserOpenURL } from '../wailsjs/runtime/runtime'
import { errorText } from './bridge'
import { lookup, say, worded, type Words } from './i18n'
import { saveSetupSeen, savedSetupSeen } from './remember'
import { onIdle, popup, popupOpen } from './popup'
import { byId, element } from './ui'

// 환경 점검: 앱을 켤 때 필요한 프로그램을 확인하고, 빠진 것이 있으면 창을 띄워 고른 것만 설정한다.
// 필수 항목이 빠졌으면 켤 때마다, 선택 항목은 한 번만 묻는다. 실행할 명령은 화면에 그대로 보여 준다.
export function setupDialog() {
  const pop = popup(byId<HTMLDialogElement>('setup-dialog'), {
    busy: () => busy,
    // 넘긴 항목을 기억한다. 확인에 실패해 목록이 비었으면 지난 기억을 지우지 않는다.
    closed() { if (items.length) saveSetupSeen(pending().map(seenKey)) },
  })
  const open = byId<HTMLButtonElement>('setup') // 설정의 [환경 점검]. 설정 팝업과 바꿔 연다
  const state = byId('setup-state')
  const alert = byId<HTMLButtonElement>('setup-alert') // 메인에 계속 보이는 필수 프로그램 누락 표시
  const list = byId('setup-list')
  const status = byId('setup-status')
  const error = byId('setup-error')
  const again = byId<HTMLButtonElement>('setup-again')
  const later = byId<HTMLButtonElement>('setup-later')
  const apply = byId<HTMLButtonElement>('setup-apply')
  let items: envsetup.Item[] = []
  let busy = false
  let unread = false // 마지막 확인이 실패했는지
  let waiting = false // 터미널이나 설치 창에서 사용자가 마무리하는 중
  const off = new Set<string>() // 체크를 끈 항목

  const pending = () => items.filter(i => i.state !== 'ok')
  const chosen = () => pending().filter(i => i.command && !off.has(i.id))
  const seenKey = (i: envsetup.Item) => i.id + ':' + i.state

  function controls() {
    again.disabled = later.disabled = busy
    apply.disabled = busy || !chosen().length
    apply.hidden = !pending().some(i => i.command)
    say(later, pending().length ? m => m.setup.later : m => m.close)
    list.querySelectorAll('input').forEach(box => { box.disabled = busy })
  }

  function render(text?: Words) {
    list.replaceChildren(...items.map(item => {
      const row = element('li')
      row.dataset.state = item.state
      const head = element('label')
      if (item.state !== 'ok' && item.command) {
        const box = element('input')
        box.type = 'checkbox'
        box.checked = !off.has(item.id)
        box.onchange = () => {
          if (box.checked) off.delete(item.id)
          else off.add(item.id)
          controls()
        }
        head.append(box)
      }
      head.append(element('strong', item.name), worded('small', item.required ? m => m.setup.required : m => m.setup.optional),
        worded('span', m => lookup(m.setup.states, item.state) ?? item.state))
      row.append(head)
      if (item.state !== 'ok') row.append(element('p', item.why))
      if (item.detail) row.append(element('p', item.detail))
      if (item.command) row.append(element('code', item.command))
      else if (item.state === 'missing') {
        const link = worded('button', m => m.setup.guide)
        link.type = 'button'
        link.onclick = () => { waiting = true; BrowserOpenURL(item.link) }
        row.append(link)
      }
      return row
    }))
    const left = pending()
    const required = left.filter(i => i.required)
    const names = (required.length ? required : left).map(i => i.name).join(', ')
    const failed = unread
    say(status, text ?? (m => !left.length ? m.setup.allReady : required.length ? m.setup.needRequired : m.setup.requiredReady))
    say(state, m => failed ? m.setup.unknown : !left.length ? m.setup.ready
      : required.length ? m.setup.requiredLeft(names) : m.setup.optionalLeft(names))
    state.dataset.attention = String(!!required.length || unread)
    alert.hidden = !required.length && !unread
    say(alert, m => required.length ? m.setup.alert(names) : m.setup.alertUnknown)
    controls()
  }

  async function check() {
    if (busy) return
    busy = true
    say(status, m => m.setup.checking)
    controls()
    try {
      items = await CheckSetup()
      say(error, '')
      unread = false
    } catch (e) {
      unread = true
      say(error, m => m.setup.failed(errorText(e)))
    } finally {
      busy = false
      if (!pending().length) waiting = false
      render()
    }
  }

  again.onclick = () => void check()
  open.onclick = alert.onclick = () => { if (pop.open()) void check() }
  later.onclick = () => pop.close()

  apply.onclick = async () => {
    if (busy) return
    busy = true
    waiting = false
    say(error, '')
    const failed: string[] = []
    for (const id of chosen().map(i => i.id)) {
      // 설치 → 로그인·초기화처럼 다음 단계가 생기면 이어서 한다. 상태가 그대로면 사용자를 기다린다.
      for (let step = 0; step < 3; step++) {
        const item = items.find(i => i.id === id)
        if (!item || item.state === 'ok' || !item.command) break
        render(m => item.state === 'missing' ? m.setup.installing(item.name) : m.setup.fixing(item.name))
        try {
          items = await FixSetup(id)
        } catch (e) {
          failed.push(item.name + ': ' + errorText(e))
          break
        }
        if (item.terminal || items.find(i => i.id === id)?.state === item.state) {
          waiting = true
          break
        }
      }
    }
    busy = false
    say(error, failed.join('\n'))
    render(waiting && pending().length ? m => m.setup.waiting : undefined)
  }

  // 로그인이나 설치를 마치고 돌아오면 스스로 다시 확인한다.
  window.addEventListener('focus', () => { if (waiting) void check() })

  if (!('go' in window)) {
    open.hidden = true
    return
  }
  // 켤 때 한 번 띄운다. 다른 팝업이 떠 있으면 닫힌 뒤에 띄우고, 그 사이 직접 열었으면 다시 띄우지 않는다.
  let wanted = false
  function greet() {
    if (pop.isOpen()) wanted = false
    if (!wanted || popupOpen()) return
    wanted = false
    pop.offer(later)
  }
  onIdle(closed => { if (closed.id === 'setup-dialog') wanted = false; greet() })
  void check().then(() => {
    const seen = savedSetupSeen()
    wanted = pending().some(i => i.required || !seen.includes(seenKey(i)))
    greet()
  })
}
