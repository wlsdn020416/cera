import { GoalChat } from '../wailsjs/go/main/App'
import { BrowserOpenURL } from '../wailsjs/runtime/runtime'
import { chatAnswer } from './chatAnswer'
import { judge } from '../wailsjs/go/models'
import { errorText } from './bridge'
import type { Placed } from './cards'
import { say, worded, type Words } from './i18n'
import type { Order } from './planjobs'
import { composer } from './prompt'
import { bee } from './sprites'
import { arrange, byId, element } from './ui'

/** 넘긴 글로 단계를 만들었는지 알린다. 만들지 못했으면 그 창에서 고친 글이 돌아온다. */
export type Done = (made: boolean, text: string) => void

// text: AI에게 보내는 글. 화면 언어를 바꿔도 그대로다.
// shown: 화면에 보일 글(없으면 text). 앱이 쓴 글이면 함수다. sent: 이미 계획으로 넘긴 대화라 다시 보내지 않는다.
interface Message { role: string, text: string, shown?: string | Words, sent?: boolean }

interface Session {
  id: string
  messages: Message[]
  goal: string
  written: string // AI가 마지막으로 쓴 목표(사용자가 고쳤는지 비교)
  tokens: number
  busy: boolean
  returned: string // 답을 기다리는 동안 실패한 계획에서 돌아온 목표
  error: Words | ''
  marks: Map<string, { after: number, order: number, live: boolean }> // 카드가 대화의 몇 번째 말 뒤에 나왔는지
}

const fresh = (): Session => ({ id: crypto.randomUUID(), messages: [], goal: '', written: '', tokens: 0, busy: false, returned: '', error: '', marks: new Map() })

// 두 목표를 모두 남긴다.
const join = (first: string, rest: string) => !rest.trim() || rest.trim() === first.trim() ? first : first ? first + '\n\n' + rest : rest

