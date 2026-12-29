import { Decide } from '../wailsjs/go/main/App'
import type { daemon, store } from '../wailsjs/go/models'
import { errorText } from './bridge'
import { notify } from './notify'
import { popup, popupOpen } from './popup'
import { byId } from './ui'

// 승인 팝업: 작업이 "확인 대기"가 되면 화면 가운데에 띄운다(오른쪽 패널의 승인 버튼은 놓치기 쉬웠다).
// 같은 작업의 같은 시도는 한 번만 띄운다. "나중에"로 닫으면 오른쪽 패널에서 그대로 결정할 수 있다.
export function approvalPopup(select: (taskId: number) => void, review: () => void, rejectSelected: () => void) {
  const pop = popup(byId<HTMLDialogElement>('approval-dialog'), { busy: () => busy })
  const title = byId('approval-task')
  const meta = byId('approval-meta')
  const more = byId('approval-more')
  const error = byId('approval-error')
  const approve = byId<HTMLButtonElement>('approval-approve')
  const shown = new Set<string>()
  let project = ''
  let current: store.TaskRow | undefined
  let busy = false

  const key = (path: string, t: store.TaskRow) => `${path}|${t.id}|${t.attempt}`

  function render() {
    approve.disabled = busy
  }

  function check(path: string, run?: daemon.RunView) {
    if (popupOpen() || !path || !run) return // 떠 있는 팝업이 닫히면 다시 본다
    const pending = run.tasks.filter(t => t.state === 'waiting_user')
    const next = pending.find(t => !shown.has(key(path, t)))
    if (!next) return
    shown.add(key(path, next))
    project = path
    current = next
    title.textContent = `#${next.id} ${next.title}`
    meta.textContent = [next.agent, next.attempt > 0 ? `${next.attempt + 1}번째 시도` : '', next.check?.trim() ? '검사 통과' : '검사 없음', next.note || '직접 확인'].filter(Boolean).join(' · ')
    more.textContent = pending.length > 1 ? `확인 대기 작업이 ${pending.length}개 있습니다.` : ''
    error.textContent = ''
    busy = false
    render()
    pop.offer(approve)
    select(next.id)
    notify('approval:' + key(path, next), '확인이 필요합니다', title.textContent + ' · ' + meta.textContent)
  }

  approve.onclick = async () => {
    if (!current || busy) return
    busy = true
    error.textContent = ''
    render()
    try {
      await Decide(project, current.id, 'approve', '', crypto.randomUUID())
      pop.close()
    } catch (e) {
      error.textContent = errorText(e)
    } finally {
      busy = false
      render()
    }
  }
  // 검토하기: 팝업을 닫고 작업 패널을 연다. 작업은 이미 골라져 있어 Diff·보고 탭을 바로 볼 수 있다.
  byId<HTMLButtonElement>('approval-review').onclick = () => {
    if (busy) return
    pop.close()
    review()
  }
  byId<HTMLButtonElement>('approval-reject').onclick = () => {
    if (busy) return
    pop.close()
    rejectSelected()
  }

  return { check }
}
