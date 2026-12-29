// 합칠 브랜치 고르기: 계획 카드와 계획 팝업, 실행 요청, 시작한 실행의 표시, 합치기 팝업.
import assert from 'node:assert/strict'
import test, { beforeEach } from 'node:test'
import { backend, openApp, run, task, tick, until } from './dom.mjs'

const { app, calls } = backend()
const { window, $, opened, esc } = await openApp(app)
const { document } = window
await until(() => !$('prompt').disabled && !$('settings').disabled, '연결')

const last = name => calls.findLast(c => c[0] === name)
const count = name => calls.filter(c => c[0] === name).length
const card = id => document.querySelector('[data-card="run' + id + '"]')
const press = (id, action) => card(id).querySelector('[data-action=' + action + ']').click()
const pickIn = node => node.querySelector('.branch select')
const nameIn = node => node.querySelector('.branch input')
const hintIn = node => node.querySelector('.branch small')
const texts = node => [...pickIn(node).options].map(o => o.text)
const alertOf = id => card(id).querySelector('.card-error').textContent
const sent = () => ({ ...last('StartRunOnBranch')[4] })
const view = more => ({ current: 'main', detached: false, commit: 'abcdef1234', suggested: 'feat/coupon', branches: ['main', 'dev', 'release/1'].map(name => ({ name, checked_out: name === 'main' })), ...more })

function choose(node, text) {
  const select = pickIn(node)
  select.focus()
  select.value = [...select.options].find(o => o.text === text).value
  select.dispatchEvent(new window.Event('change', { bubbles: true }))
}
function write(node, text) {
  const input = nameIn(node)
  input.focus()
  input.value = text
  input.dispatchEvent(new window.Event('input', { bubbles: true }))
}
async function go(path) {
  $('project').value = path
  $('project').dispatchEvent(new window.Event('change'))
  await tick(15)
}
let next = 0
/** 새 초안 하나를 화면에 놓는다. 선택은 실행마다 남으므로 번호를 새로 쓴다. */
async function draft(branches = view(), ...others) {
  const plan = run({ id: ++next, base_branch: undefined, target_branch: '' })
  let runs = [plan, ...others]
  app.Branches = async () => branches
  app.Runs = async path => path === '/p/one' ? runs : []
  await go('/p/two')
  await go('/p/one')
  await until(() => card(plan.id) && texts(card(plan.id)).length > 2, '브랜치 목록')
  return { id: plan.id, plan, serve: (...list) => { runs = list } }
}
const started = (id, branch) => run({ id, state: 'running', base_branch: branch, target_branch: branch, target_checked_out: false, tasks: [task(id * 10, { run_id: id, state: 'working' })] })

beforeEach(() => { assert.deepEqual(opened(), []) })

test('기본값은 지금 브랜치이고, 그대로 실행하면 보인 이름을 함께 보낸다', async () => {
  const { id, serve } = await draft()
  assert.deepEqual(texts(card(id)), ['지금 브랜치 · main', '새 브랜치 만들기', 'dev', 'release/1'])
  assert.equal(pickIn(card(id)).value, 'current')
  assert.equal(nameIn(card(id)).hidden, true)
  const live = started(id, 'main')
  app.StartRunOnBranch = async () => { serve(live); return live }
  press(id, 'run')
  await until(() => card(id).dataset.state === 'running')
  assert.deepEqual(last('StartRunOnBranch').slice(1, 4), ['/p/one', id, false])
  assert.deepEqual(sent(), { mode: 'current', name: '', current: 'main' })
  // 시작한 뒤에는 고르는 칸 없이 이름만 보인다.
  assert.equal(pickIn(card(id)).closest('label').hidden, true)
  assert.equal(card(id).querySelector('.branch p').textContent, '합칠 브랜치 · main')
  assert.equal($('run-target').textContent, '합칠 브랜치 · main')
})

