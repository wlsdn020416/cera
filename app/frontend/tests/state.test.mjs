import assert from 'node:assert/strict'
import test from 'node:test'
import { page, run, task } from './dom.mjs'

const { window, $, load } = await page(`
  <span id="count"></span><div id="tasks"></div>
  <div id="landscape"><div id="comb"></div><div id="sky"></div><div class="flight" hidden></div><div id="meadow"></div></div>`)
const { attention, beeMark, beePlace, cards, panelRun, runCard, taskCard } = await load('/src/state.ts')
const { hive } = await load('/src/hive.ts')

const running = (...tasks) => run({ state: 'running', tasks })
const labels = card => card.actions.map(a => a.label)
const of = (state, more = {}) => labels(taskCard(running(), task(1, { state, ...more })))

test('작업 카드: 확인 필요·충돌은 검토하기, 실패는 다시 시도, 중단은 이어서 하기', () => {
  assert.deepEqual(of('waiting_user'), ['검토하기'])
  assert.deepEqual(of('conflict'), ['검토하기'])
  for (const state of ['failed', 'send_failed', 'timed_out']) assert.deepEqual(of(state), ['검토하기', '다시 시도'], state)
  assert.deepEqual(of('interrupted'), ['검토하기', '이어서 하기'])
})

test('작업 카드: 막힘은 작업자가 보고한 것만 다시 시도할 수 있다', () => {
  assert.deepEqual(of('blocked'), ['검토하기'])
  assert.deepEqual(of('blocked', { reported_block: true }), ['검토하기', '다시 시도'])
})

test('작업 카드: 일하는 중이거나 끝난 작업, 끝난 실행의 작업에는 버튼이 없다', () => {
  for (const state of ['planned', 'ready', 'dispatched', 'working', 'testing', 'review', 'merging', 'merged']) assert.deepEqual(of(state), [], state)
  assert.deepEqual(labels(taskCard(run({ state: 'cancelled' }), task(1, { state: 'failed' }))), [])
})

test('실행 카드: 초안은 실행, 모두 마치면 시작 브랜치에 합치기, 합치면 결과만', () => {
  assert.deepEqual(labels(runCard(run())), ['자세히', '실행'])
  assert.deepEqual(labels(runCard(running(task(1)))), [])
  assert.deepEqual(labels(runCard(run({ state: 'paused' }))), ['다시 시작'])
  assert.deepEqual(labels(runCard(run({ state: 'done', base_branch: 'dev' }))), ['dev에 합치기'])
  const landed = runCard(run({ state: 'done', base_branch: 'dev', landed_commit: 'abcdef1234' }))
  assert.deepEqual(landed.actions, [])
  assert.equal(landed.status, '✓ dev에 합침 · abcdef12')
  // 데몬이 알려 준 합칠 브랜치를 먼저 쓰고, 모르면 main이라고 짐작하지 않는다.
  assert.deepEqual(labels(runCard(run({ state: 'done', base_branch: undefined, target_branch: 'now' }))), ['now에 합치기'])
  assert.deepEqual(labels(runCard(run({ state: 'done', base_branch: undefined }))), ['합치기'])
})

test('실행 제목: 목표의 소제목이 아니라 데몬이 만든 제목을 쓰고, 없으면 번호로 보인다', () => {
  const goal = '## 목표\n주문에 쿠폰을 넣는다'
  assert.equal(runCard(run({ goal, title: '주문에 쿠폰을 넣는다' })).title, '주문에 쿠폰을 넣는다')
  assert.equal(runCard(run({ goal, title: undefined })).title, '실행 #1')
  const stopped = run({ goal, title: '주문에 쿠폰을 넣는다', state: 'running', tasks: [task(1, { state: 'interrupted' }), task(2, { state: 'interrupted' })] })
  assert.equal(cards([stopped], 1, new Set()).find(c => c.kind === 'resume').status, '주문에 쿠폰을 넣는다')
})

