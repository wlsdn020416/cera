import { Answer, Send, TaskSend, TerminalAnswer } from '../wailsjs/go/main/App'
import { errorText } from './bridge'
import { byId } from './ui'

export interface Recipient {
  project: string
  task?: number
  address?: string
  blocked: boolean
  ended?: boolean
  session?: boolean // 앱에서 직접 띄운 터미널
  label: string
}

interface Draft {
  text: string
  sending: boolean
  message: string
  failed: boolean
  retries: Map<string, string>
}

const delivery = new Map([
  ['started', '✓ 도달 · 작업 시작'],
  ['pasted', '입력됨(시작 확인 안 됨)'],
  ['duplicate', '이미 보냄'],
  ['unknown', '전송 여부를 확인할 수 없습니다. 터미널을 확인하세요.'],
  ['blocked', '작업자가 답을 기다리고 있습니다. 먼저 응답해 주세요.'],
])

export function promptBox() {
  const input = document.querySelector<HTMLTextAreaElement>('#prompt')!
  const button = document.querySelector<HTMLButtonElement>('#send')!
  const yes = byId<HTMLButtonElement>('yes')
  const no = byId<HTMLButtonElement>('no')
  const feedback = document.querySelector<HTMLElement>('#feedback')!
  const drafts = new Map<string, Draft>()
  let target: Recipient | undefined
  let current: Draft | undefined
  let composing = false
  let ready = false

  function fit() {
    input.style.height = 'auto'
    input.style.height = input.scrollHeight + 2 + 'px'
  }

  function render() {
    input.disabled = !current
    input.readOnly = !!current?.sending
    button.disabled = !ready || !target?.address || !current || current.sending || !input.value.trim()
    byId('blocked').hidden = !target?.blocked || (!target.task && !target.address)
    yes.disabled = no.disabled = !ready || !current || current.sending
    feedback.textContent = current?.message || ''
    feedback.classList.toggle('failed', !!current?.failed)
  }

  function select(next?: Recipient) {
    target = next
    let draft: Draft | undefined
    if (next?.address || (next?.blocked && next.task)) {
      const id = JSON.stringify([next.project, next.task ?? next.address])
      draft = drafts.get(id) ?? {
        text: '', sending: false, message: '', failed: false, retries: new Map(),
      }
      drafts.set(id, draft)
    }
    if (draft !== current) {
      composing = false
      current = draft
      input.value = current?.text || ''
      fit()
    }
    input.placeholder = next?.ended ? '병합이 끝난 작업입니다.' : next && !next.address ? '터미널이 배정되면 보낼 수 있습니다.' :
      next?.session ? '이 터미널에 보낼 내용을 입력하세요' : '작업자에게 보낼 내용을 입력하세요'
    render()
  }

  async function answer(key: 'yes' | 'no') {
    const draft = current
    if (!draft || !target?.blocked || (!target.task && !target.address) || yes.disabled) return
    draft.sending = true
    draft.failed = false
    draft.message = '응답 중…'
    render()
    try {
      if (target.task) await Answer(target.project, target.task, key, crypto.randomUUID())
      else await TerminalAnswer(target.address!, key)
      draft.message = key === 'yes' ? '예를 보냈습니다.' : '아니오를 보냈습니다.'
    } catch (e) {
      draft.failed = true
      draft.message = errorText(e)
    } finally {
      draft.sending = false
      render()
    }
  }
  yes.onclick = () => void answer('yes')
  no.onclick = () => void answer('no')

  async function send() {
    const draft = current
    if (!draft || !target?.address || composing || button.disabled) return
    const text = input.value
    draft.sending = true
    draft.failed = false
    draft.message = '전송 중…'
    render()
    try {
      const key = draft.retries.get(text) ?? crypto.randomUUID()
      draft.retries.set(text, key)
      const result = target.task
        ? await TaskSend(target.project, target.task, text, key)
        : await Send(target.address, text, key)
      draft.retries.delete(text)
      draft.failed = result.delivered === 'blocked' || result.delivered === 'unknown'
      if (result.delivered !== 'blocked') draft.text = ''
      draft.message = delivery.get(result.delivered) || '전송 결과를 확인할 수 없습니다.'
    } catch (error) {
      const message = errorText(error)
      draft.failed = true
      if (/blocked|waiting for an answer|answer it in the terminal/i.test(message)) {
        draft.retries.delete(text)
        draft.message = delivery.get('blocked')!
      } else draft.message = `전송 실패 · ${message}`
    } finally {
      draft.sending = false
      if (draft === current) {
        input.value = draft.text
        fit()
        render()
      }
    }
  }

  input.addEventListener('input', () => {
    if (!current) return
    current.text = input.value
    fit()
    current.message = ''
    render()
  })
  input.addEventListener('compositionstart', () => { composing = true })
  input.addEventListener('compositionend', () => { composing = false })
  input.addEventListener('keydown', event => {
    if (event.key !== 'Enter' || event.shiftKey) return
    if (composing || event.isComposing || event.keyCode === 229) return
    event.preventDefault()
    if (!event.repeat) void send()
  })
  button.addEventListener('click', send)

  return {
    select,
    ready(value: boolean) {
      ready = value
      render()
    },
  }
}
