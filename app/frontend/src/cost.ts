import { Cost } from '../wailsjs/go/main/App'
import type { daemon, store } from '../wailsjs/go/models'
import { say, worded, type Messages, type Words } from './i18n'

// 설정의 작업·판단 토큰. 고른 실행의 데몬 측정(cost.get) 값을 그대로 보여 준다.
function compact(m: Messages, n: number) {
  if (n >= 1_000_000) return (n / 1_000_000).toFixed(1) + 'M'
  if (n >= 10_000) return Math.round(n / 1000) + 'k'
  return m.number(n)
}

let project = ''
let run = 0
let generation = 0
let timer = 0

function gauges() {
  const root = document.querySelector<HTMLElement>('.gauges')
  const [honey, wax] = root ? Array.from(root.querySelectorAll<HTMLElement>(':scope > div')) : []
  return { root, honey, wax }
}

function paint(el: HTMLElement | undefined, label: Words, tokens: number, share: number, detail: Words | string) {
  if (!el) return
  el.replaceChildren(worded('b', label), worded('span', m => `${compact(m, tokens)} tok · ${share.toFixed(1)}%`), worded('small', detail))
  el.style.setProperty('--fill', `${Math.max(0, Math.min(100, share))}%`)
}

function show(v?: daemon.CostView, failed = false) {
  const { root, honey, wax } = gauges()
  if (!root) return
  const note = document.getElementById('cost-run')!
  const c = v?.run && v.run.run_id ? v.run : undefined
  if (!c) {
    root.setAttribute('aria-disabled', 'true')
    say(note, m => failed ? m.cost.unread : m.cost.empty)
    paint(honey, m => m.cost.tasks, 0, 0, '')
    paint(wax, m => m.cost.judgment, 0, 0, '')
    return
  }
  root.removeAttribute('aria-disabled')
  const h = c.honey.total, w = c.wax.total, all = h + w
  const pct = (n: number) => (all ? (n * 100) / all : 0)
  const limits = v?.limits
  const id = c.run_id!
  say(note, m => m.cost.run(id) + (limits
    ? m.cost.limits(Math.round(limits.primary_window_min / 60), limits.primary_percent, limits.weekly_percent)
    : ''))
  const detail = (t: store.Tokens, kind: Words): Words => m =>
    [kind(m), m.cost.total(t.total), m.cost.inOut(t.input, t.output), m.cost.cache(t.cache_read, t.cache_write)].join('\n')
  paint(honey, m => m.cost.tasks, h, pct(h), detail(c.honey, m => m.cost.sessions(c.honey.calls)))
  paint(wax, m => m.cost.judgment, w, pct(w), detail(c.wax, m => m.cost.calls(c.wax.calls)))
}

async function refreshCost() {
  if (!project || !('go' in window)) return show()
  const request = ++generation
  try {
    const v = await Cost(project, run)
    if (request === generation) show(v)
  } catch (e) {
    if (request === generation) show(undefined, true)
  }
}

/** 선택한 프로젝트·실행이 바뀌면 부른다. */
export function useCost(nextProject: string, nextRun: number) {
  if (nextProject === project && nextRun === run) return
  project = nextProject
  run = nextRun
  void refreshCost()
}

/** 실시간 이벤트(cost, tasks)를 받으면 부른다. 몰려와도 한 번만 읽는다. */
export function costChanged() {
  window.clearTimeout(timer)
  timer = window.setTimeout(() => void refreshCost(), 400)
}
