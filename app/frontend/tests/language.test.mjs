// 언어 설정: 고르기, 시스템 언어 판단, 저장 실패, 다시 켠 뒤 유지, 적던 글과 초점, 영어 화면에 남은 한글.
import assert from 'node:assert/strict'
import test from 'node:test'
import { backend, openApp, run, task, tick, until } from './dom.mjs'

const hangul = /[가-힣]/

/** 저장된 언어를 들고 있는 데몬 흉내. 앱을 다시 켜도 state는 남는다. */
function daemon(state, overrides = {}) {
  return backend({
    Language: async () => state.choice,
    SetLanguage: async (choice, resolved) => { state.choice = choice; state.resolved = resolved },
    ...overrides,
  })
}
const pick = (ui, value) => {
  const select = ui.$('language')
  select.value = value
  select.dispatchEvent(new ui.window.Event('change', { bubbles: true }))
}
const ready = ui => until(() => !ui.$('prompt').disabled, '연결')
const sent = calls => calls.filter(c => c[0] === 'SetLanguage').map(c => c.slice(1))

// 한 번에 앱 하나만 띄운다. 아래 test들은 순서대로 앱을 다시 켠다.
test('처음에는 시스템 언어를 따르고, 판단한 언어를 데몬에 알린다', async () => {
  for (const [system, resolved, title] of [['ko', 'ko', '설정'], ['ko-KR', 'ko', '설정'], ['en-US', 'en', 'Settings'], ['ja-JP', 'en', 'Settings']]) {
    const { app, calls } = daemon({ choice: 'system' })
    const ui = await openApp(app, { system })
    await ready(ui)
    assert.equal(ui.$('settings').title, title, system)
    assert.equal(ui.window.document.documentElement.lang, resolved)
    assert.deepEqual(sent(calls), [['system', resolved]])
  }
})

test('세 가지를 고르면 바로 바뀌고 저장되며, 앱을 다시 켜도 남는다', async () => {
  const state = { choice: 'system' }
  let { app, calls } = daemon(state)
  let ui = await openApp(app, { system: 'en-US' })
  await ready(ui)
  ui.$('settings').click()
  assert.ok(ui.$('language').closest('#pane-app'))
  assert.equal(ui.$('language').value, 'system')
  assert.deepEqual([...ui.$('language').options].map(o => o.text), ['System setting', '한국어', 'English'])
  pick(ui, 'ko')
  assert.equal(ui.$('settings-title').textContent, '설정')
  assert.deepEqual([...ui.$('language').options].map(o => o.text), ['시스템 설정', '한국어', 'English'])
  await until(() => state.choice === 'ko')
  pick(ui, 'en')
  assert.equal(ui.$('settings-title').textContent, 'Settings')
  await until(() => state.choice === 'en')
  pick(ui, 'system')
  assert.equal(ui.$('settings-title').textContent, 'Settings')
  await until(() => state.choice === 'system')
  pick(ui, 'ko')
  await until(() => state.choice === 'ko')
  assert.deepEqual(sent(calls), [['system', 'en'], ['ko', 'ko'], ['en', 'en'], ['system', 'en'], ['ko', 'ko']])

  ;({ app, calls } = daemon(state))
  ui = await openApp(app, { system: 'en-US' })
  await ready(ui)
  assert.equal(ui.$('settings').title, '설정')
  ui.$('settings').click()
  assert.equal(ui.$('language').value, 'ko')
  assert.deepEqual(sent(calls), []) // 직접 고른 언어는 다시 판단하지 않는다
})

