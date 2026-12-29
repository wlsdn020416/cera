import { permissionRule } from './permission'
import { Answer, WorkerSettings, SaveWorkerSettings, OpenTerminal, TerminalAnswer } from '../wailsjs/go/main/App'
import { errorText } from './bridge'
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

const kinds: Record<string, string> = {
  permission: '실행 승인을 기다립니다', question: '질문에 대한 답을 기다립니다', auth: '인증을 기다립니다', trust: '폴더 신뢰 여부를 묻고 있습니다',
}

type Reply = 'yes' | 'no' | 'always'
const replies: Record<Reply, string> = { yes: '예를 보냈습니다', no: '아니오를 보냈습니다', always: '항상 허용하고 예를 보냈습니다' }

interface Asked {
  id: string
  project: string
  worker: BlockedWorker
  busy: boolean
  reply?: Reply // 방금 보낸 답
  error: string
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
        if (!saved.allow?.includes(rule)) throw new Error('규칙을 저장하지 못했습니다. Cera 데몬 버전을 확인하세요.')
        // 규칙을 저장하는 사이 다른 질문으로 바뀌었으면 그 질문에 답하지 않는다.
        if (!list.includes(q)) throw new Error('규칙은 저장했지만 질문이 이미 바뀌었습니다.')
      }
      const value = reply === 'no' ? 'no' : 'yes'
      if (w.task) await Answer(w.project, w.task, value, crypto.randomUUID())
      else await TerminalAnswer(w.address, value)
      q.reply = reply
      // 답이 먹지 않아 같은 질문이 그대로 남아 있으면 다시 답할 수 있게 한다.
      window.setTimeout(() => { if (list.includes(q)) { q.reply = undefined; refresh(q) } }, 5000)
    } catch (e) {
      q.error = errorText(e)
    } finally {
      q.busy = false
      refresh(q)
    }
  }

  function view(q: Asked) {
    const w = q.worker
    const node = element('section', undefined, 'card question')
    node.tabIndex = -1
    const title = element('h3', w.label)
    const status = element('p', undefined, 'card-status')
    const original = element('pre', w.msg)
    original.tabIndex = 0
    original.setAttribute('aria-label', '질문 원문')
    const error = element('p', undefined, 'card-error')
    error.setAttribute('role', 'alert')
    const buttons = element('div', undefined, 'card-actions')
    const open = element('button', '터미널 열기')
    open.onclick = async () => {
      q.error = ''
      try { await OpenTerminal(w.address, w.label) } catch (e) { q.error = errorText(e) }
      refresh(q)
    }
    const no = element('button', '아니오')
    no.onclick = () => void answer(q, 'no')
    const always = element('button', '항상 허용')
    const rule = permissionRule(w)
    always.title = rule ? '모든 프로젝트의 다음 Claude 작업자부터 허용 · ' + rule : ''
    always.onclick = () => void answer(q, 'always')
    const yes = element('button', '예', 'cyan')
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
      status.textContent = q.reply ? replies[q.reply] : q.busy ? '보내는 중…'
        : (kinds[w.kind] || '확인을 기다립니다') + (readable ? '' : ' · 원문은 터미널에서 확인하세요')
      error.textContent = q.error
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
        notify('blocked:' + q.id, '작업자가 답을 기다립니다 · ' + w.label, (kinds[w.kind] || '확인을 기다립니다') + (w.msg ? '\n' + w.msg : ''))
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
