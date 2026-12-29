import { Cost } from '../wailsjs/go/main/App'
import type { daemon, store } from '../wailsjs/go/models'

// 설정의 꿀통(작업자 토큰)·밀랍통(판단 호출 토큰). 고른 실행의 데몬 측정(cost.get) 값을 그대로 보여 준다.
const fmt = new Intl.NumberFormat('ko-KR')

function compact(n: number) {
  if (n >= 1_000_000) return (n / 1_000_000).toFixed(1) + 'M'
  if (n >= 10_000) return Math.round(n / 1000) + 'k'
  return fmt.format(n)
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

function paint(el: HTMLElement | undefined, label: string, tokens: number, share: number, detail: string) {
  if (!el) return
  const b = document.createElement('b')
  b.textContent = label
  const value = document.createElement('span')
  value.textContent = `${compact(tokens)} tok · ${share.toFixed(1)}%`
  const more = document.createElement('small')
  more.textContent = detail
  el.replaceChildren(b, value, more)
  el.style.setProperty('--fill', `${Math.max(0, Math.min(100, share))}%`)
}

function show(v?: daemon.CostView, error?: string) {
  const { root, honey, wax } = gauges()
  if (!root) return
  const note = document.getElementById('cost-run')!
  const c = v?.run && v.run.run_id ? v.run : undefined
  if (!c) {
    root.setAttribute('aria-disabled', 'true')
    note.textContent = error || '측정된 실행이 없습니다'
    paint(honey, '꿀통 · 작업', 0, 0, '')
    paint(wax, '밀랍통 · 조율', 0, 0, '')
    return
  }
  root.removeAttribute('aria-disabled')
  const h = c.honey.total, w = c.wax.total, all = h + w
  const pct = (n: number) => (all ? (n * 100) / all : 0)
  note.textContent = `실행 #${c.run_id}` + (v?.limits
    ? ` · Codex 한도: ${Math.round(v.limits.primary_window_min / 60)}시간 ${v.limits.primary_percent}%, 주간 ${v.limits.weekly_percent}%`
    : '')
  const detail = (t: store.Tokens, kind: string) =>
    `${kind}\n전체 ${fmt.format(t.total)} 토큰\n캐시 아닌 입력 ${fmt.format(t.input)}, 출력 ${fmt.format(t.output)}\n` +
    `캐시 읽기 ${fmt.format(t.cache_read)}, 캐시 쓰기 ${fmt.format(t.cache_write)}`
  paint(honey, '꿀통 · 작업', h, pct(h), detail(c.honey, `작업자 세션 ${c.honey.calls}개`))
  paint(wax, '밀랍통 · 조율', w, pct(w), detail(c.wax, `판단 호출 ${c.wax.calls}번`))
}

async function refreshCost() {
  if (!project || !('go' in window)) return show()
  const request = ++generation
  try {
    const v = await Cost(project, run)
    if (request === generation) show(v)
  } catch (e) {
    if (request === generation) show(undefined, '측정값을 읽지 못함')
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
