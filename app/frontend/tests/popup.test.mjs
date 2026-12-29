import assert from 'node:assert/strict'
import test from 'node:test'
import { page, tick } from './dom.mjs'

const { window, $, load, opened, esc } = await page(`
  <button id="one">하나</button><button id="two">둘</button><textarea id="prompt"></textarea>
  <dialog id="a"><button id="in-a">안</button><input id="a-text"></dialog>
  <dialog id="b"><button id="in-b">안</button></dialog>
  <dialog id="c"><button id="in-c">안</button></dialog>`)
const { popup, popupOpen, onIdle } = await load('/src/popup.ts')

let busy = false
const closed = []
const a = popup($('a'), { busy: () => busy, closed: () => closed.push('a') })
const b = popup($('b'), { closed: () => closed.push('b') })
const c = popup($('c'))
$('one').onclick = () => a.open()
$('two').onclick = () => c.open()
$('in-a').onclick = () => b.open()
const active = () => window.document.activeElement.id

async function reset() {
  busy = false
  for (const p of [a, b, c]) p.close()
  await tick()
  closed.length = 0
  window.document.activeElement.blur()
}

test('다른 팝업을 열면 지금 팝업과 바꾸고, 닫으면 처음 누른 버튼으로 초점이 돌아간다', async () => {
  await reset()
  $('one').click() // WebKit처럼 초점을 주지 않은 채 누른다
  $('a-text').value = '적던 글'
  assert.deepEqual(opened(), ['a'])
  $('in-a').click()
  assert.deepEqual(opened(), ['b'])
  assert.deepEqual(closed, ['a'])
  assert.equal($('a-text').value, '적던 글')
  await tick() // 늦게 온 a의 close 이벤트가 b를 닫지 않는다
  assert.deepEqual(opened(), ['b'])
  esc('b')
  assert.deepEqual(opened(), [])
  assert.equal(active(), 'one')
  assert.deepEqual(closed, ['a', 'b'])
})

test('처리 중이면 Esc로 닫히지 않고 다른 팝업으로 바뀌지도 않는다', async () => {
  await reset()
  $('one').click()
  busy = true
  esc('a')
  assert.equal(b.open(), false)
  assert.deepEqual(opened(), ['a'])
  busy = false
  esc('a')
  assert.equal(popupOpen(), false)
  assert.deepEqual(closed, ['a'])
})

test('저절로 뜨는 팝업은 떠 있는 팝업을 밀어내지 않고, 닫힌 뒤에 띄울 기회를 얻는다', async () => {
  await reset()
  $('one').click()
  assert.equal(c.offer(), false)
  assert.deepEqual(opened(), ['a'])
  let from
  onIdle(dialog => { from ??= dialog.id; c.offer($('in-c')) })
  a.close()
  await tick()
  assert.equal(from, 'a')
  assert.deepEqual(opened(), ['c'])
  assert.equal(active(), 'in-c')
})

test('글을 쓰던 중에 저절로 뜬 팝업은 버튼에 초점을 주지 않는다', async () => {
  await reset()
  await tick()
  c.close()
  $('prompt').focus()
  assert.equal(b.offer($('in-b')), true)
  assert.equal(active(), 'b')
  esc('b')
  assert.equal(active(), 'prompt')
})

test('브라우저가 강제로 닫아도 정리하고 초점을 돌려준다', async () => {
  await reset()
  await tick()
  c.close()
  $('one').click()
  $('a').close()
  await tick(1)
  assert.deepEqual(closed, ['a'])
  assert.equal(a.isOpen(), false)
})

test('누른 버튼이 꺼졌으면 입력창으로 초점을 보낸다', async () => {
  await reset()
  await tick()
  c.close()
  $('two').click()
  $('two').disabled = true
  c.close()
  assert.equal(active(), 'prompt')
})
