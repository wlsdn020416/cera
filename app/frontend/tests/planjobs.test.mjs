// 계획을 세우는 동안의 대화 카드: 시작, 성공, 실패, 이어서 대화하기, 프로젝트 전환.
import assert from 'node:assert/strict'
import test, { beforeEach } from 'node:test'
import { backend, openApp, run, task, tick, until } from './dom.mjs'

const { app, calls } = backend()
const { window, $, opened, type, key } = await openApp(app)
const { document } = window
await until(() => !$('prompt').disabled && !$('settings').disabled, '연결')

const count = name => calls.filter(c => c[0] === name).length
const last = name => calls.findLast(c => c[0] === name)
const card = id => document.querySelector('[data-card="' + id + '"]')
const jobs = state => [...document.querySelectorAll('.card[data-state=' + state + ']')].filter(n => n.dataset.card.startsWith('plan-'))
const button = (node, label) => [...node.querySelectorAll('.card-actions:not([hidden]) button')].find(b => b.textContent === label)
const press = (node, label) => button(node, label).click()
const log = () => [...$('chat-log').children].map(n => n.dataset.card?.replace(/^plan-.*/, 'plan') ?? n.dataset.role ?? n.id)
const row = id => $('runs').querySelector('[data-run="' + id + '"]')
const note = '계획을 세우는 중입니다'

let runs = []
let plans = [] // 아직 끝나지 않은 계획
let nextRun = 100
function wait() {
  return new Promise((resolve, reject) => plans.push({
    done(more) { const made = run({ id: ++nextRun, title: '계획 ' + nextRun, ...more }); runs = [made, ...runs]; resolve(made); return 'run' + made.id },
    fail(why = '판단 실패') { reject(new Error(why)) },
  }))
}
async function go(path) {
  $('project').value = path
  $('project').dispatchEvent(new window.Event('change'))
  await tick(15)
}
const reload = () => go($('project').value)
async function direct(text) {
  type('prompt', text)
  $('direct-plan').click()
  await until(() => plans.length)
  return plans.pop()
}
/** 대화로 목표를 만든다. */
async function talk(text, goal) {
  app.GoalChat = async () => ({ message: '네', goal, tokens: 10 })
  type('prompt', text)
  key($('prompt'), 'Enter')
  await until(() => $('chat-status').hidden && $('chat-goal').value === goal, '목표')
}

beforeEach(async () => {
  // 앞 테스트가 남긴 카드와 대화를 치운다.
  for (const node of jobs('failed')) press(node, '목표 고치기')
  type('prompt', '')
  runs = []
  plans = []
  app.Plan = app.PlanStage = wait
  app.Runs = async () => runs
  app.Goals = async () => []
  await go('/p/one')
  $('chat-reset').click()
  assert.deepEqual(log(), [])
  assert.deepEqual(opened(), [])
})

test('바로 계획: 팝업 없이 카드가 놓이고, 같은 자리에서 계획 카드로 바뀐다', async () => {
  const plan = await direct('검색 안내\n문구 추가')
  assert.deepEqual(opened(), [])
  const [node] = jobs('planning')
  assert.equal(node.querySelector('h3').textContent, '계획 세우는 중')
  assert.equal(node.querySelector('.card-status').textContent, '검색 안내 문구 추가')
  assert.ok(node.querySelector('.plan-bee:not([hidden]) [aria-hidden=true]'))
  assert.equal(button(node, '다시 시도'), undefined)
  assert.ok($('chat-log').contains(node)) // role=log라 바뀐 글을 읽어 준다
  assert.equal($('prompt').value, '')
  assert.equal(document.activeElement.id, 'prompt')

  await talk('다음 이야기', '다음 목표')
  assert.deepEqual(log(), ['plan', 'user', 'assistant'])
  const made = plan.done()
  await until(() => card(made))
  await tick(15)
  assert.deepEqual(log(), [made, 'user', 'assistant'])
  assert.deepEqual([...card(made).querySelectorAll('button')].map(b => b.textContent), ['자세히', '실행'])
  assert.deepEqual(opened(), [])
  assert.equal(count('StartRunOnBranch'), 0)
})

