import type { daemon, store } from '../wailsjs/go/models'
import { runStatus } from './state'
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
export function runList(choose: (run: daemon.RunView) => void, review: (task: store.TaskRow) => void) {
  const list = byId('runs')
  const rows = new Map<number, Row>()
  const tasks = element('div', undefined, 'side-tasks')
  tasks.setAttribute('role', 'group')
  tasks.setAttribute('aria-label', '고른 실행의 작업')
  let drawn = ''

  function showTasks(items: store.TaskRow[]) {
    // 바뀌지 않았으면 다시 만들지 않아 초점이 남는다.
    const key = JSON.stringify(items)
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
  }

  return {
    render(runs: daemon.RunView[], selected: number | undefined, shown: number | undefined, needs: Map<number, number>) {
      const ids = new Set(runs.map(r => r.id))
      for (const id of rows.keys()) if (!ids.has(id)) rows.delete(id)
      const nodes: HTMLElement[] = []
      showTasks(runs.find(r => r.id === selected && r.id !== shown)?.tasks ?? [])
      for (const r of runs) {
        let row = rows.get(r.id)
        if (!row) rows.set(r.id, row = sideRow())
        const waiting = needs.get(r.id) ?? 0
        row.node.dataset.run = String(r.id)
        row.node.title = r.goal
        row.node.onclick = () => choose(r)
        row.node.setAttribute('aria-current', String(r.id === selected))
        row.title.textContent = r.goal.trim().split('\n')[0] || '실행 #' + r.id
        row.status.textContent = '#' + r.id + ' · ' + runStatus(r)
        row.need.textContent = waiting ? '확인 필요 ' + waiting : ''
        nodes.push(row.node)
        if (r.id === selected && tasks.childElementCount) nodes.push(tasks)
      }
      arrange(list, nodes.length ? nodes : [element('small', '없음')])
    },
  }
}
