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

test('고친 목표로 계획을 세우다 실패하면 고친 글이 대화로 돌아온다', async () => {
  app.Plan = async () => { throw new Error('계획 실패') }
  type('chat-goal', '고친 목표')
  $('chat-send').click()
  await until(() => $('plan-error').textContent === '계획 실패')
  assert.equal(calls.findLast(c => c[0] === 'Plan')[2], '고친 목표')
  type('goal', '창에서 더 고친 목표')
  esc('planner')
  await until(() => !opened().length)
  assert.equal($('chat-goal').value, '창에서 더 고친 목표')
  assert.equal($('chat-log').children.length, 2)
  assert.equal(window.document.activeElement.id, 'chat-send')
})

test('단계로 나누기는 목표를 큰 목표 창으로 넘기고, 닫아도 대화가 남는다', async () => {
  $('chat-stages').click()
  assert.deepEqual(opened(), ['goals-dialog'])
  assert.equal($('goals-text').value, '창에서 더 고친 목표')
  esc('goals-dialog')
  assert.equal($('chat-log').children.length, 2)
  $('goals').click()
  assert.equal($('goals-text').value, '창에서 더 고친 목표')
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
  assert.deepEqual(opened(), ['planner'])
  await until(() => $('submit-plan').textContent === '이대로 실행')
  assert.equal($('prompt').value, '')
  assert.equal(count('GoalChat'), talks)
  assert.equal(calls.findLast(c => c[0] === 'Plan')[2], '바로 할 일')
  // 고친 칸은 닫을 때 저장한다.
  const title = window.document.querySelector('#proposal input')
  title.value = '새 제목'
  esc('planner')
  await until(() => !opened().length)
  assert.equal(calls.findLast(c => c[0] === 'EditPlan')[3].title, '새 제목')
  assert.equal($('toggle-work').hidden, false)
  assert.equal($('side').hidden, false)
  assert.equal($('start').textContent, '계획 확인')
})

test('승인 팝업은 떠 있는 팝업이 닫힌 뒤에 뜨고, 검토하기는 작업 패널을 연다', async () => {
  $('settings').click()
  app.Runs = async () => [run({ state: 'running', tasks: [task(1, { state: 'waiting_user' }), task(2)] })]
  const before = count('Runs')
  reload()
  await until(() => count('Runs') > before && !$('work-count').hidden)
  assert.deepEqual(opened(), ['settings-dialog'])
  esc('settings-dialog')
  await until(() => opened()[0] === 'approval-dialog')
  assert.equal($('work').hidden, true)
  $('approval-review').click()
  assert.deepEqual(opened(), [])
  assert.equal($('work').hidden, false)
  assert.equal($('work-count').textContent, '1')
})

test('단축키는 글을 쓰는 중이거나 팝업이 떠 있으면 동작하지 않고, 닫힌 패널의 작업을 승인하지 않는다', async () => {
  app.Decide = async () => task(1, { state: 'merged', updated_ms: 2 })
  key($('prompt'), 'a')
  key($('chat-goal'), 'a')
  $('settings').click()
  key(window.document.body, 'a')
  esc('settings-dialog')
  $('toggle-work').click()
  assert.equal($('work').hidden, true)
  key(window.document.body, 'a')
  assert.equal($('work').hidden, false)
  assert.equal(count('Decide'), 0)
  key(window.document.body, 'a')
  assert.equal(count('Decide'), 1)
  await tick()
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
  esc('setup-dialog')
  assert.equal($('setup-alert').hidden, false)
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

test('프로젝트가 없으면 가운데에 폴더 열기를 보여 준다', async () => {
  app.Connect = async () => ({ daemon_version: '1', projects: [], project: '' })
  window.dispatchEvent(new window.CustomEvent('cera:open-project', { detail: '' }))
  await until(() => !$('no-project').hidden)
  assert.equal($('chat').hidden, true)
  assert.equal($('prompt').disabled, true)
})