test('새 브랜치: 제안한 이름을 고치면 카드와 팝업이 같은 값을 쓰고, 커서가 움직이지 않는다', async () => {
  const { id, serve } = await draft()
  choose(card(id), '새 브랜치 만들기')
  assert.equal(document.activeElement, pickIn(card(id)))
  assert.equal(nameIn(card(id)).hidden, false)
  assert.equal(nameIn(card(id)).value, 'feat/coupon')
  assert.equal(hintIn(card(id)).textContent, '지금 브랜치 main에서 만듭니다.')
  const input = nameIn(card(id))
  write(card(id), 'feat/쿠폰')
  input.setSelectionRange(2, 2)
  window.dispatchEvent(new window.Event('focus'))
  await tick(15)
  assert.equal(document.activeElement, input)
  assert.equal(input.selectionStart, 2)

  press(id, 'detail')
  assert.equal(pickIn($('planner')).value, 'new')
  assert.equal(nameIn($('planner')).value, 'feat/쿠폰')
  write($('planner'), 'feat/쿠폰-2')
  assert.equal(nameIn(card(id)).value, 'feat/쿠폰-2')
  const live = started(id, 'feat/쿠폰-2')
  app.StartRunOnBranch = async () => { serve(live); return live }
  $('submit-plan').click()
  await until(() => !opened().length)
  assert.deepEqual(sent(), { mode: 'new', name: 'feat/쿠폰-2', current: 'main' })
  assert.equal(card(id).querySelector('.branch p').textContent, '합칠 브랜치 · feat/쿠폰-2')
})

test('팝업에서 고른 기존 브랜치는 카드에 보이고, 프로젝트를 바꿨다 돌아와도 남는다', async () => {
  const { id, serve } = await draft()
  press(id, 'detail')
  choose($('planner'), 'dev')
  assert.equal(pickIn(card(id)).selectedOptions[0].text, 'dev')
  esc('planner')
  await until(() => !opened().length)
  await go('/p/two')
  assert.equal(card(id), null)
  await go('/p/one')
  await until(() => card(id))
  assert.equal(pickIn(card(id)).selectedOptions[0].text, 'dev')
  const live = started(id, 'dev')
  app.StartRunOnBranch = async () => { serve(live); return live }
  press(id, 'run')
  await until(() => card(id).dataset.state === 'running')
  assert.deepEqual(sent(), { mode: 'existing', name: 'dev', current: 'main' })
})

test('카드에서 실패하면 이유를 보이고 초안으로 남아, 다시 골라 실행한다', async () => {
  const { id, serve } = await draft()
  choose(card(id), 'dev')
  app.StartRunOnBranch = async () => {
    app.Branches = async () => view({ branches: [{ name: 'main', checked_out: true }, { name: 'release/1', checked_out: false }] })
    throw new Error('dev 브랜치가 없습니다. 브랜치를 다시 골라 주세요')
  }
  press(id, 'run')
  await until(() => /dev 브랜치가 없습니다/.test(alertOf(id)))
  // 없어진 브랜치를 말없이 다른 값으로 바꾸지 않는다.
  await until(() => pickIn(card(id)).selectedOptions[0].text === 'dev · 없는 브랜치')
  assert.match(alertOf(id), /dev 브랜치가 없습니다/)
  assert.equal(pickIn(card(id)).disabled, false)
  choose(card(id), 'release/1')
  const live = started(id, 'release/1')
  app.StartRunOnBranch = async () => { serve(live); return live }
  press(id, 'run')
  await until(() => card(id).dataset.state === 'running')
  assert.equal(sent().name, 'release/1')
  assert.equal(alertOf(id), '')
})

test('팝업에서 이름이 겹쳐 실패하면 팝업에 이유가 보이고, 이름을 고쳐 실행한다', async () => {
  const { id, serve } = await draft()
  press(id, 'detail')
  choose($('planner'), '새 브랜치 만들기')
  write($('planner'), 'dev')
  app.StartRunOnBranch = async () => { throw new Error('이미 있는 브랜치 이름입니다: dev') }
  $('submit-plan').click()
  await until(() => $('plan-error').textContent === '이미 있는 브랜치 이름입니다: dev')
  assert.deepEqual(opened(), ['planner'])
  assert.equal(nameIn($('planner')).readOnly, false)
  assert.equal(nameIn($('planner')).value, 'dev')
  write($('planner'), 'dev-2')
  const live = started(id, 'dev-2')
  app.StartRunOnBranch = async () => { serve(live); return live }
  $('submit-plan').click()
  await until(() => !opened().length)
  assert.equal(sent().name, 'dev-2')
})