test('저장하지 못하면 이유를 보이고 원래 언어로 돌리며, 늦게 온 실패는 새로 고른 값을 덮지 않는다', async () => {
  const state = { choice: 'ko' }
  const { app } = daemon(state)
  const ui = await openApp(app)
  await ready(ui)
  ui.$('settings').click()
  const select = ui.$('language')
  const alert = () => select.closest('fieldset').querySelector('[role=alert]').textContent
  app.SetLanguage = async () => { throw new Error('디스크 오류') }
  pick(ui, 'en')
  assert.equal(ui.$('settings-title').textContent, 'Settings')
  await until(alert)
  assert.equal(alert(), '언어를 저장하지 못했습니다 · 디스크 오류')
  assert.equal(select.value, 'ko')
  assert.equal(ui.$('settings-title').textContent, '설정')

  let fail
  app.SetLanguage = () => new Promise((_, reject) => { fail = () => reject(new Error('늦은 오류')) })
  pick(ui, 'en')
  await until(() => fail)
  app.SetLanguage = async choice => { state.choice = choice }
  pick(ui, 'system')
  pick(ui, 'en')
  fail()
  await until(() => state.choice === 'en')
  await tick()
  assert.equal(select.value, 'en')
  assert.equal(alert(), '')
  assert.equal(ui.$('settings-title').textContent, 'Settings')
})

test('저장된 언어를 읽기 전에는 화면을 보이지 않는다', async () => {
  let answer
  const { app } = daemon({}, { Language: () => new Promise(resolve => { answer = resolve }) })
  const ui = await openApp(app, { wait: false })
  await until(() => answer)
  await tick(20)
  assert.equal(ui.shown(), false)
  assert.doesNotMatch(ui.window.document.body.textContent, hangul)
  answer('en')
  await until(ui.shown)
  assert.equal(ui.$('settings').title, 'Settings')
  assert.doesNotMatch(ui.window.document.body.textContent.replace('한국어', ''), hangul)
})

test('언어를 읽지 못해도 지난번 언어로 화면이 나오고, 저장된 값을 덮지 않으며, 연결되면 다시 읽는다', async () => {
  const { app, calls } = daemon({ choice: 'ko' })
  app.Language = async () => { throw new Error('연결 없음') }
  app.Connect = async () => { throw new Error('소켓 없음') }
  const ui = await openApp(app, { system: 'ko-KR', storage: { 'cera:language': '"en"' } })
  await until(() => /Daemon disconnected/.test(ui.$('connection').textContent))
  assert.deepEqual(sent(calls), [])
  app.Language = async () => 'ko'
  app.Connect = async () => ({ daemon_version: '1', projects: ['/p/one'], project: '/p/one' })
  ui.window.dispatchEvent(new ui.window.CustomEvent('cera:open-project', { detail: '/p/one' }))
  await until(() => ui.$('settings').title === '설정', '다시 읽기')
})

test('데몬이 답하지 않아도 잠시 뒤 화면이 나온다', async () => {
  const { app } = daemon({}, { Language: () => new Promise(() => {}) })
  const ui = await openApp(app, { system: 'en-US', wait: false })
  await tick(2100)
  await until(ui.shown)
  assert.equal(ui.$('settings').title, 'Settings')
})

const states = ['planned', 'ready', 'dispatched', 'working', 'blocked', 'reported', 'testing', 'tested', 'waiting_user', 'merging', 'merged',
  'conflict', 'send_failed', 'failed', 'interrupted', 'timed_out', 'test_failed', 'review', 'changes_requested']
const named = (id, more) => task(id, { title: 'Task title ' + id, spec: 'spec', ...more })
const plain = more => run({ goal: 'Coupons', title: 'Coupons', summary: 'Adds coupons', tasks: [named(1), named(2)], ...more })

/** 화면의 모든 글과 속성에서 한글을 찾는다. 선택지의 "한국어"는 뺀다. */
function leftovers(document) {
  const found = []
  for (const node of document.body.querySelectorAll('*')) {
    if (node.matches('#language option[value=ko]')) continue
    for (const child of node.childNodes) if (child.nodeType === 3 && hangul.test(child.data)) found.push(child.data.trim())
    for (const name of ['title', 'aria-label', 'placeholder', 'alt']) if (hangul.test(node.getAttribute(name) ?? '')) found.push(name + '=' + node.getAttribute(name))
  }
  return found
}

