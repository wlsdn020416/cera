import { CheckSetup, FixSetup } from '../wailsjs/go/main/App'
import type { envsetup } from '../wailsjs/go/models'
import { BrowserOpenURL } from '../wailsjs/runtime/runtime'
import { errorText } from './bridge'
import { saveSetupSeen, savedSetupSeen } from './remember'
import { byId, element } from './ui'

const labels = new Map([['ok', '✓ 준비됨'], ['missing', '설치 필요'], ['login', '로그인 필요'], ['init', '초기화 필요']])

// 환경 점검: 앱을 켤 때 필요한 프로그램을 확인하고, 빠진 것이 있으면 창을 띄워 고른 것만 설정한다.
// 필수 항목이 빠졌으면 켤 때마다, 선택 항목은 한 번만 묻는다. 실행할 명령은 화면에 그대로 보여 준다.
export function setupDialog() {
  const dialog = byId<HTMLDialogElement>('setup-dialog')
  const open = byId<HTMLButtonElement>('setup')
  const list = byId('setup-list')
  const status = byId('setup-status')
  const error = byId('setup-error')
  const again = byId<HTMLButtonElement>('setup-again')
  const later = byId<HTMLButtonElement>('setup-later')
  const apply = byId<HTMLButtonElement>('setup-apply')
  let items: envsetup.Item[] = []
  let busy = false
  let waiting = false // 터미널이나 설치 창에서 사용자가 마무리하는 중
  const off = new Set<string>() // 체크를 끈 항목

  const pending = () => items.filter(i => i.state !== 'ok')
  const chosen = () => pending().filter(i => i.command && !off.has(i.id))
  const seenKey = (i: envsetup.Item) => i.id + ':' + i.state

  function controls() {
    again.disabled = later.disabled = busy
    apply.disabled = busy || !chosen().length
    apply.hidden = !pending().some(i => i.command)
    later.textContent = pending().length ? '나중에' : '닫기'
    list.querySelectorAll('input').forEach(box => { box.disabled = busy })
  }

  function render(text = '') {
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
      head.append(element('strong', item.name), element('small', item.required ? '필수' : '선택'), element('span', labels.get(item.state) ?? item.state))
      row.append(head)
      if (item.state !== 'ok') row.append(element('p', item.why))
      if (item.detail) row.append(element('p', item.detail))
      if (item.command) row.append(element('code', item.command))
      else if (item.state === 'missing') {
        const link = element('button', '설치 안내 열기')
        link.type = 'button'
        link.onclick = () => { waiting = true; BrowserOpenURL(item.link) }
        row.append(link)
      }
      return row
    }))
    const left = pending()
    status.textContent = text || (!left.length ? '모두 준비되었습니다.'
      : left.some(i => i.required) ? '필수 항목이 준비되어야 작업을 맡길 수 있습니다.' : '필수 항목은 모두 준비되었습니다.')
    open.dataset.attention = String(left.some(i => i.required))
    controls()
  }

  async function check(text = '확인하는 중…') {
    if (busy) return
    busy = true
    status.textContent = text
    controls()
    try {
      items = await CheckSetup()
      error.textContent = ''
    } catch (e) {
      error.textContent = '확인하지 못했습니다 · ' + errorText(e)
    } finally {
      busy = false
      if (!pending().length) waiting = false
      render()
    }
  }

  again.onclick = () => void check()
  open.onclick = () => {
    dialog.showModal()
    void check()
  }
  // 닫힘 이벤트는 늦게 오므로, 바로 앱을 꺼도 남도록 닫기 전에 저장한다.
  const remember = () => saveSetupSeen(pending().map(seenKey))
  later.onclick = () => { remember(); dialog.close() }
  dialog.oncancel = e => {
    if (busy) e.preventDefault()
    else remember()
  }

  apply.onclick = async () => {
    if (busy) return
    busy = true
    waiting = false
    error.textContent = ''
    const failed: string[] = []
    for (const id of chosen().map(i => i.id)) {
      // 설치 → 로그인·초기화처럼 다음 단계가 생기면 이어서 한다. 상태가 그대로면 사용자를 기다린다.
      for (let step = 0; step < 3; step++) {
        const item = items.find(i => i.id === id)
        if (!item || item.state === 'ok' || !item.command) break
        render(`${item.name} 설정 중… ${item.state === 'missing' ? '설치에는 몇 분 걸릴 수 있습니다.' : ''}`)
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
    render(waiting && pending().length ? '열린 창에서 마무리하고 돌아오면 다시 확인합니다.' : '')
    error.textContent = failed.join('\n')
  }

  // 로그인이나 설치를 마치고 돌아오면 스스로 다시 확인한다.
  window.addEventListener('focus', () => { if (dialog.open && waiting) void check() })

  if (!('go' in window)) {
    open.hidden = true
    return
  }
  void check().then(() => {
    const seen = savedSetupSeen()
    if (!dialog.open && pending().some(i => i.required || !seen.includes(seenKey(i)))) dialog.showModal()
  })
}
