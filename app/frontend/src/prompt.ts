import { Send } from '../wailsjs/go/main/App'
import type { daemon } from '../wailsjs/go/models'
import { errorText } from './bridge'

interface Draft {
  text: string
  sending: boolean
  message: string
  failed: boolean
  retries: Map<string, string>
}

const delivery = new Map([
  ['started', '작업 시작'],
  ['pasted', '입력됨(시작 확인 안 됨)'],
  ['duplicate', '이미 보냄'],
])

export function promptBox() {
  const input = document.querySelector<HTMLTextAreaElement>('#prompt')!
  const button = document.querySelector<HTMLButtonElement>('#send')!
  const recipient = document.querySelector<HTMLElement>('#recipient')!
  const feedback = document.querySelector<HTMLElement>('#feedback')!
  const drafts = new Map<string, Draft>()
  let address: string | undefined
  let current: Draft | undefined
  let composing = false
  let ready = false

  function render() {
    input.disabled = !current
    input.readOnly = !!current?.sending
    button.disabled = !ready || !current || current.sending || !input.value.trim()
    feedback.textContent = current?.message || ''
    feedback.classList.toggle('failed', !!current?.failed)
  }

  function select(worker?: daemon.Worker) {
    recipient.textContent = worker ? `→ ${worker.address} ${worker.name || ''}` : ''
    if (worker?.address === address) return
    address = worker?.address
    current = undefined
    composing = false
    if (address) {
      current = drafts.get(address) ?? {
        text: '', sending: false, message: '', failed: false, retries: new Map(),
      }
      drafts.set(address, current)
    }
    input.value = current?.text || ''
    render()
  }

  async function send() {
    const draft = current
    if (!draft || !address || composing || button.disabled) return
    const text = input.value
    draft.sending = true
    draft.failed = false
    draft.message = '전송 중…'
    render()
    try {
      const key = draft.retries.get(text) ?? crypto.randomUUID()
      draft.retries.set(text, key)
      const result = await Send(address, text, key)
      draft.retries.delete(text)
      draft.text = ''
      draft.message = delivery.get(result.delivered) || '전송 결과를 확인할 수 없습니다.'
    } catch (error) {
      const message = errorText(error)
      draft.failed = true
      draft.message = /blocked|waiting for an answer|answer it in the terminal/i.test(message)
        ? '작업자가 응답을 기다립니다. 터미널에서 먼저 답해 주세요.'
        : `전송 실패 · ${message}`
    } finally {
      draft.sending = false
      if (draft === current) {
        input.value = draft.text
        render()
      }
    }
  }

  input.addEventListener('input', () => {
    if (!current) return
    current.text = input.value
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