test('영어로 바꾸면 이미 그린 화면과 새로 여는 팝업에 한글이 남지 않고, 적던 글과 초점, 팝업이 그대로다', async () => {
  const live = plain({ id: 2, state: 'running', auto_merge: true, target_branch: 'dev', tasks: [...states.map((state, i) => named(20 + i, { run_id: 2, state })), named(50, { run_id: 2, depends_on: [20] })] })
  const done = plain({ id: 3, state: 'done', tasks: [named(30, { run_id: 3, state: 'merged' })] })
  const others = [plain({ id: 4, state: 'queued' }), plain({ id: 5, state: 'paused' }), plain({ id: 6, title: undefined, state: 'cancelled' }), plain({ id: 7, state: 'done', landed_commit: 'abcdef1234', landed_into: 'dev' })]
  const draft = plain({ tasks: [named(1), named(2, { spec: undefined, scope: [], check: '' })] })
  const stage = (id, more) => ({ id, seq: id, title: 'Stage', goal: 'g', done_when: 'w', depends_on: [], done_ms: 0, ready: true, runs: [], ...more })
  const goals = [{ id: 7, title: 'Returns', goal: '', summary: '', state: 'active', done: 1, token_sum: 5, stages: [stage(1, { done_ms: 1 }), stage(2)] }, { id: 8, title: 'Next', goal: '', summary: '', state: 'draft', done: 0, token_sum: 0, stages: [stage(3)] }]
  const { app } = daemon({ choice: 'ko' }, {
    Runs: async () => [live, done, draft, ...others], ArchivedRuns: async () => [plain({ id: 9, title: undefined })], Goals: async () => goals,
    State: async () => ({ seq: 1, hc: { connected: false }, workers: [{ address: 'w1', name: 'w1', agent: 'claude', state: 'live', status: 'blocked', kind: 'permission', msg: 'approve Bash: npm test', turn: 1, labels: { 'cera.project': '/p/one' } }] }),
    CheckSetup: async () => [{ id: 'git', name: 'git', state: 'missing', required: true, why: 'x', link: 'x' }, { id: 'codex', name: 'Codex', state: 'login', required: false, why: 'x', command: 'codex login' }],
    TaskDetail: async () => ({ spec: '', reports: [{ id: 1, status: 'done', attempt: 1, ms: 1, summary: 'ok' }], events: [{ seq: 1, ms: 1, type: 'task.waiting_user', source: 'engine', data: { verdict: 'changes', findings: [{ severity: 'high', file: 'a.ts', line: 3, reason: 'null' }] } }] }),
    LandPreview: async () => ({ target: 'main', branch: 'b', commits: [], files: ['a'], stat: '', blocked: 'conflict', conflict_files: ['a.ts'] }),
    GoalChat: async () => ({ message: '', goal: 'The goal', tokens: 1200 }),
    Plan: async () => { throw new Error('no plan') },
    UpdateStatus: async () => ({ current: '0.3.0', dev: false, auto_check: true, checking: false, checked_ms: 5, phase: '', received: 0, release: { version: '0.4.0', notes: '', size: 1, installable: true } }),
  })
  const ui = await openApp(app)
  const { window, $, type, key, esc, opened } = ui
  const { document } = window
  await ready(ui)
  const card = id => document.querySelector('[data-card=' + id + ']')
  const press = (id, action) => card(id).querySelector('[data-action=' + action + ']').click()
  // 한국어로 화면을 채운다.
  await until(() => document.querySelector('[data-run="1"]') && document.querySelector('[data-goal="7"]'), '목록')
  document.querySelector('[data-run="1"]').click()
  $('toggle-side').click()
  type('prompt', 'hello')
  key($('prompt'), 'Enter')
  await until(() => !$('chat-draft').hidden)
  assert.match($('chat-log').textContent, /아래에 목표를 썼습니다/)
  type('prompt', 'fail')
  $('direct-plan').click()
  await until(() => document.querySelector('[data-card^=plan-][data-state=failed] .card-error')?.textContent)
  type('chat-goal', '적던 목표')
  $('settings').click()
  await until(() => $('settings-body').querySelector('input[name=auto_mode]') && !$('save-settings').disabled)
  assert.ok(leftovers(document).length > 100)
  type('prompt', '적던 글')
  $('pick-app').click()
  $('language').focus()
  assert.equal(document.activeElement?.id, 'language')
  pick(ui, 'en')
  assert.equal(document.activeElement?.id, 'language')
  assert.deepEqual(leftovers(document), [])
  assert.deepEqual(opened(), ['settings-dialog'])
  assert.equal(document.activeElement, $('language'))
  assert.equal($('prompt').value, '적던 글')
  assert.equal($('chat-goal').value, '적던 목표')
  assert.match(card('run3').textContent, /All done · 1 task.*Merge into main/)
  assert.equal(card('run3').querySelector('.branch-name').textContent, 'main')
  esc('settings-dialog')

  const clean = async (id, shown = () => true) => {
    await until(() => opened()[0] === id && shown(), id)
    await tick()
    assert.deepEqual(leftovers(document), [], id)
  }
  press('run1', 'detail')
  await clean('planner')
  // 팝업을 연 채 바꿔도 그 자리에서 바뀌고, 고치던 칸이 남는다.
  const title = document.querySelector('#proposal input')
  title.value = 'typing'
  title.focus()
  const { setLanguage } = await ui.load('/src/i18n.ts')
  setLanguage('ko')
  assert.match($('planner').textContent, /작업 1.*지시.*합칠 작업 고르기.*작업마다 직접 승인합니다/s)
  setLanguage('en')
  assert.equal(document.activeElement, title)
  assert.equal(title.value, 'typing')
  assert.deepEqual(leftovers(document), [])
  app.EditPlan = async () => draft
  esc('planner')
  await until(() => !opened().length)

  press('task' + (20 + states.indexOf('conflict')), 'review')
  await clean('review', () => !$('approve').disabled)
  for (const tab of ['report', 'spec', 'history']) {
    document.querySelector('[data-tab=' + tab + ']').click()
    assert.deepEqual(leftovers(document), [], tab)
  }
  $('resolve').click()
  assert.doesNotMatch($('comment').value, hangul)
  $('cancel').click()
  $('reject').click()
  $('send-reject').click()
  assert.equal($('decision-error').textContent, 'Write what to fix.')
  esc('review')
  press('run3', 'land')
  await clean('land-dialog', () => !$('close-land').disabled)
  assert.equal($('sync-land').textContent, 'Pull main and resolve conflicts')
  esc('land-dialog')
  $('goals').click()
  await clean('goals-dialog')
  esc('goals-dialog')
  document.querySelector('[data-goal="7"]').click()
  $('goals-edit').click()
  await clean('goals-dialog')
  esc('goals-dialog')
  $('setup-alert').click()
  await clean('setup-dialog', () => !$('setup-later').disabled)
  esc('setup-dialog')
  $('update-alert').click()
  await clean('update-dialog')
  esc('update-dialog')
  $('remove-project').click()
  await clean('remove-dialog')
  esc('remove-dialog')
})

