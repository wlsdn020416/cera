import assert from 'node:assert/strict'
import test from 'node:test'
import { backend, openApp, run, task, tick, until } from './dom.mjs'

const goal = more => ({ id: 7, title: '반품 서비스', goal: '', summary: '', state: 'active', done: 1, token_sum: 12345, stages: [
  { id: 1, seq: 1, title: '사진', goal: 'g', done_when: '', depends_on: [], done_ms: 1, ready: true, runs: [] },
  { id: 2, seq: 2, title: '판별', goal: 'g', done_when: '', depends_on: [1], done_ms: 0, ready: true, runs: [{ id: 1, state: 'running', merged: 0, tasks: 2, waiting: 1, landed: false }] },
], ...more })
const tokens = (total, calls) => ({ total, input: 1234, output: 2, cache_read: 3, cache_write: 4, calls })
const checked = Date.UTC(2026, 0, 2, 3, 4)
const { app, calls } = backend({
  Goals: async () => [goal()],
  Runs: async () => [run({ state: 'running', tasks: [task(1, { state: 'blocked' })] })],
  State: async () => ({ seq: 1, hc: { connected: true, version: '1.2' }, workers: [
    { address: 'w1', name: 'w1', agent: 'claude', state: 'live', status: 'blocked', kind: 'permission', msg: 'approve Bash: npm test', turn: 1, task: '1', labels: { 'cera.project': '/p/one' } },
  ] }),
  Cost: async () => ({ run: { run_id: 1, honey: tokens(7500, 1), wax: tokens(2500, 2) } }),
  UpdateStatus: async () => ({ current: '0.3.0', dev: false, auto_check: true, checking: false, checked_ms: checked, phase: '', received: 0 }),
})
const ui = await openApp(app)
const { window, $, opened, esc, type } = ui
const { messages, onLanguage, say, setLanguage, WordsError } = await ui.load('/src/i18n.ts')
const active = () => window.document.activeElement
await until(() => !$('prompt').disabled && $('goal-list').querySelector('[data-goal]') && window.document.querySelector('.question'), '연결')
await tick()

/** 문구 표를 '길.이름' → 값으로 편다. */
function flat(table, path = '') {
  return Object.entries(table).flatMap(([key, value]) => typeof value === 'object' ? flat(value, path + key + '.') : [[path + key, value]])
}

test('두 언어 문구가 빠짐없이 있고, 영어 문구에 한글이 없다', () => {
  const ko = new Map(flat(messages.ko)), en = new Map(flat(messages.en))
  assert.deepEqual([...en.keys()].sort(), [...ko.keys()].sort())
  for (const [key, value] of ko) {
    const other = en.get(key)
    assert.equal(typeof other, typeof value, key)
    // 값이 들어가는 문구는 받은 값을 두 언어 모두에 보인다.
    const args = typeof value === 'function' ? Array.from({ length: value.length }, (_, i) => i + 2) : []
    const texts = [value, other].map(v => typeof v === 'function' ? v(...args) : v)
    for (const text of texts) {
      assert.ok(text.trim(), key)
      if (key !== 'dateTime') for (const arg of args) assert.ok(text.includes(String(arg)), key + ': ' + text)
    }
    assert.doesNotMatch(texts[1], /[가-힣]/, key)
  }
})

test('값, 단수·복수, 숫자와 날짜를 언어에 맞춘다', () => {
  const { ko, en } = messages
  assert.equal(ko.skills.changes(1), '동기화할 내용이 1건 있습니다.')
  assert.equal(en.skills.changes(1), '1 change to sync.')
  assert.equal(en.skills.changes(2), '2 changes to sync.')
  assert.equal(en.cost.sessions(0), '0 sessions')
  assert.equal(en.diff.files(1), '1 changed file')
  assert.equal(ko.goals.doneTokens(1, 2, 12345), '1/2 단계 완료 · 누적 12,345 토큰')
  assert.equal(en.goals.doneTokens(1, 2, 12345), '1/2 stages done · 12,345 tokens so far')
  assert.equal(en.goals.done(0, 1), '0/1 stage done')
  const style = { dateStyle: 'short', timeStyle: 'short' }
  assert.equal(ko.dateTime(checked), new Date(checked).toLocaleString('ko-KR', style))
  assert.equal(en.dateTime(checked), new Date(checked).toLocaleString('en-US', style))
})

test('언어를 바꾸면 묶은 글만 다시 쓰고 구독한 곳에 알린다', () => {
  const heard = []
  const stop = onLanguage(next => heard.push(next))
  const node = say(window.document.createElement('p'), m => m.close)
  const plain = say(say(window.document.createElement('p'), m => m.close), '사용자 글')
  const error = new WordsError(m => m.folder.busy)
  assert.equal(node.textContent, '닫기')
  assert.equal(error.message, '다른 처리가 끝난 뒤 다시 여세요.')
  setLanguage('en')
  setLanguage('en') // 같은 언어면 알리지 않는다
  assert.equal(node.textContent, 'Close')
  assert.equal(plain.textContent, '사용자 글')
  assert.equal(error.message, 'Try again when the current work is finished.')
  stop()
  setLanguage('ko')
  assert.equal(node.textContent, '닫기')
  assert.deepEqual(heard, ['en'])
})

