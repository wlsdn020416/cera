import { savedPanels, savePanels } from './remember'
import { bee } from './sprites'
import { byId } from './ui'

export interface Progress { agents: string[], merged: number, total: number }

// 사이드바·작업 패널과 진행 줄. 작업 패널은 보여 줄 실행이 있을 때만 쓸 수 있고, 닫으면 진행 줄이 대신 보인다.
// "확인 필요"는 패널, 진행 줄, 위쪽 줄 가운데 지금 보이는 한 곳에 늘 보인다.
export function panels(review: () => void) {
  const sideButton = byId<HTMLButtonElement>('toggle-side')
  const workButton = byId<HTMLButtonElement>('toggle-work')
  const side = byId('side')
  const work = byId('work')
  const rail = byId('rail')
  const railOpen = byId<HTMLButtonElement>('rail-open')
  const needs = { work: byId('focus-waiting'), rail: byId('rail-need'), hud: byId('need') }
  const open = savedPanels()
  let progress: Progress | undefined
  let waiting = 0
  let flying = ''

  function render() {
    side.hidden = !open.side
    sideButton.setAttribute('aria-expanded', String(open.side))
    workButton.hidden = !progress
    work.hidden = !progress || !open.work
    workButton.setAttribute('aria-expanded', String(!work.hidden))
    rail.hidden = !progress || open.work
    const place = !work.hidden ? 'work' : !rail.hidden ? 'rail' : 'hud'
    for (const [name, button] of Object.entries(needs)) {
      button.hidden = !waiting || name !== place
      button.textContent = '확인 필요 ' + waiting
    }
  }

  function set(name: 'side' | 'work', value: boolean) {
    open[name] = value
    savePanels(open)
    render()
  }

  sideButton.onclick = () => set('side', !open.side)
  workButton.onclick = () => set('work', !open.work)
  byId('close-work').onclick = () => { set('work', false); railOpen.focus() }
  railOpen.onclick = () => { set('work', true); byId('close-work').focus() }
  for (const button of Object.values(needs)) button.onclick = review
  render()

  return {
    update(next: Progress | undefined, needed: number) {
      progress = next
      waiting = needed
      if (next) {
        const key = next.agents.join()
        if (key !== flying) byId('rail-bees').replaceChildren(...next.agents.slice(0, 4).map(agent => bee(agent)))
        flying = key
        byId('rail-text').textContent = (next.agents.length ? '일하는 꿀벌 ' + next.agents.length : '일하는 꿀벌 없음') + ' · 합침 ' + next.merged + '/' + next.total
      }
      render()
    },
    showSide() { if (!open.side) set('side', true) },
    showWork() { if (!open.work) set('work', true) },
  }
}

// 버튼 아래로 펼치는 작은 메뉴.
export function menu(button: HTMLButtonElement, list: HTMLElement) {
  function toggle(open: boolean) {
    list.hidden = !open
    button.setAttribute('aria-expanded', String(open))
    if (open) list.querySelector<HTMLButtonElement>('button:enabled')?.focus()
  }
  button.onclick = () => toggle(list.hidden)
  list.addEventListener('click', event => {
    if ((event.target as Element).closest('button')) toggle(false)
  })
  const outside = (target: EventTarget | null) => target instanceof Node && !list.contains(target) && !button.contains(target)
  document.addEventListener('pointerdown', event => { if (outside(event.target)) toggle(false) })
  list.addEventListener('focusout', event => { if (outside(event.relatedTarget)) toggle(false) })
  list.addEventListener('keydown', event => {
    if (event.key !== 'Escape') return
    event.preventDefault()
    toggle(false)
    button.focus()
  })
}
