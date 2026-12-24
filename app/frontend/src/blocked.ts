import { Answer, OpenTerminal, TerminalAnswer } from '../wailsjs/go/main/App'
import { errorText } from './bridge'
import { notify } from './notify'
import { byId } from './ui'

export interface BlockedWorker {
  address: string
  project: string
  task?: number
  label: string
  kind: string
  msg: string
}

const kinds: Record<string, string> = {
  permission: '실행 승인을 기다립니다', question: '질문에 대한 답을 기다립니다', auth: '인증을 기다립니다', trust: '폴더 신뢰 여부를 묻고 있습니다',
}

// 작업자 확인 팝업: 작업자 터미널이 권한·신뢰·질문 창에서 기다리면 화면 가운데에 띄운다.
// [예]/[아니오]는 아래 배너와 같다(화면에서 선택지를 찾아 고른다). 답하거나 창이 사라지면 닫힌다.
// [나중에]로 닫으면 같은 질문은 다시 띄우지 않고, 아래 배너로 답할 수 있다.
export function blockedPopup() {
  const dialog = byId<HTMLDialogElement>('blocked-dialog')
  const who = byId('blocked-who')
  const what = byId('blocked-what')
  const msg = byId('blocked-msg')
  const more = byId('blocked-more')
  const error = byId('blocked-error')
  const yes = byId<HTMLButtonElement>('blocked-yes')
  const no = byId<HTMLButtonElement>('blocked-no')
  const shown = new Set<string>()
  let current: BlockedWorker | undefined
  let busy = false

  const key = (w: BlockedWorker) => `${w.address}|${w.kind}|${w.msg}`

  function render() {
    yes.disabled = no.disabled = busy
  }

  function check(list: BlockedWorker[]) {
    const live = new Set(list.map(key))
    // 풀린 질문은 잊는다(같은 질문이 나중에 다시 오면 다시 띄운다).
    for (const k of shown) if (!live.has(k)) shown.delete(k)
    if (dialog.open) {
      if (current && !live.has(key(current)) && !busy) dialog.close() // 다른 곳(터미널·배너)에서 답했다
      return
    }
    const next = list.find(w => !shown.has(key(w)))
    if (!next) return
    shown.add(key(next))
    current = next
    who.textContent = next.label
    what.textContent = kinds[next.kind] || '확인을 기다립니다'
    msg.textContent = next.msg.length > 600 ? next.msg.slice(0, 600) + '…' : next.msg
    more.textContent = list.length > 1 ? `답을 기다리는 작업자가 ${list.length}명 있습니다.` : ''
    error.textContent = ''
    busy = false
    render()
    dialog.showModal()
    yes.focus()
    notify('blocked:' + key(next), '작업자가 답을 기다립니다 · ' + next.label, what.textContent + (next.msg ? '\n' + next.msg : ''))
  }

  async function answer(value: 'yes' | 'no') {
    const w = current
    if (!w || busy) return
    busy = true
    error.textContent = ''
    render()
    try {
      if (w.task) await Answer(w.project, w.task, value, crypto.randomUUID())
      else await TerminalAnswer(w.address, value)
      dialog.close()
    } catch (e) {
      error.textContent = errorText(e)
    } finally {
      busy = false
      render()
    }
  }
  yes.onclick = () => void answer('yes')
  no.onclick = () => void answer('no')
  byId<HTMLButtonElement>('blocked-later').onclick = () => dialog.close()
  byId<HTMLButtonElement>('blocked-open').onclick = async () => {
    if (!current) return
    try {
      await OpenTerminal(current.address, current.label)
      dialog.close()
    } catch (e) {
      error.textContent = errorText(e)
    }
  }
  dialog.oncancel = e => { if (busy) e.preventDefault() }

  return { check }
}
