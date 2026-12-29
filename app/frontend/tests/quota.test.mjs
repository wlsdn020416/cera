import assert from 'node:assert/strict'
import test from 'node:test'
import { backend, openApp, tick, until } from './dom.mjs'

const empty = { state: 'unknown', source: '', allowed: null, observed_ms: 0, error: '', buckets: [] }
const pair = (claude, codex) => [{ ...empty, agent: 'claude', ...claude }, { ...empty, agent: 'codex', ...codex }]
const buckets = [
  { id: 'a', name: '', window_min: 300, used_percent: 42.5, resets_ms: 1780000000000 },
  { id: 'b', name: '', window_min: 10080, used_percent: 0, resets_ms: null },
  { id: 'c', name: 'Other', window_min: null, used_percent: null, resets_ms: null },
]
const weekly = { id: 'codex:secondary', name: 'weekly', window_min: null, used_percent: 19, resets_ms: null }
const cached = pair({ state: 'ok', source: 'statusline', buckets, observed_ms: 1779990000000 },
  { state: 'stale', source: 'log', allowed: false, buckets: [...buckets, weekly] })

test('보관 값과 갱신 결과, 여섯 상태, 두 언어, 주기 조회와 설정 저장', async () => {
  const first = Promise.withResolvers()
  const { app, calls } = backend({ Quota: async () => cached, RefreshQuota: () => first.promise, SaveWorkerSettings: async s => s })
  const { $, window, load } = await openApp(app)
  const { setLanguage } = await load('/src/i18n.ts')
  const panel = $('pane-agents')
  const text = () => panel.querySelector('.quota').textContent
  const button = panel.querySelector('.quota button')
  const worker = () => $('pane-workers').querySelector('[name=auto_mode]')
  const select = panel.querySelector('[name=chat]')
  let poll
  const interval = window.setInterval
  const clear = window.clearInterval
  window.setInterval = (fn, ms) => {
    if (ms !== 60000) return interval(fn, ms)
    poll = fn
    return -1
  }
  window.clearInterval = id => { if (id === -1) poll = null; else clear(id) }
  $('settings').click()
  await until(() => worker() && !$('save-settings').disabled && text().includes('42.5%'))
  assert.deepEqual(calls.filter(([key]) => key.endsWith('Quota')), [['Quota'], ['RefreshQuota', false]])
  assert.equal(button.disabled, true)
  worker().click()
  window.document.querySelector('[data-pane=agents]').click()
  const rows = panel.querySelectorAll('.quota-agent:first-child .quota-row')
  assert.equal(rows.length, 3)
  assert.equal(rows[0].querySelector('progress').value, 42.5)
  assert.doesNotMatch(rows[0].textContent, /모름/)
  assert.match(rows[1].textContent, /0%.*초기화 모름/)
  assert.match(rows[2].textContent, /Other.*사용률 모름/)
  assert.equal(rows[2].querySelector('progress'), null)
  for (const part of ['최신 정보', '주간', '오래된 정보', '지난 값', '지금은 쓸 수 없음', '5시간', '7일', '상태 표시줄', '로그']) assert.ok(text().includes(part), part)
  setLanguage('en')
  for (const part of ['Up to date', 'Out of date', '5 hours', '7 days', 'Used Unknown', 'Weekly', 'Unavailable right now']) assert.ok(text().includes(part), part)
  select.focus()
  $('settings-body').scrollTop = 80
  first.resolve(pair({}, { state: 'login' }))
  await until(() => !button.disabled)
  assert.equal(window.document.activeElement, select)
  assert.equal($('settings-body').scrollTop, 80)
  assert.equal(worker().checked, true)
  assert.match(text(), /No data.*Last updated Unknown.*Source Unknown.*Sign in required/)
  setLanguage('ko')
  assert.match(text(), /정보 없음.*로그인 필요/)
  app.Quota = async () => pair({ state: 'unsupported' }, { state: 'error', source: 'app-server', buckets, error: 'PRIVATE' })
  await poll()
  assert.equal(calls.filter(([key]) => key === 'RefreshQuota').length, 1)
  assert.match(text(), /지원 안 됨.*조회 실패.*지난 값.*42.5%.*Codex app-server/)
  const manual = Promise.withResolvers()
  app.RefreshQuota = () => manual.promise
  button.click()
  assert.equal(button.disabled, true)
  assert.deepEqual(calls.at(-1), ['RefreshQuota', true])
  window.document.querySelector('[data-pane=workers]').click()
  $('save-settings').click()
  await until(() => calls.some(([key, s]) => key === 'SaveWorkerSettings' && s.auto_mode))
  manual.reject(new Error('PRIVATE'))
  await tick()
  assert.equal(button.disabled, false)
  assert.match(text(), /갱신하지 못했습니다.*42.5%/)
  assert.doesNotMatch(text(), /PRIVATE/)
  $('close-settings').click()
  assert.equal(poll, null)
})

test('늦게 도착한 보관 값은 갱신한 값을 덮지 않는다', async () => {
  const late = Promise.withResolvers()
  const { app } = backend({ Quota: () => late.promise, RefreshQuota: async () => cached })
  const { $ } = await openApp(app)
  $('settings').click()
  await until(() => $('pane-agents').querySelector('progress'))
  late.resolve(pair())
  await tick()
  assert.ok($('pane-agents').querySelector('progress'))
  $('close-settings').click()
})
