export function byId<T extends HTMLElement = HTMLElement>(id: string) {
  return document.getElementById(id) as T
}

export function element<K extends keyof HTMLElementTagNameMap>(tag: K, text?: string, style?: string) {
  const node = document.createElement(tag)
  if (text) node.textContent = text
  if (style) node.className = style
  return node
}

const states = new Map(Object.entries({
  planned: '○ 계획', ready: '◇ 준비', dispatched: '↗ 배정', working: '◆ 작업 중',
  blocked: '! 막힘', reported: '▤ 보고', testing: '◷ 검사 중', tested: '✦ 리뷰 대기',
  waiting_user: '✓ 확인 대기', merging: '↳ 병합 중', merged: '✓ 병합 완료',
  conflict: '! 충돌', send_failed: '! 전송 실패', failed: '× 실패', timed_out: '! 시간 초과',
  test_failed: '× 검사 실패', review: '✦ 리뷰 중', changes_requested: '↺ 수정 요청',
}))

export function statusText(state: string) {
  return states.get(state) || '· ' + state
}

export function canDecide(state: string) {
  return state === 'waiting_user' || state === 'conflict'
}