test('대화로 만든 목표: 계획 중에 보낸 말은 새 대화로 가고, 계획과 토큰은 넘긴 대화에 묶인다', async () => {
  await talk('쿠폰', '쿠폰 목표')
  const chat = last('GoalChat')[2]
  $('chat-send').click()
  assert.deepEqual(opened(), [])
  assert.deepEqual(log(), ['user', 'assistant', 'goal', 'plan'])
  assert.equal($('chat-draft').hidden, true)
  assert.deepEqual([last('Plan')[2], last('Plan')[4]], ['쿠폰 목표', chat])

  await talk('다른 일', '다른 목표')
  assert.notEqual(last('GoalChat')[2], chat)
  assert.deepEqual(last('GoalChat')[3].map(m => m.text), ['다른 일'])
  type('prompt', '적던 글')
  type('chat-goal', '고치던 목표')
  $('chat-goal').focus()
  $('chat-goal').setSelectionRange(2, 4)
  const made = plans.pop().done()
  await until(() => card(made))
  await tick(15)
  assert.deepEqual(log(), ['user', 'assistant', 'goal', made, 'user', 'assistant'])
  assert.match(document.querySelector('[data-role=goal]').textContent, /계획을 세웠습니다/)
  assert.equal($('prompt').value, '적던 글')
  assert.equal($('chat-goal').value, '고치던 목표')
  assert.equal(document.activeElement.id, 'chat-goal')
  assert.deepEqual([$('chat-goal').selectionStart, $('chat-goal').selectionEnd], [2, 4])
})

test('큰 목표의 단계: 팝업을 닫고 카드를 보이며, 실패하면 그 큰 목표를 다시 연다', async () => {
  const stage = id => ({ id, seq: id, title: '단계 ' + id, goal: 'g', done_when: '', depends_on: [], done_ms: 0, ready: true, runs: [] })
  const goal = (id, title) => ({ id, title, goal: '', summary: '', state: 'active', done: 0, token_sum: 0, stages: [stage(id * 10 + 1), stage(id * 10 + 2)] })
  app.Goals = async () => [goal(1, '첫 목표'), goal(2, '둘째 목표')]
  await reload()
  await until(() => $('goal-list').querySelector('[data-goal="2"]'))
  const starts = () => [...$('goals-body').querySelectorAll('button')].filter(b => b.textContent === '이 단계 계획하기')
  $('goal-list').querySelector('[data-goal="2"]').click()
  starts()[1].click()
  assert.deepEqual(opened(), [])
  assert.equal(last('PlanStage')[2], 22)
  assert.match(jobs('planning')[0].textContent, /둘째 목표 · 22단계 단계 22/)

  // 세우는 중에는 다른 단계도 계획하지 못한다. 끝나면 열어 둔 팝업에서도 바로 풀린다.
  $('goal-list').querySelector('[data-goal="1"]').click()
  assert.deepEqual(starts().map(b => [b.disabled, b.title]), [[true, note], [true, note]])
  plans.pop().fail()
  await until(() => jobs('failed').length)
  assert.deepEqual(starts().map(b => [b.disabled, b.title]), [[false, ''], [false, '']])
  // 적던 새 큰 목표는 그대로 남는다.
  $('goals-new').click()
  type('goals-text', '적던 큰 목표')
  $('goals-dialog').dispatchEvent(new window.Event('cancel', { cancelable: true }))
  press(jobs('failed')[0], '목표 고치기')
  assert.deepEqual(opened(), ['goals-dialog'])
  assert.match($('goals-body').textContent, /둘째 목표/)
  assert.equal(jobs('failed').length, 0)
  $('goals-new').click()
  assert.equal($('goals-text').value, '적던 큰 목표')
  type('goals-text', '')
  $('goals-dialog').dispatchEvent(new window.Event('cancel', { cancelable: true }))
  app.Goals = async () => []
  await reload()
})

test('실패하면 이유를 보이고, 다시 시도해 성공하면 그 자리에 계획 카드가 온다', async () => {
  const plan = await direct('할 일')
  await talk('이어서', '새 목표')
  plan.fail('한도 초과')
  await until(() => jobs('failed').length)
  const [node] = jobs('failed')
  assert.equal(node.querySelector('[role=alert]').textContent, '한도 초과')
  assert.equal(node.querySelector('.plan-bee').hidden, true)
  const before = last('Plan')
  button(node, '다시 시도').focus()
  press(node, '다시 시도')
  assert.equal(jobs('planning')[0], node)
  assert.equal(node.querySelector('[role=alert]').textContent, '')
  assert.equal(document.activeElement, node) // 누른 버튼이 사라져도 초점이 남는다
  assert.deepEqual(last('Plan'), before) // 같은 키라 응답만 놓친 계획을 또 만들지 않는다
  const made = plans.pop().done()
  await until(() => card(made))
  assert.deepEqual(log(), [made, 'user', 'assistant'])
  assert.equal(document.activeElement, card(made))
  assert.equal(jobs('failed').length + jobs('planning').length, 0)
})

