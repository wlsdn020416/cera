import { permissionRule } from './permission'
import { Answer, WorkerSettings, SaveWorkerSettings, OpenTerminal, TerminalAnswer } from '../wailsjs/go/main/App'
import { errorText } from './bridge'
import { lookup, say, worded, words, WordsError, type Messages, type Words } from './i18n'
import { notify } from './notify'
import { element } from './ui'

export interface BlockedWorker {
  address: string
  project: string
  task?: number
  label: string
  agent?: string
  kind: string
  msg: string
}

const kindText = (m: Messages, kind: string) => lookup(m.blocked.kinds, kind) ?? m.blocked.other

type Reply = keyof Messages['blocked']['replies']

interface Asked {
  id: string
  project: string
  worker: BlockedWorker
  busy: boolean
  reply?: Reply // 방금 보낸 답
  error: Words | ''
  views: Set<() => void>
}

export interface Question { id: string, node: HTMLElement, live: boolean }

const same = (a: BlockedWorker, b: BlockedWorker) => a.address === b.address && a.kind === b.kind && a.msg === b.msg

// 작업자 질문 카드: 권한·신뢰·질문 창에서 기다리는 터미널의 원문을 보여 주고 그 자리에서 답한다.
// 원문을 받지 못했으면 답 버튼 없이 터미널을 열게 한다. 대화와 검토 팝업이 같은 질문의 상태를 함께 쓴다.
export function questions() {
  let list: Asked[] = []
  const done: Asked[] = [] // 여기서 답해 끝난 질문(최근 것만)
  const nodes = new Map<string, HTMLElement>()
  let serial = 0
  let ready = false

  const refresh = (q: Asked) => q.views.forEach(draw => draw())

  async function answer(q: Asked, reply: Reply) {
    const w = q.worker
    if (q.busy || q.reply || !ready || !w.msg.trim() || !list.includes(q)) return
    const rule = reply === 'always' ? permissionRule(w) : undefined
    if (reply === 'always' && !rule) return
    q.busy = true
    q.error = ''
    refresh(q)
    try {
      if (rule) {
        const { settings } = await WorkerSettings(w.project, false)
        settings.allow = [...new Set([...(settings.allow ?? []), rule])]
        const saved = await SaveWorkerSettings(settings)
        if (!saved.allow?.includes(rule)) throw new WordsError(m => m.blocked.ruleUnsaved)
        // 규칙을 저장하는 사이 다른 질문으로 바뀌었으면 그 질문에 답하지 않는다.
        if (!list.includes(q)) throw new WordsError(m => m.blocked.changed)
      }
      const value = reply === 'no' ? 'no' : 'yes'
      if (w.task) await Answer(w.project, w.task, value, crypto.randomUUID())
      else await TerminalAnswer(w.address, value)
      q.reply = reply
      // 답이 먹지 않아 같은 질문이 그대로 남아 있으면 다시 답할 수 있게 한다.
      window.setTimeout(() => { if (list.includes(q)) { q.reply = undefined; refresh(q) } }, 5000)
    } catch (e) {
      q.error = () => errorText(e)
    } finally {
      q.busy = false
      refresh(q)
    }
  }

  function view(q: Asked) {
    const w = q.worker
    const node = element('section', undefined, 'card question')
    node.tabIndex = -1
    const title = worded('h3', () => w.label)
    const status = element('p', undefined, 'card-status')
    const original = element('pre', w.msg)
    original.tabIndex = 0
    say(original, m => m.blocked.original, 'aria-label')
    const error = element('p', undefined, 'card-error')
    error.setAttribute('role', 'alert')
    const buttons = element('div', undefined, 'card-actions')
    const open = worded('button', m => m.openTerminal)
    open.onclick = async () => {
      q.error = ''
      try { await OpenTerminal(w.address, w.label) } catch (e) { q.error = () => errorText(e) }
      refresh(q)
    }
    const no = worded('button', m => m.blocked.no)
    no.onclick = () => void answer(q, 'no')
    const always = worded('button', m => m.blocked.always)
    const rule = permissionRule(w)
    if (rule) say(always, m => m.blocked.alwaysHint(rule), 'title')
    always.onclick = () => void answer(q, 'always')
    const yes = worded('button', m => m.blocked.yes, 'cyan')
    yes.onclick = () => void answer(q, 'yes')
    const readable = !!w.msg.trim()
    original.hidden = !readable
    buttons.append(open, ...(readable ? [no, ...(rule ? [always] : []), yes] : []))
    node.append(title, status, original, error, buttons)
    // 원문이 보이는 이 카드에 초점이 있을 때만 Y/N으로 답한다.
    node.onkeydown = event => {
      if (event.ctrlKey || event.altKey || event.metaKey || event.shiftKey || event.isComposing || event.keyCode === 229 || event.repeat) return
      const key = event.key.toLowerCase()
      if (!readable || (key !== 'y' && key !== 'n')) return
      event.preventDefault()
      void answer(q, key === 'y' ? 'yes' : 'no')
    }
    function draw() {
      const live = list.includes(q)
      const focused = node.contains(document.activeElement)
      node.dataset.state = live ? 'blocked' : 'answered'
      const { reply, busy } = q
      say(status, m => reply ? m.blocked.replies[reply] : busy ? m.blocked.sending
        : readable ? kindText(m, w.kind) : m.blocked.unreadable(kindText(m, w.kind)))
      say(error, q.error)
      buttons.hidden = !live
      for (const b of [no, always, yes]) b.disabled = !ready || q.busy || !!q.reply
      // 누른 버튼이 꺼지거나 사라져도 초점이 카드에 남게 한다.
      const active = document.activeElement
      if (focused && (!node.contains(active) || active?.matches(':disabled') || active?.closest('[hidden]'))) node.focus()
    }
    q.views.add(draw)
    draw()
    return { node, drop: () => q.views.delete(draw) }
  }

  function nodeOf(q: Asked) {
    let node = nodes.get(q.id)
    if (!node) nodes.set(q.id, node = view(q).node)
    return node
  }

  return {
    sync(project: string, workers: BlockedWorker[]) {
      const before = list
      list = workers.map(w => {
        const old = before.find(q => q.project === project && same(q.worker, w))
        if (old) return old
        const q: Asked = { id: 'ask' + ++serial, project, worker: w, busy: false, error: '', views: new Set() }
        notify('blocked:' + q.id, words().blocked.notice(w.label), kindText(words(), w.kind) + (w.msg ? '\n' + w.msg : ''))
        return q
      })
      for (const q of before) {
        if (list.includes(q)) continue
        if (q.reply || q.busy) done.push(q)
        else nodes.delete(q.id)
        refresh(q)
      }
      while (done.length > 3) nodes.delete(done.shift()!.id)
    },
    ready(value: boolean) {
      ready = value
      list.forEach(refresh)
    },
    live: () => list.map(q => q.worker),
    /** 대화에 놓을 카드. 여기서 답한 질문은 결과만 남는다. */
    cards: (project: string): Question[] => [...done.filter(q => q.project === project), ...list].map(q => ({ id: q.id, node: nodeOf(q), live: list.includes(q) })),
    /** 검토 팝업에 따로 그릴 카드 */
    forTask(task: number) {
      const q = list.find(q => q.worker.task === task)
      return q && { id: q.id, ...view(q) }
    },
    focus(w: BlockedWorker) {
      const q = list.find(q => same(q.worker, w))
      if (!q) return
      const node = nodeOf(q)
      node.scrollIntoView({ block: 'nearest' })
      node.focus()
    },
  }
}
