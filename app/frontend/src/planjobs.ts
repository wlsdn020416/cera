import { Plan, PlanStage } from '../wailsjs/go/main/App'
import type { daemon } from '../wailsjs/go/models'
import { errorText } from './bridge'
import type { Placed } from './cards'
import { say, worded, type Words } from './i18n'
import { bee } from './sprites'
import { element } from './ui'

/** 계획으로 넘긴 글. 시작할 때의 프로젝트와 대화에 묶여 있고, 넘긴 뒤에는 바뀌지 않는다. */
export interface Order {
  goal: string
  /** 목표를 다듬은 대화 ID(사용량을 실행에 붙인다) */
  chat?: string
  /** 큰 목표의 단계를 계획하면 그 ID */
  stage?: number
  /** 계획이 만들어졌을 때 넘긴 쪽에 알린다. */
  made?(): void
  /** [목표 고치기]: 넘긴 글을 원래 자리로 돌려준다. 돌려주지 못했으면 false. */
  back(): boolean
}

interface Job { placed: Placed, busy: boolean, draw(): void }

// 세우는 중이거나 실패한 계획의 카드. 프로젝트마다 한 번에 하나만 세우고, 카드는 시작한 프로젝트에 남는다.
// 성공하면 카드를 없애고 planned로 실행을 넘긴다. focused는 초점이 그 카드에 있었는지다.
export function planJobs(
  planned: (path: string, run: daemon.RunView, card: string, focused: boolean) => void,
  changed: (path: string) => void, // 그 프로젝트를 보고 있으면 cards로 다시 놓는다
) {
  const jobs = new Map<string, Job[]>()
  let ready = false

  const of = (path: string) => jobs.get(path) ?? []
  const planning = (path: string) => of(path).some(j => j.busy)
  const drop = (path: string, job: Job) => jobs.set(path, of(path).filter(j => j !== job))

  function create(path: string, order: Order): Job & { run(): Promise<void> } {
    const id = 'plan-' + crypto.randomUUID()
    // 다시 시도해도 같은 키를 쓴다. 응답만 놓친 계획이면 데몬이 이미 만든 것을 돌려준다.
    const key = crypto.randomUUID()
    const node = element('section', undefined, 'card')
    node.tabIndex = -1
    node.dataset.card = id
    const title = element('h3')
    const goal = element('p', order.goal.replace(/\s+/g, ' '), 'card-status')
    goal.title = order.goal
    const flying = element('span', undefined, 'plan-bee')
    flying.append(bee('scout'))
    const alert = element('p', undefined, 'card-error')
    alert.setAttribute('role', 'alert')
    const actions = element('div', undefined, 'card-actions')
    const fix = worded('button', m => m.plan.editGoal)
    const retry = worded('button', m => m.retry, 'cyan')
    actions.append(fix, retry)
    node.append(title, goal, flying, alert, actions)
    const job = { placed: { id, node, live: true }, busy: false, draw, run }
    let error: Words | '' = ''

    function draw() {
      const active = node.contains(document.activeElement)
      node.dataset.state = job.busy ? 'planning' : 'failed'
      say(title, job.busy ? m => m.plan.planning : m => m.plan.failed)
      flying.hidden = !job.busy
      say(alert, error)
      actions.hidden = job.busy
      const waiting = planning(path)
      retry.disabled = !ready || waiting
      say(retry, waiting ? m => m.goals.planning : '', 'title')
      fix.disabled = !ready && !!order.stage // 큰 목표 팝업은 연결돼 있어야 열린다
      // 누른 버튼이 꺼지거나 사라져도 초점이 카드에 남게 한다.
      const now = document.activeElement
      if (active && (!node.contains(now) || now?.matches(':disabled') || now?.closest('[hidden]'))) node.focus()
    }

    async function run() {
      if (!ready || planning(path)) return
      job.busy = true
      error = ''
      changed(path)
      let made: daemon.RunView
      try {
        made = order.stage ? await PlanStage(path, order.stage, key) : await Plan(path, order.goal, key, order.chat ?? '')
      } catch (e) {
        job.busy = false
        error = () => errorText(e)
        changed(path)
        return
      }
      job.busy = false
      const focused = node.contains(document.activeElement)
      drop(path, job)
      order.made?.()
      planned(path, made, id, focused)
      changed(path) // 다른 실패 카드의 [다시 시도]와 시작 버튼을 다시 켠다
    }

    retry.onclick = () => void run()
    fix.onclick = () => {
      if (job.busy || !order.back()) return
      drop(path, job)
      changed(path)
    }
    return job
  }

  return {
    planning,
    /** 카드를 놓고 계획을 세운다. 이미 세우는 중이거나 연결이 끊겼으면 false. */
    start(path: string, order: Order) {
      if (!path || !ready || planning(path)) return false
      const job = create(path, order)
      jobs.set(path, [...of(path), job])
      void job.run()
      job.placed.node.scrollIntoView({ block: 'nearest' })
      return true
    },
    /** 대화에 놓을 카드. 지금 상태로 다시 그려 돌려준다. */
    cards: (path: string): Placed[] => of(path).map(j => { j.draw(); return j.placed }),
    ready(value: boolean) {
      if (ready === value) return
      ready = value
      for (const list of jobs.values()) list.forEach(j => j.draw())
    },
  }
}
