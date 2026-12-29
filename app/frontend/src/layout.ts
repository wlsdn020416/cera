import { savedPanels, savePanels } from './remember'
import { byId } from './ui'

// 위쪽 줄의 사이드바·작업 패널 버튼. 작업 패널은 보여 줄 실행이 있을 때만 쓸 수 있다.
export function panels() {
  const sideButton = byId<HTMLButtonElement>('toggle-side')
  const workButton = byId<HTMLButtonElement>('toggle-work')
  const badge = byId('work-count')
  const side = byId('side')
  const work = byId('work')
  const open = savedPanels()
  let hasRun = false

  function render() {
    side.hidden = !open.side
    sideButton.setAttribute('aria-expanded', String(open.side))
    workButton.hidden = !hasRun
    work.hidden = !hasRun || !open.work
    workButton.setAttribute('aria-expanded', String(!work.hidden))
  }

  function set(name: 'side' | 'work', value: boolean) {
    open[name] = value
    savePanels(open)
    render()
  }

  sideButton.onclick = () => set('side', !open.side)
  workButton.onclick = () => set('work', !open.work)
  render()

  return {
    run(exists: boolean, waiting: number) {
      hasRun = exists
      badge.hidden = !waiting
      badge.textContent = String(waiting)
      const label = waiting ? '작업 패널 · 확인 필요 ' + waiting : '작업 패널'
      workButton.title = label
      workButton.setAttribute('aria-label', label)
      render()
    },
    showSide() { if (!open.side) set('side', true) },
    /** 닫혀 있던 작업 패널을 열었으면 true */
    showWork() {
      if (!hasRun || open.work) return false
      set('work', true)
      return true
    },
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
