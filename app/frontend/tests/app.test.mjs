import assert from 'node:assert/strict'
import test from 'node:test'
import { backend, openApp, run, task, tick, until } from './dom.mjs'

const fake = backend()
const { app, calls } = fake
const ui = await openApp(app)
const { window, $, opened, esc, type, key } = ui
const count = name => calls.filter(c => c[0] === name).length
const reload = () => window.dispatchEvent(new window.CustomEvent('cera:open-project', { detail: '/p/one' }))
await until(() => !$('prompt').disabled && !$('settings').disabled, '연결')
await tick()

test('대화가 없으면 꿀벌과 안내만 보이고, 실행이 없으면 작업 패널 버튼이 없다', () => {
  assert.equal($('chat-empty').hidden, false)
  assert.equal($('chat-empty').textContent, '무엇을 만들까요?')
  assert.equal($('toggle-work').hidden, true)
  assert.equal($('no-project').hidden, true)
  assert.equal($('connection').hidden, true)
  assert.deepEqual(opened(), [])
})

test('아이콘 버튼에는 aria-label과 title이 있다', () => {
  for (const button of window.document.querySelectorAll('button.icon')) {
    assert.ok(button.title && button.getAttribute('aria-label'), button.id)
  }
})

test('Enter로 보내고, Shift+Enter와 한글 조합 중 Enter로는 보내지 않는다', async () => {
  app.GoalChat = async () => ({ message: '**네**', goal: '쿠폰 목표', tokens: 1200 })
  type('prompt', '쿠폰')
  assert.equal(key($('prompt'), 'Enter', { shiftKey: true }).defaultPrevented, false)
  key($('prompt'), 'Enter', { isComposing: true })
  key($('prompt'), 'Enter', { keyCode: 229 })
  $('prompt').dispatchEvent(new window.Event('compositionstart'))
  key($('prompt'), 'Enter')
  $('prompt').dispatchEvent(new window.Event('compositionend'))
  assert.equal(count('GoalChat'), 0)
  key($('prompt'), 'Enter')
  assert.equal($('prompt').value, '')
  assert.equal($('chat-status').hidden, false)
  await until(() => !$('chat-draft').hidden, '목표')
  const rows = [...$('chat-log').children]
  assert.deepEqual(rows.map(r => r.dataset.role), ['user', 'assistant'])
  assert.ok(rows[1].querySelector('.bee'))
  assert.equal(rows[1].querySelector('.answer strong').textContent, '네')
  assert.equal($('chat-goal').value, '쿠폰 목표')
  assert.equal($('chat-empty').hidden, true)
})

test('대화가 실패하면 보낸 말과 그 사이 적은 글을 모두 돌려준다', async () => {
  let fail
  app.GoalChat = () => new Promise((_, reject) => { fail = reject })
  type('prompt', '첫 말')
  key($('prompt'), 'Enter')
  await until(() => fail)
  type('prompt', '다음 말')
  fail(new Error('끊김'))
  await until(() => $('chat-error').textContent === '끊김')
  assert.equal($('prompt').value, '첫 말\n다음 말')
  assert.equal($('chat-log').children.length, 2)
  type('prompt', '')
})

test('프로젝트를 바꿨다 돌아와도 대화와 적던 글이 남는다', async () => {
  type('prompt', '적던 글')
  $('project').value = '/p/two'
  $('project').dispatchEvent(new window.Event('change'))
  await tick()
  assert.equal($('prompt').value, '')
  assert.equal($('chat-empty').hidden, false)
  $('project').value = '/p/one'
  $('project').dispatchEvent(new window.Event('change'))
  await tick()
  assert.equal($('prompt').value, '적던 글')
  assert.equal($('chat-log').children.length, 2)
  type('prompt', '')
})

test('고친 목표로 계획을 세우다 실패하면 [목표 고치기]로 고친 글이 대화로 돌아온다', async () => {
  app.Plan = async () => { throw new Error('계획 실패') }
  type('chat-goal', '고친 목표')
  $('chat-send').click()
  const failed = () => window.document.querySelector('.card[data-state=failed]')
  await until(failed)
  assert.equal(failed().querySelector('[role=alert]').textContent, '계획 실패')
  assert.equal(calls.findLast(c => c[0] === 'Plan')[2], '고친 목표')
  press(failed(), '목표 고치기')
  assert.equal($('chat-goal').value, '고친 목표')
  assert.equal($('chat-log').children.length, 2)
  assert.equal(window.document.activeElement.id, 'chat-goal')
})

test('단계로 나누기는 목표를 큰 목표 창으로 넘기고, 닫아도 대화가 남는다', async () => {
  $('chat-stages').click()
  assert.deepEqual(opened(), ['goals-dialog'])
  assert.equal($('goals-text').value, '고친 목표')
  esc('goals-dialog')
  assert.equal($('chat-log').children.length, 2)
  assert.equal($('chat-draft').hidden, false)
  $('goals').click()
  assert.equal($('goals-text').value, '고친 목표')
  esc('goals-dialog')
  assert.equal(window.document.activeElement.id, 'prompt') // 사이드바가 닫혀 있어 버튼이 보이지 않는다
})

test('저장하지 않은 설정은 닫았다 열어도 남고, 되돌릴 수 있다', async () => {
  const box = () => window.document.querySelector('#settings-body input[name=auto_mode]')
  $('settings').click()
  await until(() => box() && !$('save-settings').disabled)
  assert.equal($('undo-settings').hidden, true)
  box().click()
  assert.equal($('undo-settings').hidden, false)
  esc('settings-dialog')
  assert.equal(window.document.activeElement.id, 'settings')
  $('settings').click()
  await until(() => box() && !$('save-settings').disabled)
  assert.equal(box().checked, true)
  $('undo-settings').click()
  assert.equal(box().checked, false)
  assert.equal($('undo-settings').hidden, true)
  esc('settings-dialog')
})

