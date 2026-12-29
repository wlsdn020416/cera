import { GoalChat } from '../wailsjs/go/main/App'
import { BrowserOpenURL } from '../wailsjs/runtime/runtime'
import { chatAnswer } from './chatAnswer'
import { judge } from '../wailsjs/go/models'
import { errorText } from './bridge'
import { byId, element } from './ui'

// 목표 대화: 말로 주고받으며 정찰벌에게 줄 목표를 쓴다. 목표를 보내면 대화는 끝나고 이후는 엔진이 진행한다.
// 대화는 이 창이 들고 있고, 말할 때마다 짧은 호출 한 번만 한다(띄워 두는 세션이 없다).
export function goalChat(plan: (goal: string, chat: string) => boolean, design: (goal: string) => boolean) {
  const dialog = byId<HTMLDialogElement>('chat-dialog')
  const log = byId('chat-log')
  const input = byId<HTMLTextAreaElement>('chat-input')
  const say = byId<HTMLButtonElement>('chat-say')
  const draft = byId('chat-draft')
  const goal = byId<HTMLTextAreaElement>('chat-goal')
  const status = byId('chat-status')
  const error = byId('chat-error')
  const reset = byId<HTMLButtonElement>('chat-reset')
  const close = byId<HTMLButtonElement>('chat-close')
  const send = byId<HTMLButtonElement>('chat-send')
  const stages = byId<HTMLButtonElement>('chat-stages')
  let project = ''
  let owner = '' // 이 대화가 속한 프로젝트
  let id = ''
  let messages: { role: string, text: string, shown?: string }[] = [] // shown: 화면에 보일 글(없으면 text)
  let written = '' // AI가 마지막으로 쓴 목표(사용자가 고쳤는지 비교)
  let tokens = 0
  let busy = false
  let turn = 0 // 새 대화를 시작한 뒤 늦게 온 답을 버린다

  function render() {
    say.disabled = busy || !input.value.trim()
    stages.disabled = send.disabled = busy || !goal.value.trim() || owner !== project
    reset.disabled = !messages.length
    draft.hidden = !goal.value && !written
    status.textContent = busy ? '답을 쓰는 중…' : tokens ? '이 대화에 ' + tokens.toLocaleString('ko-KR') + ' 토큰을 썼습니다' : ''
  }

  function draw() {
    log.replaceChildren(...messages.map(m => {
      const text = m.shown ?? m.text
      const row = m.role === 'assistant' ? chatAnswer(text, BrowserOpenURL) : element('p', text)
      row.dataset.role = m.role
      return row
    }))
    if (!messages.length) log.append(element('p', '만들고 싶은 것을 편하게 적으세요. 꼭 필요한 것만 되묻고 정찰벌에게 줄 목표를 써 드립니다.', 'hint'))
    log.scrollTop = log.scrollHeight
  }

  function clear() {
    turn++
    id = crypto.randomUUID()
    owner = project
    messages = []
    goal.value = written = error.textContent = ''
    tokens = 0
    busy = false
    draw()
    render()
  }

  async function speak() {
    const text = input.value.trim()
    if (!text || busy) return
    const mine = turn
    // 사용자가 목표를 직접 고쳤으면 그 내용을 바탕으로 이어 가게 한다.
    const edited = written && goal.value.trim() && goal.value.trim() !== written
    const before = messages
    messages = [...messages, { role: 'user', text: edited ? text + '\n\n(내가 고친 현재 목표)\n' + goal.value.trim() : text, shown: text }]
    input.value = ''
    error.textContent = ''
    busy = true
    draw()
    render()
    try {
      const r = await GoalChat(owner, id, messages.map(({ role, text }) => judge.ChatMessage.createFrom({ role, text })))
      if (mine !== turn) return
      tokens += r.tokens
      messages = [...messages, { role: 'assistant', text: r.goal ? (r.message ? r.message + '\n\n' : '') + '[쓴 목표]\n' + r.goal : r.message, shown: r.message || '아래에 목표를 썼습니다.' }]
      if (r.goal) goal.value = written = r.goal
    } catch (e) {
      if (mine !== turn) return
      messages = before
      input.value = text // 보낸 말을 잃지 않는다
      error.textContent = errorText(e)
    }
    busy = false
    draw()
    render()
    if (dialog.open) input.focus()
  }

  input.oninput = goal.oninput = render
  input.onkeydown = event => {
    if (event.key !== 'Enter' || event.shiftKey || event.isComposing || event.keyCode === 229) return
    event.preventDefault()
    if (!event.repeat) void speak()
  }
  say.onclick = () => void speak()
  reset.onclick = () => { clear(); input.focus() }
  close.onclick = () => dialog.close()
  send.onclick = () => {
    if (send.disabled) return
    dialog.close()
    if (plan(goal.value.trim(), id)) clear()
    else dialog.showModal()
  }

  // 여러 번에 나눠 할 만큼 크면 단계 설계로 넘긴다.
  stages.onclick = () => {
    if (stages.disabled) return
    dialog.close()
    if (design(goal.value.trim())) clear()
    else dialog.showModal()
  }

  return {
    project(value: string) { project = value; render() },
    // 닫았다 다시 열면 대화가 이어진다. 프로젝트가 바뀌었으면 새로 시작한다.
    open(text: string) {
      if (!project || dialog.open) return false
      if (!id || owner !== project) clear()
      if (text) input.value = text
      draw()
      render()
      dialog.showModal()
      input.focus()
      if (text) void speak()
      return true
    },
  }
}
