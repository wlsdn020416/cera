import type { daemon } from '../wailsjs/go/models'
import type { HcTerminal } from './bridge'
import { paintIcons, workerBee } from './pixel'

function projectKey(path: string) {
  return path.replace(/[\\/]+$/, '').toLowerCase()
}

function toWorker(t: HcTerminal, project: string, all: boolean): daemon.Worker | undefined {
  const owner = t.labels?.['cera.project']
  if (t.state !== 'live') return
  if (!all && (!owner || (project && projectKey(owner) !== projectKey(project)))) return
  return {
    address: t.address, name: t.name, agent: t.agent || t.status?.app,
    state: t.state, status: t.status?.state, kind: t.status?.kind,
    turn: t.turn, cwd: t.cwd, labels: t.labels ?? undefined,
    where: t.labels?.where, task: t.labels?.['cera.task'],
  }
}

const states = new Map([
  ['idle', '○ 대기'], ['working', '◆ 작업 중'], ['done', '✓ 완료'],
  ['blocked', '! 막힘'], ['error', '× 오류'],
])
const kinds = new Map([['permission', '승인'], ['question', '질문'], ['auth', '인증']])

function fillCard(card: HTMLButtonElement, worker: daemon.Worker) {
  const { name, address, agent, where, status, kind } = worker
  const avatar = card.querySelector<HTMLElement>('.avatar')!
  if (avatar.dataset.agent !== (agent || '')) {
    avatar.dataset.agent = agent || ''
    avatar.replaceChildren(workerBee(agent || ''))
  }
  card.querySelector('.name')!.textContent = name || address
  card.querySelector('.address')!.textContent = name ? address : ''
  card.querySelector('.agent')!.textContent = agent || '에이전트 미상'
  card.querySelector('.where span:last-child')!.textContent = where || '위치 미지정'
  const badge = card.querySelector<HTMLElement>('.status')!
  badge.dataset.state = status || ''
  badge.textContent = states.get(status || '') || '상태 미상'
  if (status === 'blocked' && kind) badge.textContent += ` · ${kinds.get(kind) || kind}`
  card.title = [name, address, agent, where, badge.textContent].filter(Boolean).join(' · ')
}

export function workerList(onSelect: (worker?: daemon.Worker) => void) {
  const list = document.querySelector<HTMLElement>('#workers')!
  const template = document.querySelector<HTMLTemplateElement>('#card')!
  const count = document.querySelector<HTMLElement>('#count')!
  const empty = document.querySelector<HTMLElement>('#empty-list')!
  const cards = new Map<string, HTMLButtonElement>()
  const workers = new Map<string, daemon.Worker>()
  let selected: string | undefined
  paintIcons(template.content)

  function select(address?: string) {
    if (selected) cards.get(selected)?.setAttribute('aria-pressed', 'false')
    selected = address
    if (selected) cards.get(selected)?.setAttribute('aria-pressed', 'true')
    onSelect(address ? workers.get(address) : undefined)
  }

  function showCount() {
    count.textContent = String(workers.size)
    empty.hidden = workers.size !== 0
  }

  function put(worker: daemon.Worker) {
    const { address } = worker
    workers.set(address, worker)
    let card = cards.get(address)
    if (!card) {
      card = template.content.firstElementChild!.cloneNode(true) as HTMLButtonElement
      card.setAttribute('aria-pressed', 'false')
      card.addEventListener('click', () => select(address))
      cards.set(address, card)
    }
    fillCard(card, worker)
    if (address === selected) onSelect(worker)
    return card
  }

  function remove(address: string) {
    if (address === selected) select()
    cards.get(address)?.remove()
    cards.delete(address)
    workers.delete(address)
    showCount()
  }

  function replace(next: daemon.Worker[]) {
    const addresses = new Set(next.map(worker => worker.address))
    for (const address of workers.keys()) {
      if (!addresses.has(address)) remove(address)
    }
    // 기존 버튼은 유지해 키보드 포커스가 사라지지 않게 한다.
    next.forEach((worker, index) => {
      const card = put(worker)
      if (list.children[index] !== card) list.insertBefore(card, list.children.item(index))
    })
    showCount()
  }

  function update(t: HcTerminal, project: string, all: boolean) {
    const worker = toWorker(t, project, all)
    if (!worker) remove(t.address)
    else if (!workers.has(t.address)) return false
    else put(worker)
    return true
  }

  return { replace, update, remove }
}
