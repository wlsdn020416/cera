import type { daemon } from '../wailsjs/go/models'
import { sameProject, type HcTerminal } from './bridge'
import type { BlockedWorker } from './blocked'
import { words } from './i18n'

/** 설정의 터미널 목록에서 고르는 작업자나 터미널 */
export interface Recipient {
  project: string
  task?: number
  address?: string
  session?: boolean // 앱에서 직접 띄운 터미널
  label: string
}

// 작업 목록에 없는 터미널도 기존 필터와 동일한 기준으로 수신자에 추가한다.
export function workerList(changed: () => void) {
  const workers = new Map<string, daemon.Worker>()

  function remove(address: string) {
    if (workers.delete(address)) changed()
  }

  function update(t: HcTerminal, project: string, all: boolean) {
    if (t.state === 'finished' && t.labels?.['cera.session'] === '1' && (!project || sameProject(t.labels?.['cera.project'] || '', project))) {
      window.dispatchEvent(new CustomEvent('cera:session-ended', { detail: { address: t.address, title: t.labels?.['cera.title'] || t.name || t.address } }))
    }
    const owner = t.labels?.['cera.project']
    if (t.state !== 'live' || (!all && (!owner || (project && !sameProject(owner, project))))) {
      remove(t.address)
    } else if (!workers.has(t.address)) return false
    else {
      const worker = workers.get(t.address)!
      const status = t.status?.state
      const kind = t.status?.kind || undefined
      const msg = t.status?.msg || undefined
      if (worker.name === t.name && worker.status === status && worker.agent === t.agent && worker.kind === kind && worker.msg === msg) return true
      workers.set(t.address, {
        ...worker, name: t.name, agent: t.agent, status, kind, msg, labels: t.labels ?? undefined,
        task: t.labels?.['cera.task'],
      })
      changed()
    }
    return true
  }

  function others(project: string, known: Set<string>) {
    const recipients: Recipient[] = []
    for (const w of workers.values()) {
      if (known.has(w.address)) continue
      const owner = w.labels?.['cera.project'] || project
      const task = Number(w.task || w.labels?.['cera.task']) || undefined
      const session = w.labels?.['cera.session'] === '1'
      recipients.push({
        label: [session ? '⌨ ' + (w.labels?.['cera.title'] || w.name || w.address) : w.name || w.address, !session && w.agent, task && '#' + task, w.address].filter(Boolean).join(' · '),
        address: w.address, task, project: owner, session,
      })
    }
    return recipients
  }

  function replace(next: daemon.Worker[]) {
    workers.clear()
    for (const w of next) workers.set(w.address, w)
  }
  // 이 프로젝트에서 답을 기다리는 작업자와 터미널(질문 카드용).
  function blocked(project: string) {
    const list: BlockedWorker[] = []
    for (const w of workers.values()) {
      const owner = w.labels?.['cera.project'] || ''
      if (w.status !== 'blocked' || !owner || (project && !sameProject(owner, project))) continue
      const task = Number(w.task || w.labels?.['cera.task']) || undefined
      const session = w.labels?.['cera.session'] === '1'
      list.push({
        address: w.address, project: owner, task, agent: session ? undefined : w.agent, kind: w.kind || '', msg: w.msg || '',
        // 읽을 때마다 지금 언어로 만든다.
        get label() { return session ? '⌨ ' + (w.labels?.['cera.title'] || w.name || w.address) : [task && words().workers.task(task), w.agent, w.address].filter(Boolean).join(' · ') },
      })
    }
    return list
  }
  return { replace, update, remove, others, blocked }
}
