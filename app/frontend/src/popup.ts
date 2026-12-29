// 팝업 공통 동작. 팝업은 한 번에 하나만 뜬다.
// - open: 사람이 연 팝업. 떠 있는 팝업이 있으면 그것과 바꾼다. 처리 중인 팝업은 바꾸지 않고 false를 돌려준다.
// - offer: 앱이 스스로 띄우는 팝업. 떠 있는 팝업을 밀어내지 않는다. 자리가 나면 onIdle로 다시 시도한다.
// - 처리 중(busy)이 아니면 Esc로 닫히고, 닫으면 처음 누른 버튼으로 초점이 돌아간다.
// 바뀌거나 닫힐 때 closed가 바로 불린다. 저장하지 않은 입력은 여기서 저장하거나 그대로 들고 있어야 한다.

export interface PopupOptions {
  /** 처리 중이면 Esc로 닫거나 다른 팝업으로 바꾸지 못한다. */
  busy?: () => boolean
  /** Esc를 눌렀을 때 할 일. 없으면 바로 닫는다. */
  escape?: () => void
  /** 닫히거나 다른 팝업으로 바뀐 직후 한 번 부른다. */
  closed?: () => void
}

export interface Popup {
  open(from?: HTMLElement): boolean
  offer(focus?: HTMLElement): boolean
  close(): void
  isOpen(): boolean
}

interface Entry { dialog: HTMLDialogElement, options: PopupOptions, opener?: HTMLElement }

let current: Entry | undefined
let pressed: HTMLElement | undefined
const idle = new Set<(closed: HTMLDialogElement) => void>()

// macOS WebKit은 버튼을 눌러도 초점을 주지 않으므로 누른 버튼을 직접 기억한다.
document.addEventListener('click', event => {
  const button = (event.target as Element | null)?.closest?.<HTMLElement>('button')
  if (!button) return
  pressed = button
  window.setTimeout(() => { if (pressed === button) pressed = undefined })
}, true)

export const popupOpen = () => !!current

/** 팝업이 닫혀 자리가 났을 때 부른다. 닫힌 팝업을 넘겨준다. */
export function onIdle(callback: (closed: HTMLDialogElement) => void) {
  idle.add(callback)
}

// 누른 버튼이 사라졌거나 꺼졌으면 입력창으로 보낸다. 누른 버튼 없이 저절로 뜬 팝업이면 초점을 옮기지 않는다.
function focusBack(opener?: HTMLElement) {
  if (!opener || opener === document.body) return
  const usable = opener.isConnected && !opener.closest('[hidden]') && !opener.matches(':disabled')
  if (usable) opener.focus()
  else document.getElementById('prompt')?.focus()
}

function finish(entry: Entry) {
  if (current !== entry) return
  current = undefined
  if (entry.dialog.open) entry.dialog.close()
  entry.options.closed?.()
}

function leave(entry: Entry) {
  if (current !== entry) return
  finish(entry)
  focusBack(entry.opener)
  window.setTimeout(() => {
    for (const callback of idle) if (!current) callback(entry.dialog)
  })
}

/** 떠 있는 팝업을 Esc처럼 닫고 초점을 입력창으로 보낸다. 처리 중이라 닫을 수 없으면 false. */
export function dismissPopup() {
  if (!current) return true
  if (current.options.busy?.()) return false
  current.opener = document.getElementById('prompt') ?? undefined
  if (current.options.escape) current.options.escape()
  else leave(current)
  return true
}

export function popup(dialog: HTMLDialogElement, options: PopupOptions = {}): Popup {
  const entry: Entry = { dialog, options }

  function show(from?: HTMLElement) {
    entry.opener = from
    current = entry
    dialog.showModal()
  }

  dialog.addEventListener('cancel', event => {
    if (event.target !== dialog) return
    event.preventDefault()
    if (options.busy?.()) return
    if (options.escape) options.escape()
    else leave(entry)
  })
  // Esc 연타처럼 브라우저가 강제로 닫은 경우. 다시 열린 뒤 늦게 온 이벤트는 무시한다.
  dialog.addEventListener('close', () => { if (!dialog.open) leave(entry) })

  return {
    open(from) {
      if (current === entry || current?.options.busy?.()) return false
      const previous = current
      // 팝업 안에서 다른 팝업을 열었으면 맨 처음 누른 버튼으로 돌아가게 한다.
      const opener = previous ? previous.opener : from ?? pressed ?? document.activeElement as HTMLElement
      if (previous) finish(previous)
      show(opener)
      return true
    },
    offer(focus) {
      if (current) return false
      const active = document.activeElement as HTMLElement | null
      show(active ?? undefined)
      // 글을 쓰던 중에 떴으면 치던 Enter가 승인 같은 버튼을 누르지 않게 한다.
      if (active?.matches('input, textarea')) {
        dialog.tabIndex = -1
        dialog.focus()
      } else focus?.focus()
      return true
    },
    close: () => leave(entry),
    isOpen: () => current === entry,
  }
}
