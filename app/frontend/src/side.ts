import type { daemon, store } from '../wailsjs/go/models'
import { errorText } from './bridge'
import { canArchive, isFinished, runStatus, runTitle } from './state'
import { arrange, byId, element, statusText } from './ui'

interface Row { node: HTMLButtonElement, title: HTMLElement, status: HTMLElement, need: HTMLElement }

/** 사이드바 목록의 한 줄: 제목, 짧은 상태, 확인 필요 표시 */
export function sideRow(): Row {
  const node = element('button')
  const text = element('span')
  const title = element('span', undefined, 'side-title')
  const status = element('small')
  const need = element('span', undefined, 'need-mark')
  text.append(title, status)
  node.append(text, need)
  return { node, title, status, need }
}

// 사이드바의 실행 목록. 고른 실행이 작업 패널에 없으면(초안, 지난 실행) 그 작업을 바로 아래에 펼친다.
// 끝난 실행과 초안은 목록에서 치울 수 있고, 치운 실행은 맨 아래에서 되돌린다. 기록은 지우지 않는다.
export function runList(choose: (run: daemon.RunView) => void, review: (task: store.TaskRow) => void, archive: (runs: number[], archived: boolean) => Promise<void>) {
  const list = byId('runs')
  const rows = new Map<number, Row>()
  const tasks = element('div', undefined, 'side-tasks')
  tasks.setAttribute('role', 'group')
  tasks.setAttribute('aria-label', '고른 실행의 작업')
  let drawn = ''

  const tidy = byId<HTMLButtonElement>('runs-tidy')
  const toggle = byId<HTMLButtonElement>('runs-archived')
  const old = byId('archived')
  const error = byId('runs-error')
  let finished: number[] = []
  let archived: daemon.RunView[] = []
  let busy = false
  let open = false

  async function move(ids: number[], away: boolean) {
    if (busy || !ids.length) return
    busy = true
    error.textContent = ''
    tidy.disabled = true
    try {
      await archive(ids, away)
    } catch (e) {
      error.textContent = errorText(e)
    } finally {
      busy = tidy.disabled = false
    }
  }
  tidy.onclick = () => void move(finished, true)
  toggle.onclick = () => { open = !open; showArchived() }

  function showArchived() {
    toggle.hidden = !archived.length
    toggle.textContent = '치운 실행 ' + archived.length
    toggle.setAttribute('aria-expanded', String(open))
    old.hidden = !open || !archived.length
    old.replaceChildren(...archived.map(r => {
      const row = element('div')
      const title = element('span', runTitle(r))
      title.title = '#' + r.id + ' ' + runTitle(r)
      const back = element('button', '되돌리기')
      back.setAttribute('aria-label', runTitle(r) + ' 되돌리기')
      back.onclick = () => void move([r.id], false)
      row.append(title, back)
      return row
    }))
  }

  // inPanel이면 작업은 작업 패널에 있으므로 치우기만 보인다.
  function showTasks(run: daemon.RunView | undefined, inPanel: boolean) {
    const items = inPanel ? [] : run?.tasks ?? []
    // 바뀌지 않았으면 다시 만들지 않아 초점이 남는다.
    const key = JSON.stringify([run?.id, run && canArchive(run), items])
    if (key === drawn) return
    drawn = key
    tasks.replaceChildren(...items.map(t => {
      const row = element('button')
      row.title = t.title
      row.dataset.state = t.state
      row.append(element('span', t.title), element('span', statusText(t.state, t.depends_on), 'badge'))
      row.onclick = () => review(t)
      return row
    }))
    if (run && canArchive(run)) {
      const away = element('button', '목록에서 치우기', 'side-archive')
      away.onclick = () => void move([run.id], true)
      tasks.append(away)
    }
  }

  return {
    /** 치운 실행 목록을 바꾼다. */
    archived(next: daemon.RunView[]) {
      archived = next
      showArchived()
    },
    render(runs: daemon.RunView[], selected: number | undefined, shown: number | undefined, needs: Map<number, number>) {
      const ids = new Set(runs.map(r => r.id))
      for (const id of rows.keys()) if (!ids.has(id)) rows.delete(id)
      const nodes: HTMLElement[] = []
      showTasks(runs.find(r => r.id === selected), selected === shown)
      finished = runs.filter(isFinished).map(r => r.id)
      tidy.hidden = !finished.length
      for (const r of runs) {
        let row = rows.get(r.id)
        if (!row) rows.set(r.id, row = sideRow())
        const waiting = needs.get(r.id) ?? 0
        row.node.dataset.run = String(r.id)
        row.node.title = runTitle(r)
        row.node.onclick = () => choose(r)
        row.node.setAttribute('aria-current', String(r.id === selected))
        row.title.textContent = runTitle(r)
        row.status.textContent = '#' + r.id + ' · ' + runStatus(r)
        row.need.textContent = waiting ? '확인 필요 ' + waiting : ''
        nodes.push(row.node)
        if (r.id === selected && tasks.childElementCount) nodes.push(tasks)
      }
      arrange(list, nodes.length ? nodes : [element('small', '없음')])
    },
  }
}
