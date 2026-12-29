import { Connect, State } from '../wailsjs/go/main/App'
import { costChanged } from './cost'
import type { daemon } from '../wailsjs/go/models'
import { say, type Words } from './i18n'
import { saveAll, savedAll, savedProject, saveProject } from './remember'
import { EventsOn } from '../wailsjs/runtime/runtime'

export interface HcTerminal {
  address: string
  name: string
  agent: string
  state: string
  status?: { state: string; kind: string; app: string; msg?: string } | null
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
  ready(ready: boolean): void
}

export function startBridge(view: View) {
  const project = document.querySelector<HTMLSelectElement>('#project')!
  const all = document.querySelector<HTMLInputElement>('#all')!
  const hc = document.querySelector<HTMLElement>('#hc')! // 끊겼을 때 메인에 보인다
  const hcState = document.querySelector<HTMLElement>('#hc-state')! // 설정에 늘 보인다
  const notice = document.querySelector<HTMLElement>('#connection')!
  let retry: number | undefined
  let debounce: number | undefined
  let generation = 0
  let seq = 0
  let connected = false
  let pending: LiveEvent[] | undefined
  let noticed = 0 // 알림 줄에 마지막으로 쓴 글의 번호

  function tell(text: Words | string) {
    say(notice, text)
    return ++noticed
  }

  function showHc(status?: daemon.HCStatus) {
    const state: Words = m => !status ? m.bridge.hcUnknown : status.connected ? m.bridge.hcOn : m.bridge.hcOff
    const detail = status?.error || status?.version || ''
    hc.dataset.connected = String(!!status?.connected)
    say(hc, state)
    hc.title = detail
    hcState.dataset.connected = hc.dataset.connected
    say(hcState, m => [state(m), detail].filter(Boolean).join(' · '))
  }

  function disconnected(error: unknown) {
    generation++
    connected = false
    window.clearTimeout(debounce)
    pending = undefined
    view.ready(false)
    showHc()
    notice.hidden = false
    tell(m => m.bridge.lost)
    notice.title = errorText(error)
    window.clearTimeout(retry)
    retry = window.setTimeout(connect, 3000)
  }

  async function connect() {
    const request = ++generation
    tell(m => m.bridge.connecting)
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
      if (!info.projects.length) project.add(say(new Option('', ''), m => m.bridge.noProject))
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
        receive(event)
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
    tell(m => m.bridge.preview)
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
    // 문자열로 온 글은 그대로 보이고, 함수로 온 글은 언어를 바꾸면 함께 바뀐다.
    const detail = (event as CustomEvent<string | Words | { text: string | Words, ms?: number }>).detail
    const { text, ms = 6000 } = typeof detail === 'object' ? detail : { text: detail }
    notice.hidden = false
    const mine = tell(text)
    window.setTimeout(() => { if (connected && noticed === mine) notice.hidden = true }, ms)
  })
  onEvent('cera:event', receive)
  onEvent('cera:connection', (event: { connected: boolean; error?: string }) => {
    if (!event.connected) disconnected(event.error)
  })
  void connect()
}
