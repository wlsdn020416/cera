import { Decide, Retry, TaskDetail, TaskDiff } from '../wailsjs/go/main/App'
import type { engine, store } from '../wailsjs/go/models'
import { errorText } from './bridge'
import { diffView } from './diffview'
import { markdown } from './markdown'
import { bee } from './sprites'
import { byId, canDecide, element, statusText } from './ui'

function timestamp(ms: number) {
  return new Date(ms).toLocaleString('ko-KR', { hour12: false })
}

// Go의 json.RawMessage는 JSON 객체로 도착한다. 생성 타입의 바이트 배열도 허용한다.
function payload(raw: unknown) {
  if (Array.isArray(raw)) raw = new TextDecoder().decode(Uint8Array.from(raw))
  if (typeof raw === 'string') {
    try { raw = JSON.parse(raw) } catch { return { text: raw } }
  }
  return (raw && typeof raw === 'object' ? raw : {}) as Record<string, unknown>
}

function review(events: store.Event[]) {
  const section = element('section')
  section.append(element('h3', '리뷰 결과'))
  const last = events.filter(e => e.type === 'task.waiting_user' || (e.type === 'task.merging' && payload(e.data).auto_merge === true)).pop()
  if (!last) {
    section.append(element('small', '아직 리뷰 결과가 없습니다.'))
    return section
  }
  const { verdict, summary, findings } = payload(last.data)
  if (verdict) section.append(element('strong', last.type === 'task.merging' ? '리뷰 통과 · 조건부 자동 병합' : String(verdict)))
  if (summary) section.append(element('p', String(summary)))
  if (Array.isArray(findings)) for (const finding of findings) {
    const { severity, file, line, reason } = payload(finding)
    const location = [file, line].filter(Boolean).join(':')
    section.append(element('code', [severity, location].filter(Boolean).join(' · ')),
      element('p', String(reason || finding)))
  }
  if (!section.children[1]) section.append(element('small', '상태 안내를 확인하세요.'))
  return section
}

function info(task: store.TaskRow, detail?: engine.TaskDetail, error?: string) {
  const name = element('h3', task.title)
  name.prepend(bee(task.agent))
  const meta = element('dl')
  for (const [key, value] of [
    ['에이전트', task.agent], ['크기·모델', task.model || (sizeText[task.size] ?? task.size) + ' (배정 전)'], ['브랜치', task.branch], ['Worktree', task.worktree],
    ['시도 번호', String(task.attempt)], ['검사 명령', task.check],
  ]) {
    if (key === '검사 명령' && !value) continue
    meta.append(element('dt', key), element('dd', value || '—'))
  }
  const nodes: HTMLElement[] = [name, meta]
  if (task.note) nodes.push(element('p', task.note, 'note'))
  if (detail) {
    const section = element('section')
    const report = detail.reports.at(-1)
    section.append(element('h3', '마지막 보고'), report
      ? element('p', report.summary) : element('small', '아직 보고가 없습니다.'))
    nodes.push(section, review(detail.events))
  } else nodes.push(element('p', error || '상세 정보를 읽는 중…', 'hint'))
  byId('details').replaceChildren(...nodes)
}

function documentView(tab: string, data: engine.TaskDetail) {
  if (tab === 'spec') return markdown(data.spec || '지시 내용이 없습니다.')
  const root = element('article')
  if (tab === 'report') {
    for (const report of data.reports) {
      root.append(element('h3', report.status + ' · 시도 ' + report.attempt),
        element('small', timestamp(report.ms)), element('p', report.summary))
      if (report.file) root.append(element('code', report.file))
    }
    if (!root.childElementCount) root.append('아직 보고가 없습니다.')
  } else {
    for (const event of data.events) {
      const meta = [timestamp(event.ms), event.source].filter(Boolean).join(' · ')
      root.append(element('h3', event.type), element('small', meta))
      const data = payload(event.data)
      if (Object.keys(data).length) root.append(element('pre', JSON.stringify(data, null, 2)))
    }
    if (!root.childElementCount) root.append('아직 기록이 없습니다.')
  }
  return root
}

const sizeText: Record<string, string> = { small: '작음', medium: '보통', large: '큼' }

