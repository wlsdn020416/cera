import { byId } from './ui'

export function shortcuts(select: (index: number) => boolean, next: () => boolean) {
  document.addEventListener('keydown', event => {
    if (event.ctrlKey || event.altKey || event.metaKey || event.shiftKey ||
        event.isComposing || event.keyCode === 229 || event.repeat || byId<HTMLDialogElement>('planner').open) return
    const target = event.target
    if (target instanceof HTMLElement &&
        (target.isContentEditable || target.matches('input, textarea, select'))) return

    const key = event.key.toLowerCase()
    if (/^[1-9]$/.test(key)) {
      if (!select(Number(key) - 1)) return
    } else if (key === ' ' || key === 'tab') {
      if (!next()) return
    } else if (key === 'i') {
      byId('prompt').focus()
    } else if (key === 'a' || key === 'r') {
      if (byId('decision').hidden || byId('actions').hidden) return
      byId(key === 'a' ? 'approve' : 'reject').click()
    } else if (key === 'y' || key === 'n') {
      if (byId('blocked').hidden) return
      byId(key === 'y' ? 'yes' : 'no').click()
    } else return
    event.preventDefault()
  })
}