test('바로 계획은 대화 없이 계획을 세우고, 성공하면 입력창을 비운다', async () => {
  const draft = run()
  app.Plan = async () => draft
  app.Runs = async () => [draft]
  app.EditPlan = async () => draft
  const talks = count('GoalChat')
  type('prompt', '바로 할 일')
  $('direct-plan').click()
  assert.equal($('prompt').value, '')
  await until(() => card('run1'))
  assert.deepEqual(opened(), []) // 팝업은 저절로 열리지 않는다
  assert.equal(count('GoalChat'), talks)
  assert.equal(calls.findLast(c => c[0] === 'Plan')[2], '바로 할 일')
  press(card('run1'), '자세히')
  assert.deepEqual(opened(), ['planner'])
  // 고친 칸은 닫을 때 저장한다.
  const title = window.document.querySelector('#proposal input')
  title.value = '새 제목'
  esc('planner')
  await until(() => !opened().length)
  assert.equal(calls.findLast(c => c[0] === 'EditPlan')[3].title, '새 제목')
  assert.equal($('toggle-work').hidden, true) // 초안은 아직 실행이 아니다
  assert.deepEqual(labels(card('run1')), ['자세히', '실행'])
})

const card = id => window.document.querySelector('[data-card=' + id + ']')
const labels = node => [...node.querySelectorAll('.card-actions:not([hidden]) button')].map(b => b.textContent)
const press = (node, label) => [...node.querySelectorAll('button')].find(b => b.textContent === label).click()
const serve = async (...runs) => {
  app.Runs = async () => runs
  const before = count('Runs')
  reload()
  await until(() => count('Runs') > before)
  await tick()
}
const active = (...tasks) => run({ state: 'running', branch: 'cera/run-1', tasks })

test('자세히에서 고른 조건부 자동 병합은 카드의 실행에도 쓰이고, 시작하면 작업 패널이 열린다', async () => {
  press(card('run1'), '자세히')
  assert.deepEqual(opened(), ['planner'])
  $('auto-merge').click()
  esc('planner')
  await until(() => !opened().length)
  assert.match(card('run1').textContent, /조건부 자동 병합/)
  const started = active(task(1, { state: 'working' }), task(2))
  app.StartRunOnBranch = async () => started
  app.Runs = async () => [started]
  press(card('run1'), '실행')
  await until(() => !$('work').hidden, '작업 패널')
  assert.deepEqual(calls.findLast(c => c[0] === 'StartRunOnBranch').slice(1, 4), ['/p/one', 1, true])
  assert.deepEqual(labels(card('run1')), [])
  assert.equal($('rail').hidden, true)
  assert.equal($('sky').children.length, 1)
})

test('작업 패널을 닫으면 진행 줄이 보이고, 닫은 상태를 기억한다', async () => {
  $('close-work').click()
  assert.equal($('work').hidden, true)
  assert.equal($('rail').hidden, false)
  assert.equal($('rail-text').textContent, '진행 중 1 · 합침 0/2')
  assert.equal($('rail-need').hidden, true)
  assert.equal(JSON.parse(window.localStorage.getItem('cera:panels')).work, false)
  await serve(active(task(1, { state: 'working' }), task(2)))
  assert.equal($('work').hidden, true)
  $('rail-open').click()
  assert.equal($('work').hidden, false)
  $('close-work').click()
})

