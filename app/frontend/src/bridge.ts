import { Connect, State } from '../wailsjs/go/main/App'
import type { daemon } from '../wailsjs/go/models'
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
  | { type: 'missed' }
)

export function errorText(error: unknown) {
  if (error && typeof error === 'object' && 'message' in error) return String(error.message)
  return String(error)
}

interface View {
  replace(workers: daemon.Worker[]): void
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
      const previous = project.value
      project.replaceChildren(...info.projects.map(path => new Option(path, path)))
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
      view.replace(state.workers)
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

  project.addEventListener('change', () => {
    view.replace([])
    void refresh()
  })
  all.addEventListener('change', refresh)
  EventsOn('cera:event', receive)
  EventsOn('cera:connection', (event: { connected: boolean; error?: string }) => {
    if (!event.connected) disconnected(event.error)
  })
  void connect()
}
