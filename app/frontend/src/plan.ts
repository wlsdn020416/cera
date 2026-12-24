import { Plan, StartRun } from '../wailsjs/go/main/App'
import type { daemon } from '../wailsjs/go/models'
import { errorText } from './bridge'
import { byId, element } from './ui'

export function planner(planning: (value: boolean) => void, useRun: (path: string, run: daemon.RunView) => void) {
  const dialog = byId<HTMLDialogElement>('planner')
  const goal = byId<HTMLTextAreaElement>('goal')
  const close = byId<HTMLButtonElement>('close')
  const submit = byId<HTMLButtonElement>('submit-plan')
  const flight = dialog.querySelector<HTMLElement>('.flight')!
  const progress = byId('progress')
  const error = byId('plan-error')
  const proposal = byId('proposal')
  let project = ''
  let path = ''
  let draft: daemon.RunView | undefined
  let busy = false

  function render() {
    close.disabled = busy
    goal.readOnly = busy || !!draft
    submit.textContent = draft ? '이대로 실행' : '계획 세우기'
    submit.disabled = busy || !goal.value.trim() || !project || project !== path
    planning(busy && !draft)
    flight.hidden = !busy || !!draft
  }
  function open(text = '') {
    draft = undefined
    path = project
    goal.value = text
    progress.textContent = error.textContent = ''
    proposal.replaceChildren()
    render()
    dialog.showModal()
  }
  goal.oninput = render
  dialog.oncancel = e => { if (busy) e.preventDefault() }
  close.onclick = () => dialog.close()
  submit.onclick = async () => {
    if (submit.disabled) return
    busy = true
    error.textContent = ''
    progress.textContent = draft ? '실행을 시작하는 중…' : '정찰벌이 계획을 세우고 있습니다. 수십 초 정도 걸릴 수 있습니다.'
    render()
    try {
      if (draft) {
        useRun(path, await StartRun(path, draft.id))
        dialog.close()
      } else {
        draft = await Plan(path, goal.value.trim(), crypto.randomUUID())
        useRun(path, draft)
        progress.textContent = '계획 확인 후 실행하세요. 닫으면 초안으로 남습니다.'
        const list = element('ol')
        for (const task of draft.tasks) {
          const li = element('li', task.title)
          li.append(element('small', task.agent + ' · 크기 ' + ({ small: '작음', medium: '보통', large: '큼' }[task.size] ?? task.size) + ' · ' + (task.scope || []).join(', ')))
          list.append(li)
        }
        proposal.append(element('p', draft.summary), list)
      }
    } catch (e) {
      progress.textContent = ''
      error.textContent = errorText(e)
    } finally {
      busy = false
      render()
    }
  }

  return {
    project(value: string) {
      project = value
      render()
    },
    // 아래 입력창에서 맡긴 일: 정찰벌 창을 열고 바로 계획을 세운다.
    start(text: string) {
      if (!project || busy || dialog.open) return false
      open(text)
      submit.click()
      return true
    },
  }
}
