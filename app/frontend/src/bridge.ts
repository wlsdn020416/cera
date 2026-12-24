import { Connect, State } from '../wailsjs/go/main/App'
import { costChanged } from './cost'
import type { daemon } from '../wailsjs/go/models'
import { saveAll, savedAll, savedProject, saveProject } from './remember'
import { EventsOn } from '../wailsjs/runtime/runtime'

export interface HcTerminal {
  address: string
  name: string
  agent: string
  state: string
  status?: { state: string; kind: string; app: string } | null
  turn: number
  cwd: string
  labels?: Record<string, string> | null
  cols: number
  rows: number
}

type LiveEvent = { seq: number } & (
  | { type: 'terminal'; terminal: HcTerminal }
  | { type: 'terminal_removed'; address: string }
  | { type: 'hc'; hc: daemon.HCStatus }
  | { type: 'tasks'; project: string }
  | { type: 'cost'; project: string }
  | { type: 'missed' }
)

export function errorText(error: unknown) {
  if (error && typeof error === 'object' && 'message' in error) return String(error.message)
  return String(error)
}

export function sameProject(a: string, b: string) {
  const key = (path: string) => path.replace(/[\\/]+$/, '').replaceAll('\\', '/').toLowerCase()
  return key(a) === key(b)
}

export const onEvent: typeof EventsOn = (name, callback) =>
  'runtime' in window ? EventsOn(name, callback) : () => {}

interface View {
  replace(workers: daemon.Worker[], project: string): void
  tasks(): void
  update(terminal: HcTerminal, project: string, all: boolean): boolean
  remove(address: string): void
  resize(terminal: HcTerminal): void
  ready(ready: boolean): void
}

export function startBridge(view: View) {
  const project = document.querySelector<HTMLSelectElement>('#project')!
  const all = document.querySelector<HTMLInputElement>('#all')!
  const hc = document.querySelector<HTMLElement>('#hc')!
  const notice = document.querySelector<HTMLElement>('#connection')!
  let retry: number | undefined
  let debounce: number | undefined
  let generation = 0
  let seq = 0
  let connected = false
  let pending: LiveEvent[] | undefined

  function showHc(status?: daemon.HCStatus) {
    hc.dataset.connected = String(!!status?.connected)
    hc.textContent = !status ? 'hc 확인 불가' : status.connected ? 'hc 연결됨' : 'hc 끊김'
    hc.title = status?.error || status?.version || ''
  }

  function disconnected(error: unknown) {
    generation++
    connected = false
    window.clearTimeout(debounce)
    pending = undefined
    view.ready(false)
    showHc()
    notice.hidden = false
    notice.textContent = '데몬 연결 끊김 · 3초 후 다시 연결합니다.'
    notice.title = errorText(error)
    window.clearTimeout(retry)
    retry = window.setTimeout(connect, 3000)
  }

  async function connect() {
    const request = ++generation
    notice.textContent = '데몬에 연결하는 중…'
    try {
      const info = await Connect()
      if (request !== generation) return
      // 앱을 막 켰으면 지난번에 고른 프로젝트로 돌아간다.
      const previous = project.value || savedProject()
      // 폴더 이름이 겹치면 상위 폴더 이름을 붙인다(예: bench/cera, Desktop/cera).
      const parts = (path: string) => path.split(/[\\/]/).filter(Boolean)
      const names = info.projects.map(path => parts(path).pop() || path)
      project.replaceChildren(...info.projects.map((path, i) => {
        const dup = names.filter(n => n === names[i]).length > 1
        const option = new Option(dup ? parts(path).slice(-2).join('/') : names[i], path)
        option.title = path
        return option
      }))
      if (!info.projects.length) project.add(new Option('프로젝트 없음', ''))
      project.value = info.projects.includes(previous) ? previous : info.project
      project.disabled = !info.projects.length
      connected = true
      void refresh()
    } catch (error) {
      if (request === generation) disconnected(error)
    }
  }

  // 조회 중 도착한 알림은 스냅샷 이후의 것만 순서대로 반영한다.
  async function refresh() {
    if (!connected) return
    const request = ++generation
    const queue: LiveEvent[] = []
    pending = queue
    project.title = project.value
    try {
      const state = await State(project.value, all.checked)
      if (request !== generation) return
      seq = state.seq
      showHc(state.hc)
      window.clearTimeout(debounce)
      view.replace(state.workers ?? [], project.value)
      view.ready(true)
      notice.hidden = true
      pending = undefined
      for (const event of queue) {
        // State에는 터미널 크기가 없으므로 이미 반영된 알림에서도 크기는 읽는다.
        if (event.type === 'terminal' && event.seq <= state.seq) view.resize(event.terminal)
        else receive(event)
      }
    } catch (error) {
      if (request === generation) disconnected(error)
    }
  }

  function receive(event: LiveEvent) {
    if (!connected) return
    if (pending) {
      pending.push(event)
      return
    }
    if (event.type === 'missed') return void refresh()
    if (event.seq <= seq) return
    if (event.type === 'terminal') view.resize(event.terminal)
    if (event.seq > seq + 1) return void refresh()
    seq = event.seq
    switch (event.type) {
      case 'tasks':
        if (event.project && sameProject(event.project, project.value)) {
          window.clearTimeout(debounce)
          debounce = window.setTimeout(view.tasks, 300)
          costChanged()
        }
        break
      case 'cost':
        if (event.project && sameProject(event.project, project.value)) costChanged()
        break
      case 'terminal':
        if (!view.update(event.terminal, project.value, all.checked)) void refresh()
        break
      case 'terminal_removed':
        view.remove(event.address)
        break
      case 'hc':
        showHc(event.hc)
        break
    }
  }

  if (!('go' in window)) {
    showHc()
    notice.textContent = '브라우저 미리보기 · 프로젝트와 터미널을 연결하려면 Cera 데스크톱 앱에서 열어 주세요.'
    return
  }
  all.checked = savedAll()
  project.addEventListener('change', () => {
    if (project.value) saveProject(project.value)
    window.clearTimeout(debounce)
    view.ready(false)
    view.replace([], project.value)
    void refresh()
  })
  all.addEventListener('change', () => {
    saveAll(all.checked)
    void refresh()
  })
  // 폴더 열기로 등록한 프로젝트를 목록에 넣고 고른다.
  window.addEventListener('cera:open-project', async event => {
    const path = (event as CustomEvent<string>).detail
    await connect()
    if (Array.from(project.options).some(o => o.value === path)) {
      project.value = path
      project.dispatchEvent(new Event('change'))
    }
  })
  window.addEventListener('cera:notice', event => {
    const detail = (event as CustomEvent<string | { text: string, ms?: number }>).detail
    const text = typeof detail === 'string' ? detail : detail.text
    notice.hidden = false
    notice.textContent = text
    window.setTimeout(() => { if (connected && notice.textContent === text) notice.hidden = true }, typeof detail === 'string' ? 6000 : detail.ms ?? 6000)
  })
  onEvent('cera:event', receive)
  onEvent('cera:connection', (event: { connected: boolean; error?: string }) => {
    if (!event.connected) disconnected(event.error)
  })
  void connect()
}
