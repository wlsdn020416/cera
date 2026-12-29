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

// 아래 입력창: 정찰벌에게 맡길 일. Enter를 누르면 정찰벌 창이 열리며 바로 계획을 세운다.
export function goalBox(plan: (goal: string) => boolean, chat: (text: string) => boolean) {
  const input = byId<HTMLTextAreaElement>('prompt')
  const button = byId<HTMLButtonElement>('send')
  const talk = byId<HTMLButtonElement>('talk')
  let composing = false
  let ready = false
  let project = ''

  function fit() {
    input.style.height = 'auto'
    input.style.height = input.scrollHeight + 2 + 'px'
  }
  function render() {
    input.disabled = !project
    input.placeholder = project ? '정찰벌에게 맡길 일을 적으세요. Enter를 누르면 계획을 세웁니다.' : '먼저 폴더를 열어 프로젝트를 고르세요.'
    button.disabled = !ready || !project || !input.value.trim()
    talk.disabled = !ready || !project
  }
  function submit(send = plan) {
    if (composing) return
    if (send(input.value.trim())) {
      input.value = ''
      fit()
      render()
    }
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
  // 적던 글이 있으면 대화의 첫 말로 넘긴다.
  talk.onclick = () => submit(chat)

  return {
    project(value: string) { project = value; render() },
    ready(value: boolean) { ready = value; render() },
  }
}