export function taskPanel(changed: (project: string, task?: store.TaskRow) => void) {
  const content = byId('content')
  const approve = byId<HTMLButtonElement>('approve')
  const reject = byId<HTMLButtonElement>('reject')
  const retry = byId<HTMLButtonElement>('retry-task')
  const canRetry = ({ state, reported_block }: store.TaskRow) => state === 'failed' || state === 'send_failed' || state === 'timed_out' || state === 'interrupted' || !!reported_block
  const comment = byId<HTMLInputElement>('comment')
  const cancel = byId<HTMLButtonElement>('cancel')
  const error = byId('decision-error')
  const tabs = Array.from(document.querySelectorAll<HTMLButtonElement>('[data-tab]'))
  let project = ''
  let task: store.TaskRow | undefined
  let tab = 'diff'
  let detail: engine.TaskDetail | undefined
  let detailError = ''
  let version = 0
  let diffVersion = 0
  let diff: engine.TaskDiff | undefined
  let busy = false
  let ready = false

  function controls() {
    const again = !!task && canRetry(task)
    byId('decision').hidden = !task || !(canDecide(task.state) || again)
    approve.hidden = reject.hidden = again
    retry.hidden = !again
    retry.textContent = task?.state === 'interrupted' ? '▶ 이어서 하기' : '↻ 다시 시도'
    approve.disabled = reject.disabled = retry.disabled = busy || !ready
    comment.readOnly = cancel.disabled = busy
  }

  function rejecting(active: boolean) {
    byId('actions').hidden = active
    byId('rejection').hidden = !active
    error.textContent = ''
    if (active) comment.focus()
    else comment.value = ''
  }

  async function decide(accept: boolean) {
    const current = task
    const path = project
    if (!ready || busy || !current || !canDecide(current.state)) return
    if (!accept && !comment.value.trim()) {
      error.textContent = '반려 의견을 입력해 주세요.'
      return
    }
    busy = true
    controls()
    error.textContent = ''
    try {
      const updated = await Decide(path, current.id, accept ? 'approve' : 'reject',
        accept ? '' : comment.value.trim(), crypto.randomUUID())
      if (project === path && task?.id === current.id) rejecting(false)
      changed(path, updated)
    } catch (e) {
      if (project === path && task?.id === current.id) error.textContent = errorText(e)
      changed(path)
    } finally {
      busy = false
      controls()
    }
  }

  async function again() {
    const current = task
    const path = project
    if (!ready || busy || !current || !canRetry(current)) return
    busy = true
    controls()
    error.textContent = ''
    try {
      changed(path, await Retry(path, current.id, crypto.randomUUID()))
    } catch (e) {
      if (project === path && task?.id === current.id) error.textContent = errorText(e)
      changed(path)
    } finally {
      busy = false
      controls()
    }
  }

  retry.onclick = () => void again()
  approve.onclick = () => void decide(true)
  reject.onclick = () => rejecting(true)
  cancel.onclick = () => rejecting(false)
  comment.onkeydown = e => {
    if (busy || e.isComposing || e.keyCode === 229 || e.repeat) return
    if (e.key === 'Enter') void decide(false)
    if (e.key === 'Escape') rejecting(false)
  }

  function showDocument() {
    if (tab === 'diff') return
    const scroll = content.scrollTop
    content.replaceChildren(detail ? documentView(tab, detail)
      : element('p', detailError || '읽는 중…', 'hint'))
    content.scrollTop = scroll
  }

  async function showDiff() {
    if (!task || tab !== 'diff') return
    const request = ++diffVersion
    if (!diff) content.replaceChildren(element('p', '변경 내용을 읽는 중…', 'hint'))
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

  for (const button of tabs) {
    button.onclick = () => {
      if (tab === button.dataset.tab) return
      tab = button.dataset.tab!
      for (const item of tabs) item.setAttribute('aria-selected', String(item === button))
      diffVersion++
      diff = undefined
      content.scrollTop = 0
      if (!task) return
      if (tab === 'diff') void showDiff()
      else showDocument()
    }
  }

  async function select(path: string, next?: store.TaskRow) {
    const request = ++version
    diffVersion++
    if (path !== project || next?.id !== task?.id) {
      rejecting(false)
      detail = diff = undefined
      detailError = ''
      content.replaceChildren()
      byId('details').scrollTop = 0
    }
    project = path
    task = next
    controls()
    byId('welcome').hidden = !!task
    content.hidden = !task
    byId('context').textContent = task ? '#' + task.id + ' · ' + task.title : ''
    const badge = byId('badge')
    badge.dataset.state = task?.state || ''
    badge.textContent = task ? statusText(task.state, task.depends_on) : ''
    if (!task) {
      byId('details').replaceChildren(element('p', '작업을 선택하면 담당 일벌과 리뷰 결과를 확인할 수 있습니다.', 'hint'))
      return
    }
    if (!canDecide(task.state)) rejecting(false)
    info(task, detail)
    if (tab === 'diff') void showDiff()
    else if (!detail) showDocument()
    try {
      const result = await TaskDetail(project, task.id)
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
    info(task, detail, detailError)
    showDocument()
  }

  return { select, ready(value: boolean) { ready = value; controls() } }
}
