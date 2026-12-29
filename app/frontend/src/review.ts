import { Decide, OpenTerminal, Retry, TaskDetail, TaskDiff } from '../wailsjs/go/main/App'
import type { daemon, engine, store } from '../wailsjs/go/models'
import type { questions } from './blocked'
import { errorText } from './bridge'
import { diffView } from './diffview'
import { lookup, say, worded, words, type Words } from './i18n'
import { markdown } from './markdown'
import { popup } from './popup'
import { bee } from './sprites'
import { canRetry } from './state'
import { byId, canDecide, element, statusText } from './ui'

const timestamp = (locale: string, ms: number) => new Date(ms).toLocaleString(locale, { hour12: false })

// Go의 json.RawMessage는 JSON 객체로 도착한다. 생성 타입의 바이트 배열도 허용한다.
function payload(raw: unknown) {
  if (Array.isArray(raw)) raw = new TextDecoder().decode(Uint8Array.from(raw))
  if (typeof raw === 'string') {
    try { raw = JSON.parse(raw) } catch { return { text: raw } }
  }
  return (raw && typeof raw === 'object' ? raw : {}) as Record<string, unknown>
}

// 리뷰 결과. 지적이 승인 버튼 바로 위에 보이도록 결정 칸에 둔다.
function reviewed(events: store.Event[]) {
  const last = events.filter(e => e.type === 'task.waiting_user' || (e.type === 'task.merging' && payload(e.data).auto_merge === true)).pop()
  if (!last) return []
  const { verdict, summary, findings } = payload(last.data)
  const list = Array.isArray(findings) ? findings : []
  if (!verdict && !summary && !list.length) return []
  const nodes: HTMLElement[] = [worded('h3', m => list.length ? m.review.resultWith(list.length) : m.review.result)]
  if (verdict) nodes.push(worded('strong', last.type === 'task.merging' ? m => m.review.passed : String(verdict)))
  // 지적을 요약보다 먼저 보인다.
  for (const finding of list) {
    const { severity, file, line, reason } = payload(finding)
    const location = [file, line].filter(Boolean).join(':')
    nodes.push(element('code', [severity, location].filter(Boolean).join(' · ')), element('p', String(reason || finding)))
  }
  if (summary) nodes.push(element('p', String(summary)))
  return nodes
}

function info(task: store.TaskRow, detail?: engine.TaskDetail, error?: string) {
  const name = element('h3', task.title)
  name.prepend(bee(task.agent))
  const meta = element('dl')
  const facts: [Words, Words | string | undefined][] = [
    [m => m.review.agent, task.agent],
    [m => m.review.model, task.model || (m => m.review.unassigned(lookup(m.sizes, task.size) ?? task.size))],
    [m => m.review.branch, task.branch],
    [m => m.review.worktree, task.worktree],
    [m => m.review.attempt, String(task.attempt)],
  ]
  if (task.check) facts.push([m => m.review.check, task.check])
  for (const [key, value] of facts) meta.append(worded('dt', key), worded('dd', value || '—'))
  const nodes: HTMLElement[] = [name]
  if (task.note) nodes.push(element('p', task.note, 'note'))
  nodes.push(meta)
  if (detail) {
    const section = element('section')
    const switches = (detail.events ?? []).filter(e => e.type === 'task.switched')
    if (switches.length) {
      section.append(worded('h3', m => m.switched))
      for (const e of switches) {
        const data = e.data as unknown as { from: string, to: string, auto: boolean }
        section.append(worded('p', m => m.dateTime(e.ms) + ' · ' + data.from + ' → ' + data.to + ' · ' + (data.auto ? m.automatic : m.manual)))
      }
    }
    const report = detail.reports.at(-1)
    section.append(worded('h3', m => m.review.lastReport), report
      ? element('p', report.summary) : worded('small', m => m.review.noReport))
    nodes.push(section)
  } else nodes.push(worded('p', error || (m => m.review.loadingInfo), 'hint'))
  byId('details').replaceChildren(...nodes)
}

function documentView(tab: string, data: engine.TaskDetail) {
  if (tab === 'spec' && data.spec) return markdown(data.spec)
  const root = element('article')
  if (tab === 'spec') {
    root.append(worded('p', m => m.review.noSpec))
    return root
  }
  const nothing = (text: Words) => root.append(say(document.createTextNode(''), text))
  if (tab === 'report') {
    for (const report of data.reports) {
      root.append(worded('h3', m => m.review.reportOf(report.status, report.attempt)),
        worded('small', m => timestamp(m.locale, report.ms)), element('p', report.summary))
      if (report.file) root.append(element('code', report.file))
    }
    if (!root.childElementCount) nothing(m => m.review.noReport)
  } else {
    for (const event of data.events) {
      root.append(element('h3', event.type), worded('small', m => [timestamp(m.locale, event.ms), event.source].filter(Boolean).join(' · ')))
      const data = payload(event.data)
      if (Object.keys(data).length) root.append(element('pre', JSON.stringify(data, null, 2)))
    }
    if (!root.childElementCount) nothing(m => m.review.noHistory)
  }
  return root
}