test('OS 알림의 제목과 내용도 고른 언어로 나온다', async () => {
  let tasks = [named(1, { state: 'working' }), named(2, { state: 'working' }), named(3, { state: 'working' })]
  let state = 'running'
  const { app, calls } = daemon({ choice: 'en' }, { Runs: async () => [plain({ state, tasks })] })
  const ui = await openApp(app)
  ui.window.document.hasFocus = () => false
  await ready(ui)
  const reload = () => ui.window.dispatchEvent(new ui.window.CustomEvent('cera:open-project', { detail: '/p/one' }))
  const sentNotes = () => calls.filter(c => c[0] === 'Notify').map(c => c.slice(2))
  await until(() => ui.window.document.querySelector('[data-run="1"]'))
  tasks = [named(1, { state: 'waiting_user' }), named(2, { state: 'failed' }), named(3, { state: 'interrupted' })]
  reload()
  await until(() => sentNotes().length === 3)
  assert.deepEqual(sentNotes(), [
    ['Needs you', '#1 Task title 1 · claude · Check passed · Please review'],
    ['Task #2 failed', 'Task title 2'],
    ['Tasks were interrupted', '1 task can continue.'],
  ])
  state = 'done'
  reload()
  await until(() => sentNotes().length === 4)
  assert.deepEqual(sentNotes()[3], ['Run #1 done', 'Ready to merge into main.'])
})
