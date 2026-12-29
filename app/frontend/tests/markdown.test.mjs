import assert from 'node:assert/strict'
import test from 'node:test'
import { JSDOM } from 'jsdom'
import { chatAnswer } from '../src/chatAnswer.ts'

const { window } = new JSDOM()
globalThis.document = window.document

test('답변의 제목, 목록, 강조, 코드 블록과 표를 렌더링한다', () => {
  const row = chatAnswer([
    '## 목표', '', '- **기능**', '', '~~~js', 'a < b', '~~~', '',
    '| 항목 | 값 |', '| --- | --- |', '| 수량 | 3 |',
  ].join('\n'), assert.fail)
  assert.equal(row.querySelector('h2').textContent, '목표')
  assert.equal(row.querySelector('ul li strong').textContent, '기능')
  assert.equal(row.querySelector('pre code').textContent, 'a < b\n')
  assert.equal(row.querySelector('table tbody td:last-child').textContent, '3')
})

test('HTML과 이미지 대체 텍스트는 실행되지 않고 원격 이미지도 만들지 않는다', () => {
  const row = chatAnswer([
    '<script>alert(1)</script><img src=x onerror=alert(1)>',
    '<a href="https://example.org">HTML</a>',
    '![<svg onload=alert(1)>](https://example.org/image.png)',
    '![그림][img]', '', '[img]: https://example.org/photo.jpg',
  ].join('\n'), assert.fail)
  assert.equal(row.querySelector('script,img,svg,a,[src],[onerror],[onload]'), null)
  assert.ok(row.textContent.includes('<script>'))
  assert.ok(row.textContent.includes('<svg'))
  assert.ok(row.textContent.includes('그림'))
})

test('http/https 이외의 링크와 상대 경로를 차단한다', () => {
  for (const href of ['JaVaScRiPt:alert(1)', 'javascript&#58;alert(1)', 'data:text/html,x',
    'data:image/png;base64,AAAA', 'file:///tmp/x', 'mailto:a@b.com', '//example.org', '/path', '#id']) {
    const row = chatAnswer('[링크](' + href + ')', assert.fail)
    assert.equal(row.querySelector('a,[href],[role=link]'), null, href)
  }
})

test('일반 클릭, 가운데 클릭과 Enter는 기본 동작을 막고 외부에서만 연다', () => {
  const opened = []
  const row = chatAnswer('[**문서**](https://example.org/a?x=1&y=2) <http://example.org/>', url => opened.push(url))
  assert.equal(row.querySelector('[href]'), null)
  const [first, second] = row.querySelectorAll('[role=link]')
  const opts = { bubbles: true, cancelable: true }
  for (const [type, button] of [['click', 0], ['auxclick', 1], ['auxclick', 2]]) {
    const event = new window.MouseEvent(type, { ...opts, button })
    first.querySelector('strong').dispatchEvent(event)
    assert.ok(event.defaultPrevented)
  }
  const enter = new window.KeyboardEvent('keydown', { ...opts, key: 'Enter' })
  second.dispatchEvent(enter)
  assert.ok(enter.defaultPrevented)
  const url = 'https://example.org/a?x=1&y=2'
  assert.deepEqual(opened, [url, url, 'http://example.org/'])
})
