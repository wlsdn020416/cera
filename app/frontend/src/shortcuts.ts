import { popupOpen } from './popup'
import { byId } from './ui'

// showWork는 닫혀 있던 작업 패널을 열었으면 true를 돌려준다.
export function shortcuts(select: (index: number) => boolean, next: () => boolean, showWork: () => boolean) {
  document.addEventListener('keydown', event => {
    if (event.ctrlKey || event.altKey || event.metaKey || event.shiftKey ||
        event.isComposing || event.keyCode === 229 || event.repeat || popupOpen()) return
    const target = event.target
    if (target instanceof HTMLElement &&
        (target.isContentEditable || target.matches('input, textarea, select') || target.closest('.menu'))) return

    const key = event.key.toLowerCase()
    if (/^[1-9]$/.test(key)) {
      if (!select(Number(key) - 1)) return
    } else if (key === ' ' || key === 'tab') {
      if (!next()) return
    } else if (key === 'i') {
      byId('prompt').focus()
    } else if (key === 'a' || key === 'r') {
      if (byId('decision').hidden || byId('actions').hidden) return
      // 보이지 않는 작업을 승인하지 않게, 패널이 닫혀 있었으면 먼저 열어 보여 주기만 한다.
      const opened = showWork()
      if (key === 'r') byId('reject').click()
      else if (!opened) byId('approve').click()
    } else if (key === 'y' || key === 'n') {
      if (byId('blocked').hidden) return
      byId(key === 'y' ? 'yes' : 'no').click()
    } else return
    event.preventDefault()
  })
}
