import { CheckFolder, StartSession, TerminalTail } from '../wailsjs/go/main/App'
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
  agent.onchange = () => { sync(); void hint() }

  // 처음 여는 폴더면 에이전트가 신뢰 여부를 묻는다(기본 선택이 '종료'): 미리 알려 준다.
  const note = byId('session-hint')
  async function hint() {
    note.textContent = ''
    if (agent.value === 'shell' || !project) return
    let trusted = false
    try { trusted = agent.value === 'claude' && (await CheckFolder(project)).claude_trusted } catch { /* 모르면 안내 */ }
    if (!trusted) note.textContent = '이 폴더를 처음 열면 에이전트가 "이 폴더를 신뢰할까요?"를 묻습니다. 아래쪽 배너의 [예]를 누르세요. 입력창으로 보내거나 Enter를 누르면 기본 선택(종료)이 골라집니다.'
  }

  function open() {
    if (!project) return
    error.textContent = ''
    prompt.value = ''
    name.value = ''
    sync()
    void hint()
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

  // 세션이 끝나면(예: 신뢰 창에서 종료) 마지막 화면을 알림으로 보여 주고 끝난 터미널을 정리한다.
  const ended = new Set<string>()
  // 사람이 닫은 세션은 알리지 않는다.
  window.addEventListener('cera:session-closing', event => { ended.add((event as CustomEvent<string>).detail) })
  window.addEventListener('cera:session-ended', async event => {
    const { address, title } = (event as CustomEvent<{ address: string, title: string }>).detail
    if (ended.has(address)) return
    ended.add(address)
    let last = ''
    try { last = (await TerminalTail(address, true)).slice(-2).join(' · ') } catch { /* 이미 지워짐 */ }
    window.dispatchEvent(new CustomEvent('cera:notice', { detail: { text: '⌨ ' + title + ' 터미널이 끝났습니다' + (last ? ' — ' + last : ''), ms: 20000 } }))
  })

  return (value: string) => {
    project = value
    for (const b of openers) b.disabled = !value
  }
}