// 검토 팝업: 변경·보고·지시·기록과 작업 정보, 리뷰 결과를 보고 그 자리에서 승인·반려·다시 시도를 정한다.
// 쓰던 반려 의견은 작업마다 들고 있어 닫거나 다른 작업을 봐도 남는다.
export function reviewDialog(asks: ReturnType<typeof questions>, changed: (project: string, task?: store.TaskRow) => void, next: () => void) {
  const dialog = byId<HTMLDialogElement>('review')
  const pop = popup(dialog, { busy: () => busy, closed: leave })
  const content = byId('content')
  const approve = byId<HTMLButtonElement>('approve')
  const reject = byId<HTMLButtonElement>('reject')
  const retry = byId<HTMLButtonElement>('retry-task')
  const resolve = byId<HTMLButtonElement>('resolve')
  const comment = byId<HTMLTextAreaElement>('comment')
  const cancel = byId<HTMLButtonElement>('cancel')
  const submit = byId<HTMLButtonElement>('send-reject')
  const error = byId('decision-error')
  const more = byId<HTMLButtonElement>('review-next')
  const terminal = byId<HTMLButtonElement>('review-terminal')
  const close = byId<HTMLButtonElement>('review-close')
  const ask = byId('review-question')
  const findings = byId('review-findings')
  const tabs = Array.from(dialog.querySelectorAll<HTMLButtonElement>('[data-tab]'))
  const comments = new Map<string, string>()
  let project = ''
  let run: daemon.RunView | undefined
  let task: store.TaskRow | undefined
  let tab = 'diff'
  let detail: engine.TaskDetail | undefined
  let detailError = ''
  let version = 0
  let diffVersion = 0
  let diff: engine.TaskDiff | undefined
  let question: { id: string, node: HTMLElement, drop(): void } | undefined
  let rejecting = false
  let busy = false
  let ready = false

  const key = () => project + '|' + task?.id

  function controls() {
    const again = !!task && canRetry(task)
    const decide = !!task && canDecide(task.state)
    const conflict = task?.state === 'conflict'
    byId('decision').hidden = !decide && !again
    byId('actions').hidden = decide && rejecting
    byId('rejection').hidden = !decide || !rejecting
    approve.hidden = reject.hidden = !decide
    resolve.hidden = !conflict
    say(approve, conflict ? m => m.review.mergeAgain : m => m.review.approve)
    retry.hidden = !again
    say(retry, task?.state === 'interrupted' ? m => m.review.continue : m => m.review.retry)
    for (const b of [approve, reject, retry, resolve, submit]) b.disabled = busy || !ready
    // 리뷰 지적을 보기 전에 승인하지 않게 한다. 읽지 못했으면 그 사실을 보이고 승인할 수 있다.
    if (!detail && !detailError) approve.disabled = true
    comment.readOnly = cancel.disabled = close.disabled = more.disabled = busy
    terminal.hidden = !task?.terminal || task.state === 'merged'
  }

  function startRejecting(text = '') {
    rejecting = true
    if (!comment.value.trim()) comment.value = text
    comments.set(key(), comment.value)
    say(error, '')
    controls()
    comment.focus()
  }

  // 결정을 보내는 동안에는 닫히지 않는다. 성공하면 닫고, 실패하면 이유를 남긴다.
  async function send(action: (path: string, id: number) => Promise<store.TaskRow>, after?: () => void) {
    if (!ready || busy || !task) return
    const path = project
    busy = true
    say(error, '')
    controls()
    let updated: store.TaskRow | undefined
    try {
      updated = await action(path, task.id)
      after?.()
    } catch (e) {
      say(error, () => errorText(e))
    } finally {
      busy = false
      controls()
    }
    if (updated) pop.close()
    changed(path, updated)
  }

  function decide(accept: boolean) {
    if (!task || !canDecide(task.state)) return
    const text = comment.value.trim()
    if (!accept && !text) {
      say(error, m => m.review.needComment)
      comment.focus()
      return
    }
    const id = key()
    void send((path, id) => Decide(path, id, accept ? 'approve' : 'reject', accept ? '' : text, crypto.randomUUID()), () => {
      comments.delete(id)
      rejecting = false
      comment.value = ''
    })
  }

  retry.onclick = () => { if (task && canRetry(task)) void send((path, id) => Retry(path, id, crypto.randomUUID())) }
  approve.onclick = () => decide(true)
  reject.onclick = () => startRejecting()
  // 충돌은 그 작업자에게 푸는 방법을 적어 돌려보낸다. 보내기 전에 고칠 수 있다.
  resolve.onclick = () => startRejecting(words().review.howResolve(run?.branch || 'cera/run-' + run?.id)
    + (task?.note ? '\n' + task.note : ''))
  submit.onclick = () => decide(false)
  cancel.onclick = () => {
    rejecting = false
    comment.value = ''
    comments.delete(key())
    say(error, '')
    controls()
    reject.focus()
  }
  comment.oninput = () => { comments.set(key(), comment.value) }
  comment.onkeydown = e => {
    if (e.key !== 'Enter' || e.shiftKey || e.isComposing || e.keyCode === 229) return
    e.preventDefault()
    if (!e.repeat && !submit.disabled) decide(false)
  }
  close.onclick = () => { if (!busy) pop.close() }
  more.onclick = () => { if (!busy) next() }
  terminal.onclick = async () => {
    if (!task?.terminal) return
    try { await OpenTerminal(task.terminal, task.title) } catch (e) { say(error, () => errorText(e)) }
  }
  // 승인·반려 단축키는 이 팝업에서만 동작한다.
  dialog.addEventListener('keydown', event => {
    if (event.ctrlKey || event.altKey || event.metaKey || event.shiftKey || event.isComposing || event.keyCode === 229 || event.repeat) return
    if ((event.target as HTMLElement).closest?.('input, textarea, select, [contenteditable]') || rejecting) return
    const button = { a: approve, r: reject }[event.key.toLowerCase()]
    if (!button || button.hidden || button.disabled || byId('decision').hidden) return
    event.preventDefault()
    button.click()
  })

  function showDocument() {
    if (tab === 'diff') return
    const scroll = content.scrollTop
    content.replaceChildren(detail ? documentView(tab, detail)
      : worded('p', detailError || (m => m.review.loading), 'hint'))
    content.scrollTop = scroll
  }

  async function showDiff() {
    if (!task || tab !== 'diff') return
    const request = ++diffVersion
    if (!diff) content.replaceChildren(worded('p', m => m.review.loadingChanges, 'hint'))
    try {
      const next = await TaskDiff(project, task.id)
      if (request !== diffVersion) return
      if (diff?.diff === next.diff && diff?.stat === next.stat && diff?.truncated === next.truncated
        && JSON.stringify(diff?.files) === JSON.stringify(next.files)) return
      diff = next
      content.replaceChildren(diffView(next))
    } catch (e) {
      if (request !== diffVersion) return
      diff = undefined
      content.replaceChildren(element('p', errorText(e), 'hint'))
    }
  }

  function pickTab(name: string) {
    tab = name
    for (const item of tabs) item.setAttribute('aria-selected', String(item.dataset.tab === name))
    diffVersion++
    diff = undefined
    content.scrollTop = 0
    if (tab === 'diff') void showDiff()
    else showDocument()
  }
  for (const button of tabs) button.onclick = () => { if (tab !== button.dataset.tab) pickTab(button.dataset.tab!) }

  function showQuestion() {
    const latest = task && asks.forTask(task.id)
    if (latest && question && latest.id === question.id) {
      latest.drop()
      return
    }
    question?.drop()
    question = latest
    ask.replaceChildren(...(latest ? [latest.node] : []))
  }

  function leave() {
    version++
    diffVersion++
    question?.drop()
    question = undefined
    ask.replaceChildren()
  }

  async function load() {
    if (!task) return
    const request = ++version
    const current = task
    byId('context').textContent = '#' + current.id + ' · ' + current.title
    const badge = byId('badge')
    badge.dataset.state = current.state
    say(badge, () => statusText(current.state, current.depends_on))
    controls()
    showQuestion()
    info(current, detail)
    if (tab === 'diff') void showDiff()
    else if (!detail) showDocument()
    try {
      const result = await TaskDetail(project, current.id)
      if (request !== version) return
      result.events = (result.events ?? []).sort((a, b) => a.ms - b.ms || a.seq - b.seq)
      result.reports = (result.reports ?? []).sort((a, b) => a.ms - b.ms || a.id - b.id)
      detail = result
      detailError = ''
    } catch (e) {
      if (request !== version) return
      detail = undefined
      detailError = errorText(e)
    }
    info(current, detail, detailError)
    findings.replaceChildren(...(detail ? reviewed(detail.events) : [worded('p', m => m.review.resultUnread)]))
    controls()
    showDocument()
  }

  return {
    open(path: string, nextRun: daemon.RunView, nextTask: store.TaskRow) {
      if (busy || (!pop.isOpen() && !pop.open())) return
      project = path
      run = nextRun
      task = nextTask
      detail = diff = undefined
      detailError = ''
      say(error, '')
      findings.replaceChildren(worded('p', m => m.review.loadingResult))
      byId('details').scrollTop = 0
      comment.value = comments.get(key()) ?? ''
      rejecting = !!comment.value.trim()
      pickTab('diff')
      void load()
    },
    /** 새로 읽은 실행을 열려 있는 팝업에 반영한다. */
    sync(path: string, runs: daemon.RunView[], waiting: number) {
      if (!pop.isOpen()) return
      if (path !== project) { if (!busy) pop.close(); return }
      const owner = runs.find(r => r.tasks.some(t => t.id === task?.id))
      const latest = owner?.tasks.find(t => t.id === task?.id)
      more.hidden = !waiting
      say(more, m => m.review.next(waiting))
      if (!owner || !latest) return
      run = owner
      const same = JSON.stringify(latest) === JSON.stringify(task)
      task = latest
      if (same) showQuestion()
      else void load()
    },
    current: () => pop.isOpen() ? task?.id : undefined,
    ready(value: boolean) { ready = value; controls() },
  }
}
