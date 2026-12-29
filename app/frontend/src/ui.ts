export function byId<T extends HTMLElement = HTMLElement>(id: string) {
  return document.getElementById(id) as T
}

export function element<K extends keyof HTMLElementTagNameMap>(tag: K, text?: string, style?: string) {
  const node = document.createElement(tag)
  if (text) node.textContent = text
  if (style) node.className = style
  return node
}

/** 브랜치 이름이 든 버튼. 길면 이름만 …로 줄이고 뒤의 할 일(에 합치기)은 늘 보인다. 전체는 title에 있다. */
export function branchButton(button: HTMLButtonElement, label: string, branch: string) {
  if (button.title === label && button.textContent === label) return
  button.title = label
  if (branch && label.startsWith(branch)) button.replaceChildren(element('span', branch, 'branch-name'), element('span', label.slice(branch.length), 'branch-rest'))
  else button.textContent = label
}

/** 이미 제자리에 있는 것은 건드리지 않고 자식을 이 순서로 맞춘다(초점과 스크롤이 유지된다). */
export function arrange(parent: HTMLElement, nodes: HTMLElement[]) {
  const wanted = new Set<Element>(nodes)
  for (const child of Array.from(parent.children)) if (!wanted.has(child)) child.remove()
  nodes.forEach((node, i) => { if (parent.children[i] !== node) parent.insertBefore(node, parent.children[i] ?? null) })
}

const states =new Map(Object.entries({
  planned: '○ 계획', ready: '◇ 준비', dispatched: '↗ 배정', working: '◆ 작업 중',
  blocked: '! 막힘', reported: '▤ 보고', testing: '◷ 검사 중', tested: '✦ 리뷰 대기',
  waiting_user: '✓ 확인 대기', merging: '↳ 병합 중', merged: '✓ 병합 완료',
  conflict: '! 충돌', send_failed: '! 전송 실패', failed: '× 실패', interrupted: '⏸ 중단됨', timed_out: '! 시간 초과',
  test_failed: '× 검사 실패', review: '✦ 리뷰 중', changes_requested: '↺ 수정 요청',
}))

// 계획 상태인데 먼저 끝나야 할 작업이 있으면 무엇을 기다리는지 보여 준다(실행 중인데 왜 안 도는지 알 수 있게).
export function statusText(state: string, depends?: number[]) {
  if (state === 'planned' && depends?.length) return '⏳ ' + depends.map(d => '#' + d).join('·') + ' 끝나면 시작'
  return states.get(state) || '· ' + state
}

export function canDecide(state: string) {
  return state === 'waiting_user' || state === 'conflict'
}
