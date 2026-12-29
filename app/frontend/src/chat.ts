import { GoalChat } from '../wailsjs/go/main/App'
import { BrowserOpenURL } from '../wailsjs/runtime/runtime'
import { chatAnswer } from './chatAnswer'
import { judge } from '../wailsjs/go/models'
import { errorText } from './bridge'
import { composer } from './prompt'
import { bee } from './sprites'
import { byId, element } from './ui'

/** 넘긴 글로 계획이나 단계를 만들었는지 알린다. 만들지 못했으면 그 창에서 고친 글이 돌아온다. */
export type Done = (made: boolean, text: string) => void

interface Session {
  id: string
  messages: { role: string, text: string, shown?: string }[] // shown: 화면에 보일 글(없으면 text)
  goal: string
  written: string // AI가 마지막으로 쓴 목표(사용자가 고쳤는지 비교)
  tokens: number
  busy: boolean
  error: string
}

const fresh = (): Session => ({ id: crypto.randomUUID(), messages: [], goal: '', written: '', tokens: 0, busy: false, error: '' })

// 메인 대화: 말로 주고받으며 정찰벌에게 줄 목표를 쓴다. 계획을 세우면 대화는 끝나고 이후는 엔진이 진행한다.
// 대화는 프로젝트마다 하나씩 이 화면이 들고 있고, 말할 때마다 짧은 호출 한 번만 한다(띄워 두는 세션이 없다).
export function goalChat(plan: (goal: string, chat: string, done: Done) => boolean, design: (goal: string, done: Done) => boolean) {
  const scroller = byId('chat')
  const log = byId('chat-log')
  const empty = byId('chat-empty')
  const draft = byId('chat-draft')
  const goal = byId<HTMLTextAreaElement>('chat-goal')
  const status = byId('chat-status')
  const error = byId('chat-error')
  const reset = byId<HTMLButtonElement>('chat-reset')
  const send = byId<HTMLButtonElement>('chat-send')
  const stages = byId<HTMLButtonElement>('chat-stages')
  const sessions = new Map<string, Session>()
  const inputs = new Map<string, string>() // 프로젝트마다 적다 만 글
  let project = ''
  let ready = false
  let session = fresh()
  const input = composer(speak, direct)

  function render() {
    input.state({ project: !!project, ready, busy: session.busy })
    stages.disabled = send.disabled = !ready || !project || session.busy || !session.goal.trim()
    reset.hidden = !session.messages.length
    reset.title = '새 대화' + (session.tokens ? ' · 이 대화에 ' + session.tokens.toLocaleString('ko-KR') + ' 토큰을 썼습니다' : '')
    draft.hidden = !session.goal && !session.written
    empty.hidden = !!session.messages.length
    status.hidden = !session.busy
    error.textContent = session.error
  }

  function draw() {
    log.replaceChildren(...session.messages.map(m => {
      const text = m.shown ?? m.text
      const row = element('div', undefined, 'message')
      row.dataset.role = m.role
      if (m.role === 'assistant') {
        const answer = chatAnswer(text, BrowserOpenURL)
        answer.className = 'answer'
        row.append(bee(''), answer)
      } else row.append(element('p', text))
      return row
    }))
    goal.value = session.goal
    render()
    scroller.scrollTop = scroller.scrollHeight
  }

  // 적던 글을 덮어쓰지 않고 돌려놓는다.
  function giveBack(path: string, text: string) {
    const typed = path === project ? input.text() : inputs.get(path) ?? ''
    const value = typed.trim() && typed.trim() !== text ? text + '\n' + typed : text
    if (path === project) input.set(value)
    else inputs.set(path, value)
  }

  async function speak(text: string) {
    const mine = session
    const path = project
    if (!text || mine.busy) return
    // 사용자가 목표를 직접 고쳤으면 그 내용을 바탕으로 이어 가게 한다.
    const edited = mine.written && mine.goal.trim() && mine.goal.trim() !== mine.written.trim()
    const before = mine.messages
    mine.messages = [...before, { role: 'user', text: edited ? text + '\n\n(내가 고친 현재 목표)\n' + mine.goal.trim() : text, shown: text }]
    mine.error = ''
    mine.busy = true
    input.set('')
    draw()
    input.focus()
    const asked = mine.goal
    let answered = false
    try {
      const r = await GoalChat(path, mine.id, mine.messages.map(({ role, text }) => judge.ChatMessage.createFrom({ role, text })))
      if (sessions.get(path) !== mine) return // 새 대화를 시작한 뒤 늦게 온 답
      mine.tokens += r.tokens
      mine.messages = [...mine.messages, { role: 'assistant', text: r.goal ? (r.message ? r.message + '\n\n' : '') + '[쓴 목표]\n' + r.goal : r.message, shown: r.message || '아래에 목표를 썼습니다.' }]
      if (r.goal) {
        mine.written = r.goal
        // 답을 기다리는 동안 고친 목표는 덮어쓰지 않는다. 다음 말에 고친 목표로 함께 간다.
        if (mine.goal === asked) mine.goal = r.goal
      }
      answered = true
    } catch (e) {
      if (sessions.get(path) !== mine) return
      mine.messages = before
      mine.error = errorText(e)
      giveBack(path, text) // 보낸 말을 잃지 않는다
    }
    mine.busy = false
    if (mine !== session) return
    const caret = document.activeElement === goal ? goal.selectionStart : undefined
    draw()
    if (caret !== undefined) goal.setSelectionRange(caret, caret)
    // 긴 답은 처음부터 읽게 한다.
    const row = log.lastElementChild as HTMLElement | null
    if (answered && row) scroller.scrollTop = row.offsetTop - 12
  }

  // 새 대화로 바꾼다. 이미 다른 대화가 시작됐으면 그대로 둔다.
  function clear(path: string, old: Session) {
    if (sessions.get(path) !== old) return
    const next = fresh()
    sessions.set(path, next)
    if (path === project) {
      session = next
      draw()
    }
  }

  function refuse() {
    session.error = '다른 처리가 끝난 뒤 다시 눌러 주세요.'
    render()
  }

  // 대화 없이 적은 글로 바로 계획을 세운다. 계획이 만들어질 때까지 글을 지우지 않는다.
  function direct(text: string) {
    const path = project
    session.error = ''
    render()
    if (!plan(text, '', (made, last) => {
      if (path === project) input.set(made ? '' : last)
      else inputs.set(path, made ? '' : last)
    })) refuse()
  }

  function handOver(action: (goal: string, done: Done) => boolean) {
    const path = project
    const mine = session
    mine.error = ''
    render()
    if (!action(mine.goal.trim(), (made, last) => {
      if (made) return clear(path, mine)
      mine.goal = last
      if (mine === session) { goal.value = last; render() }
    })) refuse()
  }

  goal.oninput = () => { session.goal = goal.value; render() }
  reset.onclick = () => { clear(project, session); input.focus() }
  send.onclick = () => handOver((text, done) => plan(text, session.id, done))
  // 여러 번에 나눠 할 만큼 크면 단계 설계로 넘긴다.
  stages.onclick = () => handOver(design)

  draw()
  return {
    // 프로젝트를 바꿨다 돌아와도 대화와 적던 글이 이어진다.
    project(value: string) {
      if (value === project) return
      inputs.set(project, input.text())
      project = value
      session = sessions.get(value) ?? fresh()
      sessions.set(value, session)
      input.set(inputs.get(value) ?? '')
      draw()
    },
    ready(value: boolean) { ready = value; render() },
  }
}
