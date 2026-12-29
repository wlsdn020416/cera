import { planningNote } from './planjobs'
import { byId } from './ui'

// 아래 입력창: Enter로 대화에 보내고, [바로 계획]은 대화 없이 적은 글로 계획을 세운다.
// 글을 비우거나 돌려놓는 일은 보낸 쪽이 결과를 보고 set으로 한다.
export function composer(send: (text: string) => void, plan: (text: string) => void) {
  const input = byId<HTMLTextAreaElement>('prompt')
  const button = byId<HTMLButtonElement>('send')
  const direct = byId<HTMLButtonElement>('direct-plan')
  let composing = false
  const hint = direct.title
  let state = { project: false, ready: false, busy: false, planning: false }

  function fit() {
    input.style.height = 'auto'
    input.style.height = input.scrollHeight + 2 + 'px'
  }
  function render() {
    const usable = state.project && state.ready && !!input.value.trim()
    input.disabled = !state.project
    button.disabled = !usable || state.busy
    direct.disabled = !usable || state.planning
    direct.title = state.planning ? planningNote : hint
  }
  function submit(action = send) {
    if (!composing) action(input.value.trim())
  }
  input.addEventListener('input', () => { fit(); render() })
  input.addEventListener('compositionstart', () => { composing = true })
  input.addEventListener('compositionend', () => { composing = false })
  input.addEventListener('keydown', event => {
    if (event.key !== 'Enter' || event.shiftKey) return
    if (composing || event.isComposing || event.keyCode === 229) return
    event.preventDefault()
    if (!event.repeat && !button.disabled) submit()
  })
  button.onclick = () => submit()
  direct.onclick = () => submit(plan)

  return {
    state(next: typeof state) { state = next; render() },
    text: () => input.value,
    set(text: string) { input.value = text; fit(); render() },
    focus() { input.focus() },
  }
}
