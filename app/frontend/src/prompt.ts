import { Answer, TerminalAnswer } from '../wailsjs/go/main/App'
import { errorText } from './bridge'
import { byId } from './ui'

export interface Recipient {
  project: string
  task?: number
  address?: string
  blocked: boolean
  session?: boolean // 앱에서 직접 띄운 터미널
  label: string
}

// 막힘 배너: 고른 작업자가 권한·신뢰·질문 창에서 기다리면 [예]/[아니오]로 답한다.
// 작업자에게 글로 말을 걸 때는 터미널 창을 열어서 한다.
export function answerBar() {
  const yes = byId<HTMLButtonElement>('yes')
  const no = byId<HTMLButtonElement>('no')
  const banner = byId('blocked')
  const feedback = byId('feedback')
  let target: Recipient | undefined
  let ready = false
  let sending = false

  function render() {
    banner.hidden = !target?.blocked || (!target.task && !target.address)
    byId('blocked-label').textContent = '⚠ ' + (target?.label || '작업자') + ' · 답을 기다립니다'
    yes.disabled = no.disabled = !ready || sending
  }

  function say(message: string, failed = false) {
    feedback.textContent = message
    feedback.classList.toggle('failed', failed)
  }

  async function answer(key: 'yes' | 'no') {
    const t = target
    if (!t?.blocked || (!t.task && !t.address) || yes.disabled) return
    sending = true
    say('응답 중…')
    render()
    try {
      if (t.task) await Answer(t.project, t.task, key, crypto.randomUUID())
      else await TerminalAnswer(t.address!, key)
      say(key === 'yes' ? '예를 보냈습니다.' : '아니오를 보냈습니다.')
    } catch (e) {
      say(errorText(e), true)
    } finally {
      sending = false
      render()
    }
  }
  yes.onclick = () => void answer('yes')
  no.onclick = () => void answer('no')

  return {
    select(next?: Recipient) {
      if (next?.project !== target?.project || next?.task !== target?.task || next?.address !== target?.address) say('')
      target = next
      render()
    },
    ready(value: boolean) {
      ready = value
      render()
    },
  }
}

// 아래 입력창: Enter로 대화에 보내고, [바로 계획]은 대화 없이 적은 글로 계획을 세운다.
// 글을 비우거나 돌려놓는 일은 보낸 쪽이 결과를 보고 set으로 한다.
export function composer(send: (text: string) => void, plan: (text: string) => void) {
  const input = byId<HTMLTextAreaElement>('prompt')
  const button = byId<HTMLButtonElement>('send')
  const direct = byId<HTMLButtonElement>('direct-plan')
  let composing = false
  let state = { project: false, ready: false, busy: false }

  function fit() {
    input.style.height = 'auto'
    input.style.height = input.scrollHeight + 2 + 'px'
  }
  function render() {
    const usable = state.project && state.ready && !!input.value.trim()
    input.disabled = !state.project
    button.disabled = !usable || state.busy
    direct.disabled = !usable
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