test('목표 고치기: 바로 계획한 글은 입력창으로, 적던 글 앞에 돌아온다', async () => {
  const plan = await direct('넘긴 글')
  type('prompt', '적던 글')
  plan.fail()
  await until(() => jobs('failed').length)
  assert.equal($('prompt').value, '적던 글')
  press(jobs('failed')[0], '목표 고치기')
  assert.equal($('prompt').value, '넘긴 글\n적던 글')
  assert.equal(document.activeElement.id, 'prompt')
  assert.deepEqual(log(), [])
})

test('목표 고치기: 대화로 만든 목표는 그 대화와 함께 돌아와, 다시 계획하면 같은 대화에 묶인다', async () => {
  await talk('쿠폰', '쿠폰 목표')
  const chat = last('GoalChat')[2]
  $('chat-send').click()
  plans.pop().fail()
  await until(() => jobs('failed').length)
  press(jobs('failed')[0], '목표 고치기')
  assert.equal($('chat-goal').value, '쿠폰 목표')
  assert.deepEqual(log(), ['user', 'assistant'])
  await talk('더 작게', '작은 쿠폰')
  assert.equal(last('GoalChat')[2], chat)
  assert.equal(last('GoalChat')[3].length, 3)
  $('chat-send').click()
  assert.equal(last('Plan')[4], chat)
  plans.pop().done()
  await until(() => !jobs('planning').length)
})

test('목표 고치기: 그 사이 새로 만든 목표나 오고 있는 답을 잃지 않는다', async () => {
  await talk('쿠폰', '첫 목표')
  $('chat-send').click()
  await talk('다른 일', '둘째 목표')
  plans.pop().fail()
  await until(() => jobs('failed').length)
  assert.equal($('chat-goal').value, '둘째 목표')
  press(jobs('failed')[0], '목표 고치기')
  assert.equal($('chat-goal').value, '첫 목표\n\n둘째 목표')
  assert.deepEqual(log(), ['user', 'assistant', 'user', 'assistant'])

  // 답을 기다리는 동안 돌아온 목표
  $('chat-reset').click()
  await talk('쿠폰', '첫 목표')
  $('chat-send').click()
  let answer
  app.GoalChat = () => new Promise(resolve => { answer = resolve })
  type('prompt', '다른 일')
  key($('prompt'), 'Enter')
  await until(() => answer)
  plans.pop().fail()
  await until(() => jobs('failed').length)
  press(jobs('failed')[0], '목표 고치기')
  assert.equal($('chat-goal').value, '첫 목표')
  answer({ message: '네', goal: '셋째 목표', tokens: 1 })
  await until(() => $('chat-status').hidden)
  assert.equal($('chat-goal').value, '첫 목표\n\n셋째 목표')
  assert.deepEqual(log(), ['user', 'assistant', 'user', 'assistant'])
})

test('새 대화나 로고를 눌러도 카드가 남고, 실패한 목표는 지금 대화로 돌아온다', async () => {
  await talk('쿠폰', '쿠폰 목표')
  const chat = last('GoalChat')[2]
  $('chat-send').click()
  $('chat-reset').click()
  $('home').click()
  assert.deepEqual(log(), ['plan'])
  plans.pop().fail()
  await until(() => jobs('failed').length)
  $('chat-reset').click()
  $('home').click()
  assert.deepEqual(log(), ['plan'])
  press(jobs('failed')[0], '목표 고치기')
  assert.equal($('chat-goal').value, '쿠폰 목표')
  $('chat-send').click()
  assert.equal(last('Plan')[4], chat)
  plans.pop().done()
  await until(() => !jobs('planning').length)
})

