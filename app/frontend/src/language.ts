import { Language as savedChoice, SetLanguage } from '../wailsjs/go/main/App'
import { setLanguage, type Language } from './i18n'
import { rememberedLanguage, rememberLanguage } from './remember'

// 화면 언어. 고른 값(choice)은 데몬 쪽에 저장하고, 시스템 언어는 여기서 판단해 실제로 쓸 언어와 함께 알린다.

export type Choice = 'system' | Language

const known = (value: unknown): Choice => value === 'ko' || value === 'en' ? value : 'system'
const system = (): Language => window.navigator.language.toLowerCase().startsWith('ko') ? 'ko' : 'en'
const resolve = (choice: Choice): Language => choice === 'system' ? system() : choice

let choice: Choice = 'system' // 화면에 쓰는 값
let saved: Choice = 'system' // 마지막으로 저장된 값
let read = false // 저장된 값을 읽었거나 새로 저장했는지
let picks = 0
let saving: Promise<unknown> = Promise.resolve()

export const languageChoice = () => choice

// 글의 길이가 바뀌어도 읽던 줄이 움직이지 않게 한다. 돌려준 함수를 바꾼 뒤에 부른다.
// 초점이 안에 있으면 초점을, 맨 아래를 보고 있었으면 아래쪽을, 아니면 화면에 걸친 첫 줄을 기준으로 맞춘다.
function holdScroll() {
  const settle: (() => void)[] = []
  for (const box of Array.from(document.querySelectorAll<HTMLElement>('body *'))) {
    if (!box.scrollTop || box.matches('textarea')) continue
    const view = box.getBoundingClientRect()
    const seen = (node: Element) => {
      const { top, bottom } = node.getBoundingClientRect()
      return bottom > view.top && top < view.bottom
    }
    const focused = document.activeElement
    const below = box.scrollHeight - box.scrollTop
    const line = focused && focused !== box && box.contains(focused) && seen(focused) ? focused
      : below - box.clientHeight < 2 ? undefined
        : Array.from(box.querySelectorAll('*')).find(node => !node.childElementCount && seen(node))
    const top = line?.getBoundingClientRect().top
    settle.push(() => {
      if (line) box.scrollTop += line.getBoundingClientRect().top - top!
      else box.scrollTop = box.scrollHeight - below
    })
  }
  return () => settle.forEach(run => run())
}

function show(next: Choice) {
  choice = next
  const settle = holdScroll()
  setLanguage(resolve(next))
  settle()
}

async function readSaved() {
  const before = picks
  const value = known(await savedChoice())
  if (before !== picks) return // 읽는 사이 새로 골랐다
  read = true
  saved = value
  rememberLanguage(value)
  show(value)
  // 시스템 언어는 앱을 켤 때마다 달라질 수 있으므로 다시 알린다. 기다리지 않고, 실패해도 화면은 그대로 쓴다.
  if (value === 'system') saving = SetLanguage(value, resolve(value)).catch(() => {})
}

/**
 * 앱을 켤 때 저장된 언어를 정한다. 화면은 이 뒤에 보인다.
 * 읽지 못하거나 늦으면 지난번에 쓴 언어로 먼저 보이고, 늦게라도 읽으면 그 언어로 바꾼다.
 */
export async function startLanguage(wait = 2000) {
  show(known(rememberedLanguage()))
  if (!('go' in window)) return
  await new Promise<void>(done => {
    const timer = window.setTimeout(done, wait)
    readSaved().catch(() => { /* 연결되면 다시 읽는다 */ }).finally(() => { window.clearTimeout(timer); done() })
  })
}

/** 앱을 켤 때 읽지 못했으면 데몬에 연결된 뒤 다시 읽는다. */
export function retryLanguage() {
  if (!read) void readSaved().catch(() => { /* 다음 연결 때 다시 읽는다 */ })
}

/** 고른 언어를 바로 보이고 저장한다. 실패하면 저장된 값으로 돌리고 이유를 던진다. */
export async function chooseLanguage(next: Choice) {
  const mine = ++picks
  show(next)
  const work = saving.then(async () => {
    if (mine !== picks) return // 기다리는 사이 다시 골랐다
    await SetLanguage(next, resolve(next))
    saved = next
    read = true
    rememberLanguage(next)
  })
  saving = work.catch(() => {})
  try {
    await work
  } catch (e) {
    if (mine !== picks) return // 그 뒤에 고른 값의 결과를 보인다
    show(saved)
    throw e
  }
}