test('카드 목록: 합치지 않은 실행은 고르지 않아도 보이고, 처리한 카드는 이번에 본 것만 남는다', () => {
  const one = running(task(1, { state: 'waiting_user' }), task(2, { state: 'working' }))
  const landed = run({ id: 2, state: 'done', landed_commit: 'abc', tasks: [] })
  const keys = (runs, selected, seen = new Set()) => cards(runs, selected, seen).map(c => c.key)
  assert.deepEqual(keys([landed, one], undefined), ['run1', 'task1'])
  assert.deepEqual(keys([landed, one], 2), ['run1', 'task1', 'run2'])
  const after = running(task(1, { state: 'merged' }), task(2, { state: 'working' }))
  assert.deepEqual(keys([after], 1), ['run1'])
  assert.deepEqual(keys([after], 1, new Set(['task1'])), ['run1', 'task1'])
  // 질문 카드가 있는 막힌 작업은 카드를 겹쳐 보이지 않는다.
  const blocked = [running(task(1, { state: 'blocked' }))]
  assert.deepEqual(keys(blocked, 1), ['run1', 'task1'])
  assert.deepEqual(cards(blocked, 1, new Set(['task1']), undefined, new Set([1])).map(c => c.key), ['run1'])
  // 합칠 차례가 되면 실행 카드가 작업 카드 뒤에 온다.
  assert.deepEqual(keys([run({ state: 'done', tasks: [task(1, { state: 'merged' })] })], 1, new Set(['task1'])), ['task1', 'run1'])
  assert.deepEqual(keys([running(task(1, { state: 'interrupted' }), task(2, { state: 'interrupted' }))], 1), ['run1', 'task1', 'task2', 'resume1'])
})

test('작업 패널 실행: 고른 실행이 초안이거나 합쳐졌으면 진행 중인 실행을 보인다', () => {
  const draft = run({ id: 4 })
  const done = run({ id: 3, state: 'done' })
  const going = run({ id: 1, state: 'running' })
  assert.equal(panelRun([draft, done, going], draft).id, 1)
  assert.equal(panelRun([draft, done, going], done).id, 3)
  assert.equal(panelRun([draft, run({ id: 2, state: 'done', landed_commit: 'a' })], draft), undefined)
})

test('확인 필요: 모든 실행을 세고, 작업과 그 질문은 하나로, 실행 밖 터미널은 따로 센다', () => {
  const ask = more => ({ address: 'x', project: '/p', label: 'x', kind: 'question', msg: '?', ...more })
  const list = attention([running(task(1, { state: 'blocked' })), run({ id: 2, state: 'paused', tasks: [task(5, { state: 'failed' })] }), run({ id: 3, state: 'cancelled', tasks: [task(6, { state: 'failed' })] })],
    [ask({ task: 1 }), ask({ address: 'y' })])
  assert.deepEqual(list.map(a => [a.task?.id, a.question?.address]), [[1, 'x'], [5, undefined], [undefined, 'y']])
})

test('벌: 일하면 날고, 확인이 필요하거나 막히면 표시와 함께 내려앉고, 병합되면 꿀, 대기는 쉰다', () => {
  const place = state => beePlace(task(1, { state }))
  for (const state of ['dispatched', 'working', 'changes_requested', 'test_failed']) assert.equal(place(state), 'fly', state)
  for (const state of ['waiting_user', 'blocked', 'conflict', 'failed', 'send_failed', 'timed_out', 'interrupted']) {
    assert.equal(place(state), 'land', state)
    assert.ok(beeMark(task(1, { state })), state)
  }
  for (const state of ['planned', 'ready', 'testing', 'tested', 'review', 'merging']) {
    assert.equal(place(state), 'rest', state)
    assert.equal(beeMark(task(1, { state })), '')
  }
  assert.equal(place('merged'), 'honey')
})

test('벌집: 나는 벌은 다시 그려도 이어 날고, 상태는 글자로도 보이고, 누르면 그 작업을 연다', () => {
  const picked = []
  const canvas = hive(t => picked.push(t.id))
  canvas.render([task(1, { state: 'working' }), task(2), task(3, { state: 'working' })])
  const [first, third] = $('sky').children
  assert.equal($('sky').children.length, 2)
  canvas.render([task(1, { state: 'blocked' }), task(2, { state: 'working' }), task(3, { state: 'working', title: '새 이름' })])
  assert.equal(first.isConnected, false)
  assert.equal(third.isConnected, true)
  assert.deepEqual([...$('comb').children].map(c => c.dataset.place), ['land', 'fly', 'fly'])
  assert.equal($('comb').children[0].querySelector('.bubble').textContent, '!')
  assert.match($('tasks').children[0].textContent, /작업 1claude! 막힘/)
  third.click()
  $('tasks').children[0].click()
  $('comb').children[1].click()
  assert.deepEqual(picked, [3, 1, 2])
  canvas.render([task(1, { state: 'merged' })])
  assert.equal($('sky').children.length, 0)
  assert.equal($('comb').children[0].dataset.place, 'honey')
  assert.equal($('tasks').children.length, 1)
})

test('창이 가려지면 움직임을 멈춘다', () => {
  Object.defineProperty(window.document, 'hidden', { value: true, configurable: true })
  window.document.dispatchEvent(new window.Event('visibilitychange'))
  assert.equal(window.document.documentElement.classList.contains('away'), true)
  Object.defineProperty(window.document, 'hidden', { value: false, configurable: true })
  window.document.dispatchEvent(new window.Event('visibilitychange'))
  assert.equal(window.document.documentElement.classList.contains('away'), false)
})
