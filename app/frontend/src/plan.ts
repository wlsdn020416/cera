import { EditPlan, Plan, PlanStage, Runs, StartPlannedRun } from '../wailsjs/go/main/App'
import { engine, type daemon } from '../wailsjs/go/models'
import { errorText } from './bridge'
import type { Done } from './chat'
import { planCard, type PlanCard } from './plancard'
import { popup } from './popup'
import { byId, element } from './ui'

const editable = (run: daemon.RunView) => run.state === 'draft' && run.tasks.every(t => t.state === 'planned')

// 정찰벌 창: 계획을 세우고, 초안을 고치고, 실행한다.
// 초안은 고칠 때마다 바로 저장한다. 저장은 한 번에 하나씩 보내고, 실행·닫기는 저장이 모두 끝난 뒤에 한다.
export function planner(
  useRun: (path: string, run: daemon.RunView) => void,
  edited: (path: string, run: daemon.RunView) => void,
  chosen: () => void,
) {
  const autos = new Map<string, boolean>() // 초안마다 고른 조건부 자동 병합. 대화의 카드에서 바로 실행할 때도 쓴다
  const dialog = byId<HTMLDialogElement>('planner')
  const goal = byId<HTMLTextAreaElement>('goal')
  const close = byId<HTMLButtonElement>('close')
  const submit = byId<HTMLButtonElement>('submit-plan')
  const flight = dialog.querySelector<HTMLElement>('.flight')!
  const progress = byId('progress')
  const error = byId('plan-error')
  const auto = byId<HTMLInputElement>('auto-merge')
  const policy = byId('plan-policy')
  const info = byId('policy-info')
  const proposal = byId('proposal')
  const list = element('ol')
  let project = ''
  let path = ''
  let stage = 0 // 큰 목표의 단계를 계획하는 중이면 그 ID
  let chat = '' // 목표를 다듬은 대화 ID(사용량을 실행에 붙인다)
  let draft: daemon.RunView | undefined
  let cards: PlanCard[] = []
  let busy = false
  let saving: Promise<boolean> | undefined
  // 단추를 누르는 순간 칸을 벗어나며 시작된 저장이 클릭 직전에 실패할 수 있다.
  // 그 실패를 보지 못한 채 누른 클릭으로 이전 계획을 실행하거나 창을 닫지 않게 한다.
  let failures = 0
  let seen = 0
  let done: Done | undefined // 글을 넘긴 쪽에 결과를 알린다
  const pop = popup(dialog, {
    busy: () => busy,
    escape: () => void leave(),
    // 어떻게 닫히든 고친 초안은 저장하고, 계획을 만들지 못한 글은 넘긴 쪽에 돌려준다.
    closed() {
      if (draft) void flush()
      settle(false)
    },
  })

  function settle(made: boolean) {
    const tell = done
    done = undefined
    tell?.(made, goal.value.trim())
  }

  function render() {
    close.disabled = busy
    goal.readOnly = busy || !!draft || !!stage
    submit.textContent = draft ? '이대로 실행' : '계획 세우기'
    submit.disabled = busy || !goal.value.trim() || !project || project !== path ||
      (!!draft && !['draft', 'queued', 'paused'].includes(draft.state))
    flight.hidden = !busy || !!draft
    const locked = busy || !draft || !editable(draft) || project !== path
    policy.hidden = !draft
    auto.disabled = locked
    if (draft && !editable(draft)) auto.checked = draft.auto_merge
    const candidates = draft?.tasks.filter(t => t.check?.trim() && t.scope?.length).length ?? 0
    info.textContent = auto.checked
      ? '후보 ' + candidates + '/' + cards.length + '개 · 범위 밖 변경과 리뷰 지적은 직접 확인합니다. 최종 병합은 별도입니다.'
      : '작업별 변경 내역을 직접 확인하고 승인합니다.'
    for (const card of cards) card.lock(locked)
  }

  function open(text = '', run?: daemon.RunView, from = '', of = 0) {
    if (!pop.open()) return false
    chat = from
    stage = of
    auto.checked = !!run && !!autos.get(project + '|' + run.id)
    draft = undefined
    cards = []
    path = project
    goal.value = text
    progress.textContent = error.textContent = ''
    proposal.replaceChildren()
    if (run) adopt(run, true)
    render()
    return true
  }

  // 저장된 계획을 화면에 옮긴다. force가 아니면 아직 저장하지 않은 칸은 그대로 둔다.
  function adopt(run: daemon.RunView, force = false) {
    if (!editable(run)) {
      // 확정된 실행에는 지시 본문이 실려 오지 않으므로 마지막으로 저장된 본문을 보여 준다.
      for (const t of run.tasks) t.spec ??= draft?.tasks.find(old => old.id === t.id)?.spec
      force = true
    }
    draft = run
    const known = cards
    cards = run.tasks.map(t => known.find(c => c.id === t.id) ?? planCard(t.id, {
      changed: () => void flush(),
      remove: () => void restructure({ op: 'remove', task: t.id }),
      merge: other => void restructure({ op: 'merge', task: t.id, other }),
    }))
    if (cards.length !== known.length || cards.some((c, i) => c !== known[i])) list.replaceChildren(...cards.map(c => c.node))
    for (const card of cards) card.update(run.tasks, force || !known.includes(card))
    if (!list.isConnected) proposal.replaceChildren(element('p', run.summary), list)
    progress.textContent = editable(run) ? '고치면 바로 저장됩니다. 확인한 뒤 실행하세요. 닫으면 초안으로 남습니다.'
      : '이미 확정된 계획이라 더 고칠 수 없습니다.'
    render()
  }

  // 실패한 뒤 데몬에 실제로 저장된 계획을 다시 읽는다. 못 읽으면 마지막으로 받은 계획을 쓴다.
  async function reload(run: daemon.RunView) {
    try {
      return (await Runs(path))?.find(r => r.id === run.id) ?? run
    } catch {
      return run
    }
  }

  async function send(edit: engine.PlanEdit, settle = () => {}, force = false) {
    const run = draft!
    error.textContent = ''
    progress.textContent = '저장하는 중…'
    try {
      const result = await EditPlan(path, run.id, edit)
      settle()
      adopt(result, force)
      progress.textContent = '저장했습니다. 확인한 뒤 실행하세요.'
      edited(path, result)
      return true
    } catch (e) {
      const latest = await reload(run)
      settle()
      adopt(latest)
      if (latest !== run) edited(path, latest)
      failures++
      error.textContent = '저장하지 못해 저장된 계획으로 되돌렸습니다 · ' + errorText(e)
      if (!pop.isOpen()) window.dispatchEvent(new CustomEvent('cera:notice', { detail: '계획 저장 실패 · ' + errorText(e) }))
      return false
    }
  }

  function track(work: () => Promise<boolean>) {
    return saving ??= work().finally(() => { saving = undefined })
  }

  // 저장하지 않은 칸을 모두 저장한다. 하나라도 실패하면 false.
  function flush() {
    return track(async () => {
      for (let card; (card = cards.find(c => c.dirty()));) {
        const { edit, settle } = card.edit()
        if (!await send(edit, settle)) return false
      }
      return true
    })
  }

  async function restructure(change: { op: 'remove' | 'merge', task: number, other?: number }) {
    if (busy) return
    busy = true
    render()
    try {
      if (await flush()) await track(() => send(engine.PlanEdit.createFrom(change), undefined, true))
    } finally {
      busy = false
      render()
    }
  }

  async function makePlan() {
    busy = true
    error.textContent = ''
    progress.textContent = '정찰벌이 계획을 세우고 있습니다. 수십 초 정도 걸릴 수 있습니다.'
    render()
    try {
      const run = stage ? await PlanStage(path, stage, crypto.randomUUID()) : await Plan(path, goal.value.trim(), crypto.randomUUID(), chat)
      adopt(run, true)
      settle(true)
      useRun(path, run)
    } catch (e) {
      progress.textContent = ''
      error.textContent = errorText(e)
    } finally {
      busy = false
      render()
    }
  }

  async function startRun() {
    busy = true
    error.textContent = ''
    render()
    try {
      if (!await flush()) return
      progress.textContent = '실행을 시작하는 중…'
      useRun(path, await StartPlannedRun(path, draft!.id, auto.checked))
      pop.close()
    } catch (e) {
      const latest = await reload(draft!)
      adopt(latest)
      edited(path, latest)
      error.textContent = errorText(e)
    } finally {
      busy = false
      render()
    }
  }

  async function leave() {
    if (busy) return
    busy = true
    render()
    const ok = await flush()
    busy = false
    render()
    if (ok) pop.close()
  }

  // 창을 열지 않고 카드에서 바로 실행한다. 닫으며 시작한 저장이 남아 있으면 끝난 뒤에 실행한다.
  async function launch(run: daemon.RunView) {
    if (busy) throw new Error('다른 처리가 끝난 뒤 다시 눌러 주세요.')
    const from = project
    busy = true
    render()
    try {
      if (draft && !await flush()) throw new Error('계획을 저장하지 못해 실행하지 않았습니다. 계획을 확인하고 다시 실행하세요.')
      useRun(from, await StartPlannedRun(from, run.id, !!autos.get(from + '|' + run.id)))
    } finally {
      busy = false
      render()
    }
  }

  // 마지막으로 누르기 시작한 뒤에 저장이 실패했으면 그 클릭은 무시하고 오류를 보게 한다.
  function missedFailure() {
    const missed = !!draft && seen !== failures
    seen = failures
    return missed
  }
  for (const button of [close, submit]) {
    button.addEventListener('pointerdown', () => { seen = failures })
    button.addEventListener('focus', () => { seen = failures })
  }

  auto.onchange = () => {
    if (draft) autos.set(path + '|' + draft.id, auto.checked)
    render()
    chosen()
  }
  goal.oninput = render
  close.onclick = () => { if (!missedFailure()) void leave() }
  submit.onclick = () => {
    if (submit.disabled || missedFailure()) return
    void (draft ? startRun() : makePlan())
  }

  return {
    project(value: string) {
      project = value
      render()
    },
    // 아래 입력창에서 맡긴 일: 정찰벌 창을 열고 바로 계획을 세운다.
    start(text: string, from = '', of = 0, tell?: Done) {
      if (!project || busy || saving || !open(text, undefined, from, of)) return false
      done = tell
      submit.click()
      return true
    },
    // 저장해 둔 초안을 다시 연다.
    edit(run: daemon.RunView) {
      if (!project || busy || saving || !editable(run)) return
      open(run.goal, run)
    },
    // 새로 읽은 실행 목록을 열려 있는 초안에 반영한다. 다른 곳에서 실행을 시작했으면 편집을 막는다.
    sync(from: string, runs: daemon.RunView[]) {
      if (!pop.isOpen() || !draft || busy || saving || from !== path) return
      const latest = runs.find(r => r.id === draft!.id)
      if (!latest || JSON.stringify(latest) === JSON.stringify(draft)) return
      const lost = !editable(latest) && cards.some(c => c.dirty())
      adopt(latest)
      if (lost) error.textContent = '계획이 이미 확정되어 저장하지 못한 편집을 되돌렸습니다.'
    },
    launch,
    auto: (run: number) => !!autos.get(project + '|' + run),
  }
}
