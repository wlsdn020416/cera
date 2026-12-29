import { say } from './i18n'
import { popupOpen } from './popup'
import { savedPanels, savePanels } from './remember'
import { bee } from './sprites'
import { byId } from './ui'

export interface Progress { agents: string[], merged: number, total: number }

// 사이드바·작업 패널과 진행 줄. 작업 패널은 보여 줄 실행이 있을 때만 쓸 수 있고, 닫으면 진행 줄이 대신 보인다.
// "확인 필요"는 패널, 진행 줄, 위쪽 줄 가운데 가려지지 않은 한 곳에 늘 보인다.
// 좁은 창에서는 둘 다 본문 위에 겹치므로 한 번에 하나만 연다.
export function panels(review: () => void) {
  const narrow = window.matchMedia('(max-width: 760px)') // style.css의 겹침 조건과 같다
  const overlaid = window.matchMedia('(max-width: 1000px)')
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
  let front: 'side' | 'work' = 'work' // 둘 다 열어 둔 채 창을 좁히면 마지막에 연 것만 보인다

  function render() {
    workButton.hidden = !progress
    const both = open.side && open.work && !!progress && narrow.matches
    side.hidden = !open.side || (both && front === 'work')
    work.hidden = !progress || !open.work || (both && front === 'side')
    sideButton.setAttribute('aria-expanded', String(!side.hidden))
    workButton.setAttribute('aria-expanded', String(!work.hidden))
    rail.hidden = !progress || !work.hidden
    // 좁은 창의 사이드바는 진행 줄을 덮으므로 위쪽 줄에 보인다.
    const place = !work.hidden ? 'work' : !rail.hidden && (side.hidden || !narrow.matches) ? 'rail' : 'hud'
    for (const [name, button] of Object.entries(needs)) {
      button.hidden = !waiting || name !== place
      say(button, m => m.needsYou(waiting))
    }
  }

  function set(name: 'side' | 'work', value: boolean) {
    open[name] = value
    if (value) front = name
    // 좁은 창에서 하나를 열거나 닫으면 가려져 있던 다른 쪽이 튀어나오지 않게 함께 닫는다.
    if (narrow.matches) open[name === 'side' ? 'work' : 'side'] = false
    savePanels(open)
    render()
  }

  // 좁은 창에서 겹쳐 연 패널은 Esc나 본문 빈 곳을 눌러 닫는다.
  function dismiss() {
    const name = !narrow.matches ? undefined : !side.hidden ? 'side' : !work.hidden ? 'work' : undefined
    if (!name) return false
    set(name, false)
    return true
  }
  document.addEventListener('keydown', event => {
    if (event.key !== 'Escape' || event.defaultPrevented || event.isComposing || event.keyCode === 229 || popupOpen()) return
    const button = side.hidden ? workButton : sideButton
    if (!dismiss()) return
    event.preventDefault()
    button.focus()
  })
  byId('center').addEventListener('click', event => {
    if (!(event.target as Element).closest('button, a, input, textarea, label, .card')) dismiss()
  })
  narrow.addEventListener('change', render)

  sideButton.onclick = () => set('side', side.hidden)
  workButton.onclick = () => set('work', work.hidden)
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
        say(byId('rail-text'), m => m.runs.progress(next.agents.length, next.merged, next.total))
      }
      render()
    },
    /** 좁은 창에서 대화를 가린 패널을 닫는다. */
    reveal: dismiss,
    /** 대화를 가린 패널을 모두 닫는다. 중간 폭에서는 둘 다 열렸을 때만 사이드바가 대화를 덮는다. */
    home() {
      if (!dismiss() && overlaid.matches && !side.hidden && !work.hidden) set('side', false)
    },
    showSide() { if (side.hidden) set('side', true) },
    showWork() { if (work.hidden) set('work', true) },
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
