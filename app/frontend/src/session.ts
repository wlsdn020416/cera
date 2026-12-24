import { StartSession } from '../wailsjs/go/main/App'
import { errorText } from './bridge'
import { byId } from './ui'

// 새 터미널: 프로젝트 폴더에서 에이전트(Claude, Codex)나 PowerShell을 골라 띄운다.
// 띄운 터미널은 작업자 목록(받는 사람)에 ⌨ 표시로 나오고, 입력창·직접 입력·예/아니오로 다룬다.

const models: Record<string, [string, string][]> = {
  claude: [['', '기본(내 설정)'], ['opus', 'Opus'], ['sonnet', 'Sonnet'], ['haiku', 'Haiku']],
  codex: [['', '기본(내 설정)']],
  shell: [],
}
const efforts: Record<string, [string, string][]> = {
  claude: [['', '기본'], ['low', '낮음'], ['medium', '보통'], ['high', '높음'], ['xhigh', '매우 높음'], ['max', '최대']],
  codex: [['', '기본'], ['low', '낮음'], ['medium', '보통'], ['high', '높음'], ['xhigh', '매우 높음']],
  shell: [],
}
const permissions: [string, string][] = [
  ['', '기본(내 설정)'], ['default', '매번 묻기'], ['acceptEdits', '파일 편집은 묻지 않음'], ['auto', 'auto mode'], ['plan', '계획만(plan)'],
]

export function sessionDialog(focus: (address: string) => void) {
  const dialog = byId<HTMLDialogElement>('session-dialog')
  const agent = byId<HTMLSelectElement>('session-agent')
  const model = byId<HTMLSelectElement>('session-model')
  const effort = byId<HTMLSelectElement>('session-effort')
  const permission = byId<HTMLSelectElement>('session-permission')
  const name = byId<HTMLInputElement>('session-name')
  const prompt = byId<HTMLTextAreaElement>('session-prompt')
  const error = byId('session-error')
  const start = byId<HTMLButtonElement>('start-session')
  const openers = [byId<HTMLButtonElement>('new-session'), byId<HTMLButtonElement>('welcome-session')]
  byId<HTMLButtonElement>('close-session-dialog').onclick = () => dialog.close()
  let project = ''
  let busy = false

  const fill = (select: HTMLSelectElement, list: [string, string][]) => {
    select.replaceChildren(...list.map(([v, label]) => new Option(label, v)))
    select.closest('label')!.hidden = !list.length
  }
  function sync() {
    const a = agent.value
    fill(model, models[a])
    fill(effort, efforts[a])
    fill(permission, a === 'claude' ? permissions : [])
    // Codex는 모델 이름을 직접 적을 수 있게 한다.
    byId('session-model-free').hidden = a !== 'codex'
    prompt.closest('label')!.hidden = a === 'shell'
  }
  agent.onchange = sync

  function open() {
    if (!project) return
    error.textContent = ''
    prompt.value = ''
    name.value = ''
    sync()
    dialog.showModal()
  }
  for (const b of openers) b.onclick = open
  dialog.oncancel = e => { if (busy) e.preventDefault() }

  start.onclick = async () => {
    if (busy || !project) return
    busy = true
    start.disabled = true
    error.textContent = ''
    const free = byId<HTMLInputElement>('session-model-free').value.trim()
    try {
      const w = await StartSession({
        project, agent: agent.value, model: agent.value === 'codex' && free ? free : model.value,
        effort: effort.value, permission: permission.value, name: name.value.trim(), prompt: prompt.value.trim(),
      })
      dialog.close()
      focus(w.address)
    } catch (e) {
      error.textContent = errorText(e)
    } finally {
      busy = false
      start.disabled = false
    }
  }

  return (value: string) => {
    project = value
    for (const b of openers) b.disabled = !value
  }
}