test('확정했지만 브랜치가 없어져 초안으로 돌아온 계획은 이유를 남기고 다시 고른다', async () => {
  const { id, plan, serve } = await draft()
  serve({ ...plan, state: 'queued', base_branch: 'gone', target_branch: 'gone' })
  await go('/p/one')
  await until(() => card(id).dataset.state === 'queued')
  app.StartRun = async () => { serve(plan); throw new Error('gone 브랜치가 없습니다') }
  press(id, 'start')
  await until(() => alertOf(id))
  await go('/p/one')
  await until(() => card(id)?.dataset.state === 'draft')
  assert.match(alertOf(id), /gone 브랜치가 없습니다/)
  assert.equal(pickIn(card(id)).closest('label').hidden, false)
})

test('분리된 HEAD: 지금 그대로 실행할 수 있고, 새 브랜치나 기존 브랜치도 고른다', async () => {
  const { id } = await draft(view({ current: '', detached: true }))
  assert.equal(texts(card(id))[0], '지금 브랜치 없음 · 분리된 HEAD abcdef12')
  assert.ok(texts(card(id)).includes('main'))
  app.StartRunOnBranch = async () => { throw new Error('x') }
  press(id, 'run')
  await until(() => alertOf(id) === 'x')
  assert.deepEqual(sent(), { mode: 'current', name: '', current: '' })
  choose(card(id), '새 브랜치 만들기')
  assert.equal(hintIn(card(id)).textContent, '지금 커밋 abcdef12에서 만듭니다.')
})

test('창으로 돌아오면 지금 브랜치를 다시 읽고, 읽지 못해도 이유를 보이고 실행을 막지 않는다', async () => {
  const { id } = await draft()
  app.Branches = async () => view({ current: 'dev' })
  window.dispatchEvent(new window.Event('focus'))
  await until(() => texts(card(id))[0] === '지금 브랜치 · dev')
  app.Branches = async () => { throw new Error('git 오류') }
  const before = count('Branches')
  window.dispatchEvent(new window.Event('focus'))
  await until(() => /git 오류/.test(hintIn(card(id)).textContent))
  await tick(20)
  assert.equal(count('Branches'), before + 1) // 실패를 되풀이해 읽지 않는다
  assert.equal(card(id).querySelector('[data-action=run]').disabled, false)
})

test('진행 중인 실행이 있어도 다른 계획을 실행하고, 실행마다 합칠 브랜치가 보인다', async () => {
  const first = started(500, 'main')
  const { id, serve } = await draft(view(), first)
  choose(card(id), 'dev')
  const second = started(id, 'dev')
  app.StartRunOnBranch = async () => { serve(second, first); return second }
  press(id, 'run')
  await until(() => card(id).dataset.state === 'running')
  assert.equal(card(500).querySelector('.branch p').textContent, '합칠 브랜치 · main')
  assert.equal(card(id).querySelector('.branch p').textContent, '합칠 브랜치 · dev')
  assert.equal($('run-target').textContent, '합칠 브랜치 · dev')
})

test('합치기 팝업은 실제 브랜치 이름을 쓰고, 체크아웃되지 않았으면 파일이 바뀌지 않는다고 알린다', async () => {
  const done = run({ id: 600, state: 'done', base_branch: 'dev', target_branch: 'dev', tasks: [task(6000, { run_id: 600, state: 'merged' })] })
  app.Runs = async () => [done]
  await go('/p/one')
  await until(() => card(600))
  const preview = more => ({ target: 'dev', branch: 'cera/run-600', commits: [], files: [], stat: '', checked_out_at: '', blocked: '', ...more })
  const look = async more => {
    app.LandPreview = async () => preview(more)
    press(600, 'land')
    await until(() => !$('close-land').disabled)
  }
  await look()
  assert.equal($('land-title').textContent, 'dev에 합치기')
  assert.match($('land-folder').textContent, /지금 폴더의 파일은 바뀌지 않습니다/)
  esc('land-dialog')
  await look({ checked_out_at: '/p/one' })
  assert.equal($('land-folder').textContent, '')
  esc('land-dialog')
  await look({ blocked: '충돌', conflict_files: ['a.ts'] })
  assert.equal($('sync-land').textContent, 'dev 받아와 충돌 풀기')
  assert.match($('land-error').textContent, /\[dev 받아와 충돌 풀기\].*dev 브랜치는 바뀌지 않습니다/)
  assert.doesNotMatch($('land-dialog').textContent, /main/)
  esc('land-dialog')
})