test('한 프로젝트에서 계획은 하나만 세우고, 목표 다듬기는 막지 않는다', async () => {
  const first = await direct('첫 일')
  first.fail()
  await until(() => jobs('failed').length)
  const [failed] = jobs('failed')
  const second = await direct('둘째 일')
  await talk('이야기', '셋째 목표')
  type('prompt', '넷째 일')
  const before = count('Plan')
  for (const b of [$('direct-plan'), $('chat-send'), button(failed, '다시 시도')]) {
    assert.equal(b.disabled, true, b.textContent)
    assert.equal(b.title, note)
    b.click()
  }
  assert.equal(count('Plan'), before)
  assert.equal($('send').disabled, false)
  assert.equal($('chat-stages').disabled, false)
  assert.equal(button(failed, '목표 고치기').disabled, false)
  second.done()
  await until(() => !jobs('planning').length)
  for (const b of [$('direct-plan'), $('chat-send'), button(failed, '다시 시도')]) {
    assert.equal(b.disabled, false, b.textContent)
    assert.notEqual(b.title, note)
  }
})

test('프로젝트를 바꾸면 카드가 따라오지 않고, 돌아오면 진행 중이거나 끝난 상태가 보인다', async () => {
  const mine = await direct('하나의 일')
  const own = runs
  runs = []
  await go('/p/two')
  assert.deepEqual(log(), [])
  type('prompt', '둘의 일')
  assert.equal($('direct-plan').disabled, false) // 다른 프로젝트의 계획은 막지 않는다
  await go('/p/one')
  assert.deepEqual(log(), ['plan'])
  assert.equal(jobs('planning').length, 1)

  await go('/p/two')
  assert.equal($('prompt').value, '둘의 일')
  runs = own
  const made = mine.done()
  const kept = runs
  runs = []
  await tick(15)
  assert.deepEqual(log(), [])
  assert.equal($('prompt').value, '둘의 일')
  type('prompt', '')
  runs = kept
  await go('/p/one')
  await until(() => card(made))
  assert.deepEqual(log(), [made])

  const bad = await direct('실패할 일')
  await go('/p/two')
  bad.fail()
  await tick(15)
  assert.equal(jobs('failed').length, 0)
  await go('/p/one')
  assert.equal(jobs('failed').length, 1)
})

test('다른 실행을 보고 있을 때 끝나면 선택은 그대로고 카드만 놓인다', async () => {
  runs = [run({ id: 60, title: '지난 일', state: 'done', landed_commit: 'abcdef1234', tasks: [task(600, { run_id: 60, state: 'merged' })] })]
  await reload()
  const plan = await direct('할 일')
  row(60).click()
  // 프로젝트를 바꿨다 돌아와도 보던 실행은 보던 것이다.
  await go('/p/two')
  await go('/p/one')
  const made = plan.done()
  await until(() => card(made))
  await tick(15)
  assert.equal(row(60).getAttribute('aria-current'), 'true')
  assert.equal(row(made.slice(3)).getAttribute('aria-current'), 'false')
  // 아직 실행하지 않은 계획은 새 대화를 시작해도 남는다.
  $('chat-reset').click()
  assert.ok(card(made))
})

test('지난 말을 읽는 중에 카드의 높이가 바뀌어도 읽던 줄이 움직이지 않는다', async () => {
  const plan = await direct('할 일')
  await talk('이야기', '목표')
  // 카드 하나는 높이 50, 실패하면 90. 나머지 줄은 500이다.
  const heights = n => n.dataset.state === 'planning' ? 50 : n.dataset.state === 'failed' ? 90 : 500
  const scroller = $('chat')
  const real = window.Element.prototype.getBoundingClientRect
  Object.defineProperty(scroller, 'scrollHeight', { configurable: true, get: () => [...$('chat-log').children].reduce((sum, n) => sum + heights(n), 0) })
  Object.defineProperty(scroller, 'clientHeight', { configurable: true, value: 300 })
  window.Element.prototype.getBoundingClientRect = function () {
    const list = [...$('chat-log').children]
    if (!list.includes(this)) return { top: 0, bottom: 0 }
    const top = list.slice(0, list.indexOf(this)).reduce((sum, n) => sum + heights(n), 0) - scroller.scrollTop
    return { top, bottom: top + heights(this) }
  }
  try {
    scroller.scrollTop = 120 // 카드 아래의 말을 읽는 중
    plan.fail()
    await until(() => jobs('failed').length)
    assert.equal(scroller.scrollTop, 160)
  } finally {
    window.Element.prototype.getBoundingClientRect = real
    delete scroller.scrollHeight
    delete scroller.clientHeight
  }
})
