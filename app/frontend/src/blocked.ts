import { permissionRule } from './permission'
import { Answer, WorkerSettings, SaveWorkerSettings, OpenTerminal, TerminalAnswer } from '../wailsjs/go/main/App'
import { errorText } from './bridge'
import { notify } from './notify'
import { popup, popupOpen } from './popup'
import { byId } from './ui'

export interface BlockedWorker {
  address: string
  project: string
  task?: number
  label: string
  agent?: string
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
  const pop = popup(byId<HTMLDialogElement>('blocked-dialog'), { busy: () => busy })
  const who = byId('blocked-who')
  const what = byId('blocked-what')
  const msg = byId('blocked-msg')
  const more = byId('blocked-more')
  const error = byId('blocked-error')
  const yes = byId<HTMLButtonElement>('blocked-yes')
  const no = byId<HTMLButtonElement>('blocked-no')
  const always = byId<HTMLButtonElement>('blocked-always')
  const shown = new Set<string>()
  let current: BlockedWorker | undefined
  let busy = false

  const key = (w: BlockedWorker) => `${w.address}|${w.kind}|${w.msg}`

  function render() {
    always.disabled = yes.disabled = no.disabled = busy
  }

  function check(list: BlockedWorker[]) {
    const live = new Set(list.map(key))
    // 풀린 질문은 잊는다(같은 질문이 나중에 다시 오면 다시 띄운다).
    for (const k of shown) if (!live.has(k)) shown.delete(k)
    if (busy) return
    if (pop.isOpen()) {
      if (current && !live.has(key(current))) pop.close() // 다른 곳(터미널·배너)에서 답했다
      return
    }
    if (popupOpen()) return // 떠 있는 팝업이 닫히면 다시 본다
    const next = list.find(w => !shown.has(key(w)))
    if (!next) return
    shown.add(key(next))
    current = next
    const rule = permissionRule(next)
    always.hidden = !rule
    always.title = rule ? '모든 프로젝트의 다음 Claude 작업자부터 허용 · ' + rule : ''
    always.onclick = () => void answer('yes', rule)
    who.textContent = next.label
    what.textContent = kinds[next.kind] || '확인을 기다립니다'
    msg.textContent = next.msg.length > 600 ? next.msg.slice(0, 600) + '…' : next.msg
    more.textContent = list.length > 1 ? `답을 기다리는 작업자가 ${list.length}명 있습니다.` : ''
    error.textContent = ''
    busy = false
    render()
    pop.offer(yes)
    notify('blocked:' + key(next), '작업자가 답을 기다립니다 · ' + next.label, what.textContent + (next.msg ? '\n' + next.msg : ''))
  }

  async function answer(value: 'yes' | 'no', rule?: string) {
    const w = current
    if (!w || busy) return
    busy = true
    error.textContent = ''
    render()
    try {
      if (rule) {
        const { settings } = await WorkerSettings(w.project, false)
        settings.allow = [...new Set([...(settings.allow ?? []), rule])]
        const saved = await SaveWorkerSettings(settings)
        if (!saved.allow?.includes(rule)) throw new Error('규칙을 저장하지 못했습니다. Cera 데몬 버전을 확인하세요.')
      }
      if (w.task) await Answer(w.project, w.task, value, crypto.randomUUID())
      else await TerminalAnswer(w.address, value)
      pop.close()
    } catch (e) {
      error.textContent = errorText(e)
    } finally {
      busy = false
      render()
    }
  }
  yes.onclick = () => void answer('yes')
  no.onclick = () => void answer('no')
  byId<HTMLButtonElement>('blocked-later').onclick = () => { if (!busy) pop.close() }
  byId<HTMLButtonElement>('blocked-open').onclick = async () => {
    const w = current
    if (!w || busy) return
    try {
      await OpenTerminal(w.address, w.label)
      if (current === w) pop.close()
    } catch (e) {
      error.textContent = errorText(e)
    }
  }

  return { check }
}