test('확인 대기 팝업은 저절로 뜨지 않고 카드와 "확인 필요"로 보인다', async () => {
  await serve(active(task(1, { state: 'waiting_user' }), task(2)))
  assert.deepEqual(opened(), [])
  assert.deepEqual(labels(card('task1')), ['검토하기'])
  assert.equal($('rail-need').textContent, '확인 필요 1')
  $('toggle-work').click()
  assert.equal($('focus-waiting').hidden, false)
  assert.equal($('rail-need').hidden || $('rail').hidden, true)
  $('close-work').click()
  $('rail-need').click()
  assert.deepEqual(opened(), ['review'])
  assert.match($('context').textContent, /#1/)
  esc('review')
})

test('리뷰 지적을 읽은 뒤에만 승인할 수 있고, 지적은 승인 버튼 옆에 보인다', async () => {
  let give
  app.TaskDetail = () => new Promise(resolve => { give = () => resolve({
    spec: '지시', reports: [], events: [{ seq: 1, ms: 1, type: 'task.waiting_user', source: 'engine', data: { verdict: 'changes', summary: '요약', findings: [{ severity: 'high', file: 'a.ts', line: 3, reason: '널 확인 없음' }] } }],
  }) })
  press(card('task1'), '검토하기')
  await until(() => give)
  assert.equal($('approve').disabled, true)
  give()
  await until(() => !$('approve').disabled)
  assert.match($('review-findings').textContent, /지적 1개.*high · a\.ts:3.*널 확인 없음/)
  assert.ok($('decision').compareDocumentPosition($('review-findings')) & window.Node.DOCUMENT_POSITION_PRECEDING)
  esc('review')
  app.TaskDetail = async (_, id) => ({ spec: '지시 ' + id, reports: [], events: [] })
})

test('쓰던 반려 의견은 닫았다 열어도 남고, 쓰는 중에는 단축키가 동작하지 않는다', async () => {
  const before = count('Decide')
  press(card('task1'), '검토하기')
  await until(() => !$('approve').disabled)
  key($('content'), 'r')
  assert.equal($('rejection').hidden, false)
  type('comment', '널 확인 추가')
  key($('comment'), 'a')
  key($('comment'), 'Enter', { isComposing: true })
  esc('review')
  assert.equal(count('Decide'), before)
  press(card('task1'), '검토하기')
  assert.equal($('comment').value, '널 확인 추가')
  assert.equal($('rejection').hidden, false)
  $('cancel').click()
  esc('review')
})

test('승인·반려 단축키는 검토 팝업에서만 동작한다', async () => {
  const before = count('Decide')
  const merged = task(1, { state: 'merged', updated_ms: 2 })
  app.Decide = async () => merged
  key(window.document.body, 'a')
  key($('prompt'), 'a')
  key(card('task1'), 'a')
  assert.equal(count('Decide'), before)
  press(card('task1'), '검토하기')
  await until(() => !$('approve').disabled)
  app.Runs = async () => [active(merged, task(2, { state: 'working' }))]
  key($('content'), 'a')
  await until(() => !opened().length)
  assert.deepEqual(calls.findLast(c => c[0] === 'Decide').slice(1, 5), ['/p/one', 1, 'approve', ''])
  await until(() => /병합 완료/.test(card('task1').textContent))
  assert.deepEqual(labels(card('task1')), [])
})

test('충돌은 풀 방법을 채운 의견으로 작업자에게 돌려보낸다', async () => {
  await serve(active(task(1, { state: 'conflict', note: '병합 충돌: a.ts' })))
  press(card('task1'), '검토하기')
  await until(() => !$('resolve').disabled && !$('resolve').hidden)
  assert.equal($('approve').textContent, '다시 합치기')
  $('resolve').click()
  assert.match($('comment').value, /cera\/run-1[\s\S]*a\.ts/)
  app.Decide = async () => task(1, { state: 'working', attempt: 1, updated_ms: 3 })
  $('send-reject').click()
  await until(() => !opened().length)
  assert.equal(calls.findLast(c => c[0] === 'Decide')[3], 'reject')
})

test('다시 시도가 실패하면 이유를 카드에 보인다', async () => {
  await serve(active(task(1, { state: 'failed' }), task(2, { state: 'interrupted' }), task(3, { state: 'interrupted' })))
  assert.deepEqual(opened(), [])
  app.Retry = async () => { throw new Error('배정 불가') }
  press(card('task1'), '다시 시도')
  await until(() => /배정 불가/.test(card('task1').textContent))
  const before = count('Retry')
  app.Retry = async (_, id) => task(id, { state: 'ready', attempt: 1, updated_ms: 4 })
  press(card('resume1'), '모두 이어서 하기')
  await until(() => count('Retry') === before + 2)
  await tick()
})

const worker = more => ({ address: 'w1', name: 'w1', agent: 'claude', state: 'live', status: 'blocked', kind: 'permission', msg: 'approve Bash: npm test', turn: 1, labels: { 'cera.project': '/p/one' }, ...more })
const ask = async (...workers) => {
  app.State = async () => ({ seq: 1, hc: { connected: true, version: '1' }, workers })
  await serve(active(task(1, { state: 'blocked' })))
}
const question = () => window.document.querySelector('#chat-log .question[data-state=blocked]')

test('권한 요청은 원문을 보이고, Y/N은 그 카드에 초점이 있을 때만 답한다', async () => {
  await ask(worker({ task: '1' }))
  assert.deepEqual(opened(), [])
  assert.equal(question().querySelector('pre').textContent, 'approve Bash: npm test')
  assert.deepEqual(labels(question()), ['터미널 열기', '아니오', '항상 허용', '예'])
  assert.equal($('rail-need').textContent, '확인 필요 1') // 작업과 그 질문은 하나
  app.Answer = async () => {}
  key(window.document.body, 'y')
  key($('prompt'), 'y')
  assert.equal(count('Answer'), 0)
  question().focus()
  key(question(), 'y')
  await until(() => count('Answer') === 1)
  assert.deepEqual(calls.findLast(c => c[0] === 'Answer').slice(1, 4), ['/p/one', 1, 'yes'])
  await until(() => /예를 보냈습니다/.test(question().textContent))
  key(question(), 'y') // 답한 질문에 또 답하지 않는다
  assert.equal(count('Answer'), 1)
  await ask()
  assert.equal(question(), null)
  assert.match(window.document.querySelector('.question[data-state=answered]').textContent, /예를 보냈습니다/)
})

test('실행이 없어도 앱에서 연 터미널의 질문을 보이고, 원문이 없으면 답 버튼을 주지 않는다', async () => {
  app.State = async () => ({ seq: 1, hc: { connected: true, version: '1' }, workers: [worker({ address: 's1', labels: { 'cera.project': '/p/one', 'cera.session': '1', 'cera.title': '셸' }, msg: 'Proceed?' })] })
  await serve()
  assert.match(question().textContent, /셸/)
  assert.equal($('need').textContent, '확인 필요 1')
  assert.equal($('need').hidden, false)
  $('need').click()
  assert.equal(window.document.activeElement, question())
  app.TerminalAnswer = async () => {}
  press(question(), '아니오')
  await until(() => count('TerminalAnswer') === 1)
  assert.deepEqual(calls.findLast(c => c[0] === 'TerminalAnswer').slice(1), ['s1', 'no'])
  app.State = async () => ({ seq: 1, hc: { connected: true, version: '1' }, workers: [worker({ msg: '', kind: 'trust' })] })
  await serve()
  assert.deepEqual(labels(question()), ['터미널 열기'])
  app.State = async () => ({ seq: 1, hc: { connected: true, version: '1' }, workers: [] })
})

test('다른 실행을 보고 있어도 확인 필요가 보인다', async () => {
  const other = run({ id: 2, goal: '## 목표\n지난 일', title: '지난 일', state: 'done', landed_commit: 'abcdef123456', tasks: [task(9, { run_id: 2, state: 'merged' })] })
  await serve(other, active(task(1, { state: 'waiting_user' })))
  assert.equal(card('run2'), null) // 끝난 실행은 직접 골라야 보인다
  const row = id => $('runs').querySelector('[data-run="' + id + '"]')
  assert.match(row(1).textContent, /#1 · 실행 중확인 필요 1/)
  assert.equal(row(2).querySelector('.side-title').textContent, '지난 일')
  assert.equal(row(2).title, '지난 일')
  assert.doesNotMatch(row(2).textContent, /확인 필요/)
  $('toggle-side').click()
  row(2).click()
  assert.equal(row(2).getAttribute('aria-current'), 'true')
  assert.equal($('rail-need').textContent, '확인 필요 1')
  assert.match(card('run2').textContent, /main에 합침 · abcdef12/)
  assert.ok(card('task1'))
  const past = $('runs').querySelector('.side-tasks button')
  past.click()
  assert.match($('context').textContent, /#9/)
  esc('review')
  assert.equal(window.document.activeElement, past)
  assert.equal(JSON.parse(window.localStorage.getItem('cera:panels')).side, true)
  $('toggle-side').click()
})

const goal = more => ({ id: 7, title: '반품 서비스', goal: '', summary: '', state: 'active', done: 1, token_sum: 10, stages: [
  { id: 1, seq: 1, title: '사진', goal: 'g', done_when: '', depends_on: [], done_ms: 1, ready: true, runs: [] },
  { id: 2, seq: 2, title: '판별', goal: 'g', done_when: '', depends_on: [1], done_ms: 0, ready: true, runs: [{ id: 1, state: 'running', merged: 0, tasks: 2, waiting: 1, landed: false }] },
], ...more })

test('사이드바에 큰 목표의 진행이 보이고, 누르면 그 목표의 팝업이 열린다', async () => {
  app.Goals = async () => [goal(), goal({ id: 8, title: '둘째 목표', done: 0 })]
  await serve(active(task(1, { state: 'waiting_user' })))
  await until(() => $('goal-list').children.length === 2)
  $('toggle-side').click()
  const [first, second] = $('goal-list').children
  assert.match(first.textContent, /반품 서비스1\/2 단계 완료확인 필요 1/)
  assert.equal(first.querySelector('progress').value, 1)
  second.click()
  assert.deepEqual(opened(), ['goals-dialog'])
  assert.match($('goals-body').textContent, /둘째 목표/)
  // 고치다가 닫은 내용은 그 목표를 다시 열면 이어진다.
  $('goals-edit').click()
  window.document.querySelector('#goals-body > input').value = '고친 이름'
  esc('goals-dialog')
  assert.equal(window.document.activeElement, second)
  first.click()
  assert.match($('goals-body').textContent, /반품 서비스/)
  esc('goals-dialog')
  second.click()
  $('goals-edit').click()
  assert.equal(window.document.querySelector('#goals-body > input').value, '고친 이름')
  esc('goals-dialog')
  app.Goals = async () => { throw new Error('목표 오류') }
  await serve(active(task(1, { state: 'waiting_user' })))
  await until(() => /목표 오류/.test($('goal-list-error').textContent))
  app.Goals = async () => []
  $('toggle-side').click()
})

test('좁은 창에서는 사이드바와 작업 패널 가운데 하나만 열리고, 확인 필요는 늘 보인다', async () => {
  const shown = () => ['side', 'work'].filter(id => !$(id).hidden)
  const needs = () => ['need', 'rail-need', 'focus-waiting'].filter(id => !$(id).closest('[hidden]'))
  app.Runs = async () => [active(task(1, { state: 'waiting_user' }))]
  $('toggle-side').click()
  $('toggle-work').click()
  assert.deepEqual(shown(), ['side', 'work'])
  ui.narrow(true)
  assert.deepEqual(shown(), ['work'])
  assert.deepEqual(needs(), ['focus-waiting'])
  ui.narrow(false)
  assert.deepEqual(shown(), ['side', 'work']) // 넓히면 열어 둔 대로 돌아온다
  ui.narrow(true)
  $('toggle-side').click()
  assert.deepEqual(shown(), ['side'])
  assert.deepEqual(needs(), ['need']) // 진행 줄은 사이드바가 덮는다
  assert.equal($('toggle-work').getAttribute('aria-expanded'), 'false')
  $('toggle-work').click()
  assert.deepEqual(shown(), ['work'])
  key(window.document.body, 'Escape')
  assert.deepEqual(shown(), [])
  assert.equal(window.document.activeElement.id, 'toggle-work')
  assert.deepEqual(needs(), ['rail-need'])
  $('toggle-side').click()
  $('chat').click()
  assert.deepEqual(shown(), [])
  ui.narrow(false)
  assert.deepEqual(shown(), [])
})

const pane = name => window.document.querySelector('[data-pane=' + name + ']').click()

test('설정 팝업에서 터미널을 열고 닫으며, 실패하면 팝업과 메인에 모두 보인다', async () => {
  app.State = async () => ({ seq: 1, hc: { connected: true, version: '1.2' }, workers: [worker({ address: 's1', status: 'idle', msg: '', labels: { 'cera.project': '/p/one', 'cera.session': '1', 'cera.title': '셸' } })] })
  await serve()
  $('settings').click()
  pane('terminals')
  assert.equal($('save-settings').hidden, true)
  assert.equal($('pane-workers').hidden, true)
  $('recipient').value = [...$('recipient').options].find(o => /셸/.test(o.textContent)).value
  $('recipient').dispatchEvent(new window.Event('change'))
  app.OpenTerminal = async () => { throw new Error('창 없음') }
  $('open-terminal').click()
  await until(() => /창 없음/.test($('terminal-error').textContent))
  assert.match($('connection').textContent, /창 없음/)
  assert.equal($('close-session').hidden, false)
  app.StopSession = async () => {}
  $('close-session').click()
  await until(() => count('StopSession') === 1)
  assert.equal(calls.findLast(c => c[0] === 'StopSession')[1], 's1')
  const before = count('State')
  $('all').click()
  await until(() => count('State') > before)
  assert.equal(calls.findLast(c => c[0] === 'State')[2], true)
  $('all').click()
  esc('settings-dialog')
  app.State = async () => ({ seq: 1, hc: { connected: true, version: '1.2' }, workers: [] })
})

test('설정 팝업의 앱 상태에서 hc 연결·토큰·알림을 보고, 환경 점검으로 바꿔 연다', async () => {
  const tokens = total => ({ total, input: 1, output: 2, cache_read: 3, cache_write: 4, calls: 1 })
  app.Cost = async () => ({ run: { run_id: 1, honey: tokens(75000), wax: tokens(25000) } })
  await serve(run({ id: 21 }))
  $('settings').click()
  pane('app')
  assert.equal($('hc-state').textContent, 'hc 연결됨 · 1.2')
  assert.equal($('setup-state').textContent, '모두 준비됨')
  await until(() => /75k tok · 75\.0%/.test(window.document.querySelector('.gauges').textContent))
  assert.match(window.document.querySelector('.gauges').textContent, /^작업.*판단/s)
  const box = window.document.querySelector('#pane-app input[type=checkbox]')
  app.SetNotifications = async () => {}
  box.click()
  await until(() => count('SetNotifications') === 1)
  assert.equal(calls.findLast(c => c[0] === 'SetNotifications')[1], true)
  // 저장하지 않은 작업자 설정은 환경 점검으로 바꿨다 돌아와도 남는다.
  pane('workers')
  await until(() => $('settings-body').querySelector('input[name=auto_mode]') && !$('save-settings').disabled)
  $('settings-body').querySelector('input[name=auto_mode]').click()
  pane('app')
  $('setup').click()
  assert.deepEqual(opened(), ['setup-dialog'])
  await until(() => !$('setup-later').disabled)
  esc('setup-dialog')
  assert.equal(window.document.activeElement.id, 'settings')
  $('settings').click()
  assert.equal($('pane-app').hidden, false) // 보던 구역이 다시 보인다
  pane('workers')
  await until(() => $('settings-body').querySelector('input[name=auto_mode]')?.checked)
  $('undo-settings').click()
  esc('settings-dialog')
})

test('모두 마친 실행은 카드에서 합치고, 합치면 결과만 남는다', async () => {
  const done = run({ state: 'done', base_branch: 'dev', tasks: [task(1, { state: 'merged' })] })
  await serve(done)
  assert.deepEqual(labels(card('run1')), ['dev에 합치기'])
  assert.equal($('rail').hidden, false)
  press(card('run1'), 'dev에 합치기')
  await until(() => !$('confirm-land').disabled)
  app.Land = async () => ({})
  app.Runs = async () => [{ ...done, landed_commit: '1234567890', landed_into: 'dev' }]
  $('confirm-land').click()
  await until(() => /dev에 합침 · 12345678/.test(card('run1').textContent))
  assert.deepEqual(labels(card('run1')), [])
  assert.equal($('rail').hidden, true)
  assert.equal($('toggle-work').hidden, true)
})

test('대화로 만든 목표는 계획을 세우면 결과만 남고, 다음 말은 새 대화로 보낸다', async () => {
  app.Plan = async () => run({ id: 5 })
  app.Runs = async () => [run({ id: 5 })]
  $('chat-send').click()
  assert.equal($('chat-draft').hidden, true)
  await until(() => card('run5'))
  const goal = window.document.querySelector('#chat-log [data-role=goal]')
  assert.match(goal.textContent, /계획을 세웠습니다/)
  assert.equal(goal.querySelector('button'), null)
  assert.ok(goal.compareDocumentPosition(card('run5')) & window.Node.DOCUMENT_POSITION_FOLLOWING)
  app.GoalChat = async () => ({ message: '네', goal: '', tokens: 1 })
  type('prompt', '다음 일')
  key($('prompt'), 'Enter')
  await until(() => $('chat-status').hidden)
  assert.deepEqual(calls.findLast(c => c[0] === 'GoalChat')[3].map(m => m.text), ['다음 일'])
})

test('단계로 나누기에서 돌아와 다른 큰 목표를 만들면 대화에서 쓰던 목표는 그대로 남는다', async () => {
  app.Goals = async () => [goal()]
  app.GoalChat = async () => ({ message: '네', goal: '쓰던 목표', tokens: 1 })
  app.DesignGoal = async () => goal({ id: 9, title: '새로 만든 목표' })
  await serve()
  await until(() => $('goal-list').querySelector('[data-goal]'))
  type('prompt', '새 이야기')
  $('send').click()
  await until(() => $('chat-goal').value === '쓰던 목표')
  $('chat-stages').click()
  $('goals-close').click() // 뒤로
  $('goals-new').click()
  type('goals-text', '전혀 다른 목표')
  $('goals-submit').click()
  await until(() => window.document.querySelector('#goals-body > input')?.value === '새로 만든 목표')
  assert.equal($('chat-draft').hidden, false)
  assert.equal($('chat-goal').value, '쓰던 목표')
  esc('goals-dialog')
  // 넘긴 글로 바로 만들면 전처럼 그 목표는 처리된 것으로 남는다.
  app.DesignGoal = async () => goal({ id: 10, title: '넘긴 목표' })
  $('chat-stages').click()
  $('goals-submit').click()
  await until(() => $('chat-draft').hidden)
  esc('goals-dialog')
  app.Goals = async () => []
  await serve()
})

test('로고는 팝업과 겹친 패널을 닫고 메인 대화로 가며, 처리 중인 팝업은 닫지 않는다', async () => {
  const logo = id => window.document.querySelector('#' + id + ' > .home')
  assert.equal($('home').tagName, 'BUTTON')
  for (const dialog of window.document.querySelectorAll('dialog')) assert.ok(logo(dialog.id), dialog.id)
  $('settings').click()
  logo('settings-dialog').click()
  assert.deepEqual(opened(), [])
  assert.equal(window.document.activeElement.id, 'prompt')
  ui.narrow(true)
  $('toggle-side').click()
  $('home').click()
  assert.equal($('side').hidden, true)
  assert.equal(window.document.activeElement.id, 'prompt')
  ui.narrow(false)
  // 실행을 시작하는 동안에는 Esc처럼 닫히지 않는다. 실패하면 초안을 남기고 닫힌다.
  app.Plan = async () => run({ id: 31 })
  app.Runs = async () => [run({ id: 31 })]
  type('prompt', '할 일')
  $('direct-plan').click()
  await until(() => card('run31'))
  let fail
  app.StartRunOnBranch = () => new Promise((_, reject) => { fail = () => reject(new Error('시작 실패')) })
  press(card('run31'), '자세히')
  $('submit-plan').click()
  await until(() => fail)
  logo('planner').click()
  assert.deepEqual(opened(), ['planner'])
  fail()
  await until(() => $('plan-error').textContent === '시작 실패')
  logo('planner').click()
  await until(() => !opened().length)
  assert.equal(window.document.activeElement.id, 'prompt')
})

const release = more => ({ version: '0.4.0', notes: '## 바뀐 점\n<img src=x onerror=alert(1)>[글](https://example.com/)', size: 20_000_000, page_url: '', installable: true, ...more })
const update = more => ui.emit('cera:update', { current: '0.3.0', dev: false, auto_check: true, checking: false, checked_ms: 5, phase: '', received: 0, release: release(), ...more })

test('답을 기다리다 지난 실행을 봐도 질문 바로 뒤에 답이 오고, 로고를 누르면 지난 실행이 사라진다', async () => {
  const past = id => run({ id, title: '지난 ' + id, state: 'done', landed_commit: 'abcdef1234', tasks: [task(id * 10, { run_id: id, state: 'merged' })] })
  const runs = [past(92), past(91)]
  app.Runs = async () => runs
  reload()
  await until(() => window.document.querySelector('[data-run="91"]'), '지난 실행')
  if (!$('chat-reset').hidden) $('chat-reset').click()
  const pick = id => window.document.querySelector('[data-run="' + id + '"]').click()
  const log = () => [...$('chat-log').children].map(n => n.dataset.card ?? n.dataset.role ?? n.id).filter(Boolean) // 앞 테스트의 질문 카드는 뺀다
  let answer
  app.GoalChat = () => new Promise(resolve => { answer = resolve })
  type('prompt', '질문')
  key($('prompt'), 'Enter')
  await until(() => answer)
  pick(91)
  assert.deepEqual(log(), ['user', 'chat-status', 'run91'])
  answer({ message: '답', goal: '', tokens: 1 })
  await until(() => $('chat-status').hidden, '답')
  assert.deepEqual(log(), ['user', 'assistant', 'run91'])

  // 다른 실행에 갔다 오면 지난 자리가 아니라 맨 아래에 다시 보인다.
  app.GoalChat = async () => ({ message: '둘째 답', goal: '', tokens: 1 })
  pick(92)
  type('prompt', '둘째')
  key($('prompt'), 'Enter')
  await until(() => log().filter(x => x === 'assistant').length === 2, '둘째 답')
  pick(91)
  assert.equal(log().at(-1), 'run91')

  $('home').click()
  assert.deepEqual(log(), ['user', 'assistant', 'user', 'assistant'])
  $('chat-reset').click()
  assert.deepEqual(log(), [])
})

test('끝난 실행은 한꺼번에, 초안은 하나씩 치우고, 치운 실행은 되돌린다', async () => {
  const all = [
    run({ id: 95, title: '초안', state: 'draft' }),
    run({ id: 94, title: '안 합침', state: 'done' }),
    run({ id: 93, title: '합침', state: 'done', landed_commit: 'abcdef1234' }),
    run({ id: 92, title: '취소', state: 'cancelled' }),
    run({ id: 91, title: '멈춤', state: 'paused' }),
    run({ id: 90, title: '멈췄지만 도는 중', state: 'paused', tasks: [task(900, { state: 'working' })] }),
  ]
  const away = new Set()
  app.Runs = async () => all.filter(r => !away.has(r.id))
  app.ArchivedRuns = async () => all.filter(r => away.has(r.id))
  app.ArchiveRuns = async (_, ids, archived) => { for (const id of ids) archived ? away.add(id) : away.delete(id) }
  const shown = () => [...$('runs').querySelectorAll('[data-run]')].map(n => Number(n.dataset.run))
  reload()
  await until(() => shown().length === 6)
  assert.equal($('runs-archived').hidden, true)
  $('runs-tidy').click()
  await until(() => shown().length === 4 && !$('runs-archived').hidden, '치우기')
  assert.deepEqual(shown(), [95, 94, 91, 90])
  assert.equal($('runs-tidy').hidden, true)

  window.document.querySelector('[data-run="95"]').click()
  $('runs').querySelector('.side-archive').click()
  await until(() => shown().length === 3)
  assert.equal(window.document.querySelector('[data-card="run95"]'), null)
  window.document.querySelector('[data-run="94"]').click()
  assert.equal($('runs').querySelector('.side-archive'), null, '합치지 않은 실행을 치울 수 있다')

  window.document.querySelector('[data-run="90"]').click()
  assert.equal($('runs').querySelector('.side-archive'), null, '도는 작업이 있는데 치울 수 있다')
  window.document.querySelector('[data-run="91"]').click()
  $('runs').querySelector('.side-archive').click()
  await until(() => shown().length === 2)

  assert.equal($('runs-archived').textContent, '치운 실행 4')
  $('runs-archived').click()
  app.ArchiveRuns = async () => { throw new Error('끊김') }
  $('archived').querySelector('button').click()
  await until(() => $('runs-error').textContent === '끊김')
  app.ArchiveRuns = async (_, ids) => ids.forEach(id => away.delete(id))
  $('archived').querySelector('button').click()
  await until(() => shown().includes(95), '되돌리기')
  assert.equal($('runs-error').textContent, '')
  app.Runs = app.ArchivedRuns = async () => []
  reload()
  await until(() => !shown().length)
})

test('업데이트 확인 실패는 설정에만 보인다', () => {
  update({ release: undefined, check_error: '확인 실패: 연결 없음' })
  assert.equal($('update-alert').hidden, true)
  assert.equal($('connection').hidden, true)
  assert.equal($('update-check-error').textContent, '확인 실패: 연결 없음')
  assert.ok($('update-check-error').closest('#pane-app'))
})

test('새 버전은 위쪽 줄에 알리고, 버튼을 눌러야만 설치하며, 진행을 보이고 취소할 수 있다', async () => {
  update()
  assert.equal($('update-alert').textContent, '새 버전 0.4.0')
  assert.deepEqual(opened(), []) // 저절로 뜨지 않는다
  $('update-alert').click()
  assert.deepEqual(opened(), ['update-dialog'])
  assert.match($('update-version').textContent, /0\.3\.0 → 0\.4\.0 · 20\.0MB/)
  assert.equal($('update-notes').querySelector('img'), null)
  $('update-notes').querySelector('a').click()
  assert.deepEqual(ui.urls, ['https://example.com/'])
  assert.equal(count('InstallUpdate'), 0)

  app.InstallUpdate = async () => { throw new Error('작업 3 진행 중. 끝난 뒤 설치하세요') }
  $('update-install').click()
  await until(() => /작업 3 진행 중/.test($('update-error').textContent))
  app.InstallUpdate = async () => update({ phase: 'downloading' })
  $('update-install').click()
  await until(() => !$('update-progress').hidden)
  assert.equal(count('InstallUpdate'), 2)
  assert.equal($('update-error').textContent, '')
  update({ phase: 'downloading', received: 5_000_000 })
  assert.equal($('update-bar').value, 25)
  assert.equal($('update-size').textContent, '5.0/20.0MB')
  assert.equal($('update-install').hidden, true)
  app.CancelUpdate = async () => {}
  $('update-cancel').click()
  assert.equal(count('CancelUpdate'), 1)
  esc('update-dialog') // 닫아도 진행은 위쪽 줄에 보인다
  assert.equal($('update-alert').textContent, '업데이트 25%')
  update({ phase: 'restarting' })
  assert.equal($('update-cancel').hidden, true)
})

test('검증·설치 실패는 위쪽 줄과 팝업에 보이고, 본 뒤에는 새 버전 알림으로 돌아간다', () => {
  update({ error: '검증 실패: 받은 파일의 체크섬이 다릅니다' })
  assert.equal($('update-alert').textContent, '업데이트 실패')
  $('update-alert').click()
  assert.equal($('update-error').textContent, '검증 실패: 받은 파일의 체크섬이 다릅니다')
  assert.equal($('update-install').hidden, false)
  assert.equal($('update-page').hidden, false)
  esc('update-dialog')
  assert.equal($('update-alert').textContent, '새 버전 0.4.0')
  // 다시 켠 뒤 알게 된 실패. 새 버전을 아직 확인하지 못했어도 보인다.
  const last = { from: '0.3.0', version: '0.4.0', ok: false, error: '앱을 교체하지 못했습니다', at_ms: 9 }
  update({ release: undefined, last })
  assert.equal($('update-alert').textContent, '업데이트 실패')
  $('update-alert').click()
  assert.match($('update-error').textContent, /앱을 교체하지 못했습니다/)
  assert.equal($('update-install').hidden, true)
  esc('update-dialog')
  assert.equal($('update-alert').hidden, true)
  assert.equal(window.localStorage.getItem('cera:update-seen'), '9')
})

test('앱에서 설치할 수 없는 버전은 이유와 다운로드 페이지를 보인다', async () => {
  update({ release: release({ installable: false, reason: '서명되지 않은 릴리스입니다' }) })
  $('update-alert').click()
  assert.equal($('update-error').textContent, '서명되지 않은 릴리스입니다')
  assert.equal($('update-install').hidden, true)
  app.OpenUpdatePage = async () => {}
  $('update-page').click()
  assert.equal(count('OpenUpdatePage'), 1)
  esc('update-dialog')
})

test('설정에서 지금 확인하고 자동 확인을 끈다', async () => {
  app.CheckUpdate = async () => update({ release: undefined, checked_ms: 77 })
  $('update-check').click()
  await until(() => $('update-state').textContent === '0.3.0 · 최신 버전')
  app.SetAutoUpdateCheck = async () => { throw new Error('디스크') }
  $('update-auto').click()
  await until(() => /디스크/.test($('update-check-error').textContent))
  assert.equal($('update-auto').checked, true)
  app.SetAutoUpdateCheck = async on => update({ release: undefined, auto_check: on })
  $('update-auto').click()
  await until(() => count('SetAutoUpdateCheck') === 2)
  await tick()
  assert.equal($('update-auto').checked, false)
  assert.equal($('update-check-error').textContent, '')
})

test('실행 조회 오류, hc 끊김, 필수 프로그램 누락을 메인에 계속 보여 준다', async () => {
  app.Runs = async () => { throw new Error('DB 잠김') }
  app.State = async () => ({ seq: 1, hc: { connected: false, error: 'x' }, workers: [] })
  app.CheckSetup = async () => [{ id: 'git', name: 'git', state: 'missing', required: true, why: '필요', link: '' }]
  reload()
  await until(() => $('run-error').textContent.includes('DB 잠김'))
  assert.equal($('hc').dataset.connected, 'false')
  $('setup').click()
  await until(() => !$('setup-alert').hidden)
  assert.match($('setup-alert').textContent, /git/)
  assert.match($('setup-state').textContent, /필수 준비 필요 · git/)
  esc('setup-dialog')
  assert.equal($('setup-alert').hidden, false)
})

test('데몬이 끊겨도 메인에 알리고, 설정을 열어 상태를 볼 수 있다', async () => {
  app.Connect = async () => { throw new Error('소켓 없음') }
  reload()
  await until(() => /데몬 연결 끊김/.test($('connection').textContent))
  assert.equal($('connection').hidden, false)
  assert.equal($('settings').disabled, false)
  $('settings').click()
  assert.equal($('hc-state').textContent, 'hc 확인 불가')
  esc('settings-dialog')
  app.Connect = async () => ({ daemon_version: '1', projects: ['/p/one', '/p/two'], project: '/p/one' })
  reload()
  await until(() => $('connection').hidden)
})

test('프로젝트 메뉴에 폴더 열기와 빼기가 있고, 팝업을 닫으면 메뉴 버튼으로 돌아간다', async () => {
  $('project-menu').click()
  assert.equal($('project-menu-list').hidden, false)
  $('remove-project').click()
  assert.equal($('project-menu-list').hidden, true)
  assert.deepEqual(opened(), ['remove-dialog'])
  esc('remove-dialog')
  assert.equal(window.document.activeElement.id, 'project-menu')
})

test('역할별 AI 설정은 바로 저장되고 자동 전환은 동의해야 켜진다', async () => {
  $('settings').click()
  $('pick-agents').click()
  const panel = $('pane-agents')
  const chat = panel.querySelector('[name=chat]')
  const auto = panel.querySelector('[name=auto_switch]')
  await until(() => !chat.matches(':disabled'))
  assert.equal(chat.value, 'claude')
  assert.equal(auto.checked, false)
  chat.value = 'codex'
  chat.dispatchEvent(new window.Event('change', { bubbles: true }))
  await tick()
  assert.deepEqual(calls.findLast(c => c[0] === 'SetAgentSettings')[1],
    { chat: 'codex', plan: 'claude', review: 'claude', worker: 'auto', auto_switch: false })
  auto.click()
  await tick()
  assert.equal(calls.findLast(c => c[0] === 'SetAgentSettings')[1].auto_switch, true)
  app.SetAgentSettings = async () => { throw new Error('저장 실패') }
  auto.click()
  await tick()
  assert.equal(auto.checked, true)
  assert.match(panel.textContent, /저장 실패/)
  esc('settings-dialog')
})

test('한도 카드에서 다른 에이전트로 시도 번호를 확인하고 넘긴다', async () => {
  app.SwitchAgent = async (_, id, attempt, agent) => task(id, { agent, attempt: attempt + 1, state: 'ready' })
  await serve(active(task(34, { agent: 'claude', state: 'usage_limit', attempt: 2 })))
  const node = card('task34')
  assert.match(node.textContent, /한도 초과/)
  assert.deepEqual(labels(node), ['검토하기', '다시 시도', 'Codex로 이어서 하기'])
  press(node, 'Codex로 이어서 하기')
  await tick()
  assert.deepEqual(calls.findLast(c => c[0] === 'SwitchAgent').slice(2), [34, 2, 'codex'])
  await serve(active(task(35, { agent: 'codex', state: 'usage_limit' })))
  assert.ok(labels(card('task35')).includes('Claude로 이어서 하기'))
})

test('프로젝트가 없으면 가운데에 폴더 열기를 보여 준다', async () => {
  app.Connect = async () => ({ daemon_version: '1', projects: [], project: '' })
  window.dispatchEvent(new window.CustomEvent('cera:open-project', { detail: '' }))
  await until(() => !$('no-project').hidden)
  assert.equal($('chat').hidden, true)
  assert.equal($('prompt').disabled, true)
})