test('메인 화면이 바로 바뀌고, 적던 글과 초점, 질문 원문은 그대로다', () => {
  const side = $('goal-list').querySelector('[data-goal]')
  const card = window.document.querySelector('.question')
  type('prompt', '적던 글')
  $('prompt').focus()
  $('prompt').setSelectionRange(1, 3)
  const before = calls.length
  setLanguage('en')
  assert.equal($('goal-list').querySelector('[data-goal]'), side)
  assert.match(side.textContent, /반품 서비스1\/2 stages doneNeeds you: 1/)
  assert.equal(card.querySelector('h3').textContent, 'Task #1 · claude · w1')
  assert.equal(card.querySelector('.card-status').textContent, 'Waiting for your approval')
  assert.equal(card.querySelector('pre').textContent, 'approve Bash: npm test')
  assert.deepEqual([...card.querySelectorAll('button')].map(b => b.textContent), ['Open terminal', 'No', 'Always allow', 'Yes'])
  assert.equal($('prompt').value, '적던 글')
  assert.equal(active(), $('prompt'))
  assert.deepEqual([$('prompt').selectionStart, $('prompt').selectionEnd], [1, 3])
  assert.equal(calls.length, before) // 데몬에 다시 묻지 않는다
  setLanguage('ko')
  assert.match(side.textContent, /1\/2 단계 완료확인 필요 1/)
  type('prompt', '')
})

test('열린 큰 목표 팝업이 바로 바뀌고, 고치던 칸과 초점이 남는다', () => {
  $('goal-list').querySelector('[data-goal]').click()
  assert.match($('goals-body').textContent, /1\/2 단계 완료 · 누적 12,345 토큰/)
  setLanguage('en')
  assert.match($('goals-body').textContent, /1\/2 stages done · 12,345 tokens so far/)
  assert.match($('goals-body').textContent, /Run #1 · In progress · 0\/2 tasks · Needs you: 1/)
  $('goals-edit').click()
  const field = $('goals-body').querySelector('li input')
  field.value = '고친 단계'
  field.focus()
  assert.equal(field.placeholder, 'Stage name')
  setLanguage('ko')
  assert.deepEqual(opened(), ['goals-dialog'])
  assert.equal($('goals-body').querySelector('li input'), field)
  assert.equal(field.value, '고친 단계')
  assert.equal(field.placeholder, '단계 이름')
  assert.equal(field.getAttribute('aria-label'), '1단계 이름')
  assert.equal(active(), field)
  assert.equal($('goals-submit').textContent, '이대로 확정')
  $('goals-close').click()
  $('goals-new').click()
  type('goals-text', '새 목표')
  setLanguage('en')
  assert.equal($('goals-text').value, '새 목표')
  assert.equal(active(), $('goals-text'))
  assert.equal($('goals-submit').textContent, 'Split into stages')
  setLanguage('ko')
  type('goals-text', '')
  esc('goals-dialog')
})

test('열린 설정 팝업이 바로 바뀌고, 저장하지 않은 선택이 남는다', async () => {
  $('settings').click()
  await until(() => $('settings-body').querySelector('input[name=auto_mode]') && !$('save-settings').disabled && /7,500/.test($('pane-app').textContent))
  const korean = $('settings-body').textContent
  const auto = $('settings-body').querySelector('input[name=auto_mode]')
  const count = $('settings-body').querySelector('.count select')
  auto.click()
  count.value = '3'
  count.dispatchEvent(new window.Event('change', { bubbles: true }))
  auto.focus()
  setLanguage('en')
  assert.deepEqual(opened(), ['settings-dialog'])
  assert.equal($('settings-body').querySelector('input[name=auto_mode]'), auto)
  assert.equal(auto.checked, true)
  assert.equal(active(), auto)
  assert.equal(count.value, '3')
  assert.equal($('undo-settings').hidden, false)
  assert.equal($('settings-body').querySelector('.count').firstChild.data, 'Up to')
  assert.match($('pane-workers').textContent, /Always allowed commands.*Bash\(go test:\*\) Remove/)
  assert.doesNotMatch($('pane-workers').textContent + $('pane-skills').textContent + $('settings-status').textContent, /[가-힣]/)
  assert.equal($('hc-state').textContent, 'hc connected · 1.2')
  assert.equal($('setup-state').textContent, 'All ready')
  assert.equal($('update-state').textContent, '0.3.0 · Last checked ' + messages.en.dateTime(checked))
  const gauges = window.document.querySelector('.gauges').textContent
  assert.match(gauges, /^Tasks7,500 tok · 75\.0%1 session\n7,500 tokens total\nInput \(no cache\) 1,234/)
  assert.match(gauges, /Judgment2,500 tok · 25\.0%2 calls/)
  setLanguage('ko')
  assert.equal($('settings-body').textContent, korean)
  $('undo-settings').click()
  esc('settings-dialog')
})

test('보이는 알림과 오류도 바뀌고, 데몬이 보낸 이유는 그대로다', async () => {
  app.PickFolder = async () => '/p/three'
  app.CheckFolder = async () => { throw new Error('권한 없음') }
  $('open-folder').click()
  await until(() => $('connection').textContent === '폴더 열기 실패 · 권한 없음')
  setLanguage('en')
  assert.equal($('connection').textContent, 'Could not open folder · 권한 없음')
  // 다른 곳이 문자열로 보낸 알림은 번역하지 않고, 지난 문구로 되돌아가지도 않는다.
  window.dispatchEvent(new window.CustomEvent('cera:notice', { detail: '계획 저장 실패' }))
  setLanguage('ko')
  assert.equal($('connection').textContent, '계획 저장 실패')
})
