// 테스트용 화면: jsdom에 index.html을 띄우고 Vite로 src의 TypeScript를 그대로 읽는다.
import { readFile } from 'node:fs/promises'
import { fileURLToPath } from 'node:url'
import { after } from 'node:test'
import { JSDOM } from 'jsdom'
import { createServer } from 'vite'

const root = fileURLToPath(new URL('..', import.meta.url))

export const tick = (ms = 5) => new Promise(resolve => setTimeout(resolve, ms))

export async function until(check, what = '조건') {
  for (let i = 0; i < 200; i++) {
    if (check()) return
    await tick()
  }
  throw new Error('기다려도 되지 않음: ' + what)
}

export async function page(html, app) {
  const { window } = new JSDOM(html, { url: 'http://localhost/', pretendToBeVisual: true })
  // jsdom에 없는 것만 흉내 낸다. close 이벤트는 브라우저처럼 늦게 온다.
  const dialog = window.HTMLDialogElement.prototype
  dialog.showModal = function () {
    if (window.document.querySelector('dialog[open]')) throw new Error('팝업 위에 팝업이 떴다: ' + this.id)
    this.open = true
    this.querySelector('button:enabled, input:enabled, textarea:enabled')?.focus()
  }
  dialog.close = function () {
    if (!this.open) return
    this.open = false
    setTimeout(() => this.dispatchEvent(new window.Event('close')))
  }
  window.HTMLCanvasElement.prototype.getContext = () => ({ fillRect() {} })
  window.Element.prototype.scrollIntoView = () => {}
  window.ResizeObserver = class { observe() {} }
  const narrow = Object.assign(new window.EventTarget(), { matches: false })
  window.matchMedia = () => narrow
  if (app) window.go = { main: { App: app } }
  for (const name of ['window', 'document', 'HTMLElement', 'Element', 'Node', 'Event', 'CustomEvent', 'Option', 'MutationObserver', 'ResizeObserver', 'localStorage', 'getComputedStyle']) {
    Object.defineProperty(globalThis, name, { value: name === 'window' ? window : window[name], configurable: true, writable: true })
  }
  const server = await createServer({
    root, configFile: false, logLevel: 'error', appType: 'custom',
    server: { middlewareMode: true, hmr: false, watch: null, ws: false }, optimizeDeps: { noDiscovery: true, include: [] },
  })
  after(async () => { await server.close(); window.close() })

  const $ = id => window.document.getElementById(id)
  return {
    window, $,
    /** 창 폭이 760px 이하인지 바꾼다. */
    narrow(on) { narrow.matches = on; narrow.dispatchEvent(new window.Event('change')) },
    load: path => server.ssrLoadModule(path),
    opened: () => [...window.document.querySelectorAll('dialog[open]')].map(d => d.id),
    esc: id => $(id).dispatchEvent(new window.Event('cancel', { cancelable: true })),
    type(id, text) {
      $(id).value = text
      $(id).dispatchEvent(new window.Event('input', { bubbles: true }))
    },
    key: (target, key, more = {}) => {
      const event = new window.KeyboardEvent('keydown', { key, bubbles: true, cancelable: true, ...more })
      target.dispatchEvent(event)
      return event
    },
  }
}

export const task = (id, more = {}) => ({
  id, run_id: 1, seq: id, title: '작업 ' + id, spec: '지시 ' + id, spec_path: '', scope: ['a.ts'], depends_on: [], agent: 'claude',
  check: 'npm test', size: 'small', state: 'planned', attempt: 0, start_turn: 0, updated_ms: 1, ...more,
})
export const run = (more = {}) => ({
  id: 1, goal: '쿠폰', title: '쿠폰', summary: '쿠폰을 만듭니다', repo: '/p/one', state: 'draft', created_ms: 1, auto_merge: false, base_branch: 'main', tasks: [task(1), task(2)], ...more,
})

// 데몬 흉내. 테스트가 메서드를 바꿔 끼운다. 부른 기록은 calls에 남는다.
export function backend(overrides = {}) {
  const calls = []
  const settings = { auto_mode: false, all_tools: false, bundled_skills: false, skills: [], plugins: [], mcp: [], allow: ['Bash(go test:*)'] }
  const app = {
    Connect: async () => ({ daemon_version: '1', projects: ['/p/one', '/p/two'], project: '/p/one' }),
    State: async () => ({ seq: 1, hc: { connected: true, version: '1' }, workers: [] }),
    Runs: async () => [],
    Branches: async (_, id) => ({ current: 'main', detached: false, commit: 'abcdef1234', suggested: 'feat/run-' + id, branches: [{ name: 'main', checked_out: true }, { name: 'dev', checked_out: false }] }),
    ArchivedRuns: async () => [],
    Goals: async () => [],
    Cost: async () => ({}),
    CheckSetup: async () => [{ id: 'git', name: 'git', state: 'ok', required: true, why: '' }],
    AgentSettings: async () => ({ chat: 'claude', plan: 'claude', review: 'claude', worker: 'auto', auto_switch: false }),
    Quota: async () => [],
    RefreshQuota: async () => [],
    SetAgentSettings: async () => {},
    Language: async () => 'ko',
    SetLanguage: async () => {},
    NotificationsEnabled: async () => false,
    Notify: async () => {},
    Concurrency: async () => 2,
    Skills: async () => ({ skills: [], changes: [], installed: false, configured: false }),
    WorkerSettings: async () => ({ settings: structuredClone(settings), inventory: { skills: [{ name: 'review', source: 'user' }], plugins: [], mcp: [] } }),
    TaskDetail: async (_, id) => ({ spec: '지시 ' + id, reports: [], events: [] }),
    TaskDiff: async () => ({ files: [], stat: '', diff: '' }),
    LandPreview: async () => ({ target: 'main', branch: 'b', commits: [], files: [], stat: '' }),
    UpdateStatus: async () => ({ current: '0.3.0', dev: false, auto_check: true, checking: false, checked_ms: 0, phase: '', received: 0 }),
    ...overrides,
  }
  return {
    calls,
    app: new Proxy(app, {
      get: (target, name) => async (...args) => {
        calls.push([name, ...args])
        if (!target[name]) throw new Error('흉내 내지 않은 호출: ' + String(name))
        return target[name](...args)
      },
      set: (target, name, value) => { target[name] = value; return true },
    }),
  }
}

// system은 운영체제 언어, storage는 앱을 다시 켜기 전에 남아 있던 localStorage 값이다.
export async function openApp(app, { system = 'ko-KR', storage = {}, wait = true } = {}) {
  const html = (await readFile(root + 'index.html', 'utf8')).replace(/<script type="module".*<\/script>/, '')
  const ui = await page(html, app)
  // 앱이 보내는 이벤트 흉내. 연 주소는 urls에 남는다.
  const listeners = new Map()
  ui.urls = []
  ui.emit = (name, data) => listeners.get(name)?.(data)
  ui.window.runtime = {
    EventsOnMultiple(name, callback) { listeners.set(name, callback); return () => listeners.delete(name) },
    BrowserOpenURL: url => ui.urls.push(url),
  }
  Object.defineProperty(ui.window.navigator, 'language', { value: system, configurable: true })
  for (const [key, value] of Object.entries(storage)) ui.window.localStorage.setItem(key, value)
  await ui.load('/src/main.ts')
  ui.shown = () => ui.window.document.body.style.visibility !== 'hidden'
  if (wait) await until(ui.shown, '화면')
  return ui
}
