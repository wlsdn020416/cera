import { lookup, say, worded, words, type Messages } from './i18n'

export function byId<T extends HTMLElement = HTMLElement>(id: string) {
  return document.getElementById(id) as T
}

export function element<K extends keyof HTMLElementTagNameMap>(tag: K, text?: string, style?: string) {
  const node = document.createElement(tag)
  if (text) node.textContent = text
  if (style) node.className = style
  return node
}

/** 브랜치 이름이 든 버튼. 길면 이름만 …로 줄이고 앞뒤의 할 일(에 합치기)은 늘 보인다. 전체는 title에 있다. */
export function branchButton(button: HTMLButtonElement, label: (m: Messages, branch: string) => string, branch: string) {
  const text = label(words(), branch)
  if (button.title === text && button.textContent === text) return
  say(button, m => label(m, branch), 'title')
  if (!branch) {
    say(button, m => label(m, ''))
    return
  }
  // 이름이 놓이는 자리는 언어마다 다르다.
  const part = (index: number) => worded('span', m => label(m, '\0').split('\0')[index], 'branch-rest')
  say(button, '')
  button.replaceChildren(part(0), element('span', branch, 'branch-name'), part(1))
}

/** 이미 제자리에 있는 것은 건드리지 않고 자식을 이 순서로 맞춘다(초점과 스크롤이 유지된다). */
export function arrange(parent: HTMLElement, nodes: HTMLElement[]) {
  const wanted = new Set<Element>(nodes)
  for (const child of Array.from(parent.children)) if (!wanted.has(child)) child.remove()
  nodes.forEach((node, i) => { if (parent.children[i] !== node) parent.insertBefore(node, parent.children[i] ?? null) })
}

// 계획 상태인데 먼저 끝나야 할 작업이 있으면 무엇을 기다리는지 보여 준다(실행 중인데 왜 안 도는지 알 수 있게).
export function statusText(state: string, depends?: number[]) {
  const { tasks } = words()
  if (state === 'planned' && depends?.length) return tasks.after(depends.map(d => '#' + d).join('·'))
  return lookup(tasks.states, state) || '· ' + state
}

export function canDecide(state: string) {
  return state === 'waiting_user' || state === 'conflict'
}