// 메인 대화: 말로 주고받으며 계획에 쓸 목표를 정하고, 이후 실행의 카드도 같은 자리에 차례로 놓는다.
// 대화는 프로젝트마다 하나씩 이 화면이 들고 있고, 말할 때마다 짧은 호출 한 번만 한다(띄워 두는 세션이 없다).
// 계획으로 넘긴 뒤의 말은 새 대화로 가고, 계획은 넘길 때의 글과 대화에 묶인다.
// tidy는 새 대화를 시작할 때 끝난 카드를 치운다.
export function goalChat(plan: { start(order: Order): boolean, planning(): boolean }, design: (goal: string, done: Done) => boolean, tidy: () => void) {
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
  const rows = new WeakMap<Message, HTMLElement>()
  let placed: Placed[] = []
  let order = 0
  let project = ''
  let ready = false
  let session = fresh()
  const input = composer(speak, direct)

  function render() {
    const planning = plan.planning()
    input.state({ project: !!project, ready, busy: session.busy, planning })
    stages.disabled = !ready || !project || session.busy || !session.goal.trim()
    send.disabled = stages.disabled || planning
    say(send, planning ? m => m.goals.planning : '', 'title')
    reset.hidden = !session.messages.length && !placed.some(p => p.done)
    const { tokens } = session
    say(reset, m => tokens ? m.chat.newChatTokens(tokens) : m.page.newChat, 'title')
    draft.hidden = !session.goal && !session.written
    empty.hidden = !!session.messages.length || !!placed.length
    status.hidden = !session.busy
    say(error, session.error)
  }

  function rowOf(m: Message) {
    let row = rows.get(m)
    if (row) return row
    const text = m.shown ?? m.text
    if (m.role === 'goal') {
      // 처리가 끝난 목표 카드: 버튼 없이 결과만 남긴다.
      row = element('section', undefined, 'card')
      row.append(worded('h3', m => m.page.goal), worded('p', text, 'card-status'), element('p', m.text, 'goal-text'))
    } else {
      row = element('div', undefined, 'message')
      if (m.role === 'assistant') {
        const answer = typeof text === 'string' ? chatAnswer(text, BrowserOpenURL) : element('div')
        if (typeof text !== 'string') answer.append(worded('p', text))
        answer.className = 'answer'
        row.append(bee(''), answer)
      } else row.append(worded('p', text))
    }
    row.dataset.role = m.role
    rows.set(m, row)
    return row
  }

  // 말과 카드를 나온 순서대로 놓는다. 다시 할 일이 생긴 카드는 맨 아래로 온다.
  // 답을 기다리는 동안 나온 카드는 질문과 답 사이에 끼지 않게 곧 올 답 뒤에 놓는다.
  function lay() {
    const count = session.messages.length
    const { marks } = session
    let added = false
    for (const { id, live } of placed) {
      const mark = marks.get(id)
      if (!mark || (live && !mark.live)) {
        marks.set(id, { after: count + (session.busy ? 1 : 0), order: ++order, live })
        added = true
      } else mark.live = live
    }
    const sorted = placed.map(p => ({ node: p.node, mark: marks.get(p.id)! })).sort((a, b) => a.mark.order - b.mark.order)
    const nodes: HTMLElement[] = []
    const put = (index: number) => {
      for (const { node, mark } of sorted) if (Math.min(mark.after, count) === index) nodes.push(node)
    }
    put(0)
    session.messages.forEach((m, i) => {
      nodes.push(rowOf(m))
      if (session.busy && i === count - 1) nodes.push(status)
      put(i + 1)
    })
    if (!session.busy) log.after(status)
    arrange(log, nodes)
    return added
  }

  function draw() {
    lay()
    goal.value = session.goal
    render()
    scroller.scrollTop = scroller.scrollHeight
  }

  const atBottom = () => scroller.scrollHeight - scroller.scrollTop - scroller.clientHeight < 60

  // 카드의 높이가 바뀌어도 읽던 줄이 움직이지 않게 한다. 돌려준 함수를 바꾼 뒤에 부른다.
  // 맨 아래를 보고 있었으면 아래쪽을, 아니면 화면에 걸친 첫 줄부터 남아 있는 것을 기준으로 맞춘다.
  function hold() {
    if (atBottom()) {
      const below = scroller.scrollHeight - scroller.scrollTop
      return () => { scroller.scrollTop = scroller.scrollHeight - below }
    }
    const edge = scroller.getBoundingClientRect().top
    const lines = [...Array.from(log.children), draft].map(node => ({ node, box: node.getBoundingClientRect() })).filter(l => l.box.bottom > edge)
    return () => {
      const line = lines.find(l => l.node.isConnected)
      if (line) scroller.scrollTop += line.node.getBoundingClientRect().top - line.box.top
    }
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
    // 실패한 계획에서 돌아온 목표도 이 대화는 모르므로 함께 보낸다.
    const edited = mine.goal.trim() && mine.goal.trim() !== mine.written.trim()
    const said: Message = { role: 'user', text: edited ? text + '\n\n(내가 고친 현재 목표)\n' + mine.goal.trim() : text, shown: text }
    mine.messages = [...mine.messages, said]
    mine.error = ''
    mine.returned = ''
    mine.busy = true
    input.set('')
    draw()
    input.focus()
    const asked = mine.goal
    let answered = false
    try {
      const r = await GoalChat(path, mine.id, mine.messages.filter(m => !m.sent).map(({ role, text }) => judge.ChatMessage.createFrom({ role, text })))
      if (sessions.get(path) !== mine) return // 새 대화를 시작한 뒤 늦게 온 답
      mine.tokens += r.tokens
      mine.messages = [...mine.messages, { role: 'assistant', text: r.goal ? (r.message ? r.message + '\n\n' : '') + '[쓴 목표]\n' + r.goal : r.message, shown: r.message || (m => m.chat.wroteGoal) }]
      if (r.goal) {
        mine.written = r.goal
        // 답을 기다리는 동안 고친 목표는 덮어쓰지 않는다. 다음 말에 고친 목표로 함께 간다.
        if (mine.goal === asked) mine.goal = r.goal
        // 그 사이 돌아온 목표가 있으면 새 목표와 함께 남긴다.
        else if (mine.returned) mine.goal = join(mine.goal === join(mine.returned, asked) ? mine.returned : mine.goal, r.goal)
      }
      answered = true
    } catch (e) {
      if (sessions.get(path) !== mine) return
      mine.messages = mine.messages.filter(m => m !== said)
      mine.error = () => errorText(e)
      giveBack(path, text) // 보낸 말을 잃지 않는다
    }
    mine.busy = false
    if (mine !== session) return
    const caret = document.activeElement === goal ? goal.selectionStart : undefined
    // 기다리는 동안 다른 곳을 보고 있으면 화면을 옮기지 않는다.
    const follow = atBottom()
    const top = scroller.scrollTop
    draw()
    if (!follow) scroller.scrollTop = top
    if (caret !== undefined) goal.setSelectionRange(caret, caret)
    // 긴 답은 처음부터 읽게 한다.
    const row = answered && follow ? rows.get(mine.messages[mine.messages.length - 1]) : undefined
    if (row) scroller.scrollTop = row.offsetTop - 12
  }

  // 새 대화로 바꾼다. 이미 다른 대화가 시작됐으면 그대로 둔다.
  function clear(path: string, old: Session) {
    if (sessions.get(path) !== old) return
    const next = fresh()
    sessions.set(path, next)
    if (path === project) {
      session = next
      tidy()
      draw()
    }
  }

  // 목표를 넘겼으면 그 목표만 남기고, 다음 말은 새 대화로 보낸다. 화면의 지난 말은 그대로 둔다.
  // 넘긴 대화를 돌려준다. 계획에 실패하면 이것으로 되살린다.
  function finish(mine: Session, text: string, result: Words) {
    const { id, tokens, written } = mine
    const row: Message = { role: 'goal', text, shown: result, sent: true }
    const said = mine.messages.filter(m => !m.sent)
    for (const m of said) m.sent = true
    mine.messages = [...mine.messages, row]
    mine.id = crypto.randomUUID()
    mine.goal = mine.written = ''
    mine.tokens = 0
    if (mine === session) draw()
    return { from: mine, id, tokens, written, row, said }
  }

  // 계획하지 못한 목표를 목표 카드로 돌려놓는다. 그 사이 새로 만든 목표는 뒤에 남긴다.
  function takeBack(path: string, text: string, { from, id, tokens, written, row, said }: ReturnType<typeof finish>) {
    const mine = sessions.get(path) ?? from // [새 대화]를 눌렀으면 지금 대화로 돌려준다
    const index = mine.messages.indexOf(row)
    if (index >= 0) {
      mine.messages = mine.messages.filter(m => m !== row)
      for (const mark of mine.marks.values()) if (mark.after > index) mark.after--
    }
    if (mine.busy || mine.goal.trim()) {
      mine.goal = join(text, mine.goal)
      if (mine.busy) mine.returned = join(text, mine.returned)
    } else {
      // 목표를 만든 대화로 돌아가, 다시 계획하면 그 대화의 토큰이 실행에 붙는다.
      mine.goal = text
      mine.id = id
      mine.tokens = tokens
      if (mine === from && !mine.messages.some(m => !m.sent)) {
        for (const m of said) m.sent = false
        mine.written = written
      }
    }
    if (mine !== session) return
    draw()
    goal.focus()
  }

  // 대화 없이 적은 글로 바로 계획을 세운다. 입력창은 비워 다음 말을 적게 한다.
  function direct(text: string) {
    const path = project
    if (!plan.start({ goal: text, back() { giveBack(path, text); input.focus(); return true } })) return
    session.error = ''
    input.set('')
    render()
    input.focus()
  }

  goal.oninput = () => { session.goal = goal.value; render() }
  reset.onclick = () => { clear(project, session); input.focus() }
  send.onclick = () => {
    if (send.disabled) return
    const path = project
    const text = session.goal.trim()
    session.error = ''
    const passed = finish(session, text, m => m.chat.handedOver)
    plan.start({
      goal: text, chat: passed.id,
      made() {
        const text: Words = m => m.chat.planned
        passed.row.shown = text
        const status = rows.get(passed.row)?.querySelector('.card-status')
        if (status) say(status, text)
      },
      back() { takeBack(path, text, passed); return true },
    })
    input.focus()
  }
  // 여러 번에 나눠 할 만큼 크면 단계 설계로 넘긴다.
  stages.onclick = () => {
    const path = project
    const mine = session
    const text = mine.goal.trim()
    mine.error = ''
    render()
    if (design(text, (made, last) => {
      if (made) {
        if (sessions.get(path) === mine) finish(mine, last || text, m => m.chat.split)
        return
      }
      mine.goal = last
      if (mine === session) { goal.value = last; render() }
    })) return
    mine.error = m => m.busy
    render()
  }

  draw()
  return {
    // 프로젝트를 바꿨다 돌아와도 대화와 적던 글이 이어진다.
    project(value: string) {
      if (value === project) return
      inputs.set(project, input.text())
      project = value
      session = sessions.get(value) ?? fresh()
      sessions.set(value, session)
      placed = [] // 새 프로젝트의 카드는 곧 다시 놓인다
      input.set(inputs.get(value) ?? '')
      draw()
    },
    ready(value: boolean) { ready = value; render() },
    /** 대화의 맨 아래와 입력창으로 간다. */
    home() {
      scroller.scrollTop = scroller.scrollHeight
      input.focus()
    },
    /** 사이드바에서 고른 실행의 카드를 보인다. 할 일이 없는 카드는 지난 자리가 아니라 맨 아래로 옮긴다. */
    reveal(id: string) {
      const card = placed.find(p => p.id === id)
      if (!card) return
      if (!card.live && session.marks.delete(id)) lay()
      card.node.scrollIntoView({ block: 'nearest' })
    },
    /** 실행·작업·질문·계획 카드를 대화에 놓는다. 지난 말을 읽는 중이면 화면을 움직이지 않는다. 카드의 내용은 cards 안에서 바꾼다. */
    place(cards: () => Placed[]) {
      const bottom = atBottom()
      const settle = hold()
      placed = cards()
      const added = lay()
      render()
      if (added && bottom) scroller.scrollTop = scroller.scrollHeight
      else settle()
    },
    /** 다음에 놓을 to 카드가 from 카드의 자리를 잇게 한다. 다른 프로젝트를 보고 있어도 그 대화에 남는다. */
    swap(path: string, from: string, to: string) {
      const marks = sessions.get(path)?.marks
      const mark = marks?.get(from)
      if (!mark) return
      marks!.delete(from)
      marks!.set(to, { ...mark, live: true })
    },
  }
}
