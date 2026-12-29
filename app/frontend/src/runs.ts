import { ArchivedRuns, ArchiveRuns, SwitchAgent, Retry, Runs, StartRun, StopRun } from '../wailsjs/go/main/App'
import { useCost } from './cost'
import type { daemon, store } from '../wailsjs/go/models'
import { questions } from './blocked'
import { branchPicks } from './branch'
import { errorText, sameProject } from './bridge'
import { cardViews } from './cards'
import { goalChat } from './chat'
import { folderOpener, projectRemover } from './folder'
import { goalsDialog } from './goals'
import { hive } from './hive'
import { homeButton } from './home'
import { say, words, type Words } from './i18n'
import { landDialog } from './land'
import { retryLanguage } from './language'
import { menu, panels } from './layout'
import { notify } from './notify'
import { planner } from './plan'
import { planJobs } from './planjobs'
import { saveChoice, savedChoice, type Choice } from './remember'
import { reviewDialog } from './review'
import { sessionNotices } from './session'
import { settingsDialog } from './settings'
import { shortcuts } from './shortcuts'
import { runList } from './side'
import { attention, beePlace, cards, isLive, landLabel, panelRun, runStatus, targetBranch, type Action, type Attention, type CardModel } from './state'
import { terminalBar } from './terminal'
import { branchButton, byId } from './ui'
import { updateDialog } from './update'
import { workerList, type Recipient } from './workers'

export function workspace() {
  const recipient = byId<HTMLSelectElement>('recipient')
  const start = byId<HTMLButtonElement>('start')
  const stop = byId<HTMLButtonElement>('stop')
  const land = byId<HTMLButtonElement>('land')
  const bar = byId<HTMLProgressElement>('run-bar')

  let project = ''
  let runs: daemon.RunView[] = []
  let run: daemon.RunView | undefined // 사이드바에서 고른 실행
  let picked: number | undefined // 이번에 사람이 직접 고른 실행
  let task: store.TaskRow | undefined // 터미널 목록에서 고른 작업
  let other: string | undefined
  let targets: Recipient[] = []
  let online = false
  let busy = false
  let generation = 0
  let failure: Words | '' = ''
  let pendingFocus: string | undefined // 새로 띄웠거나 다시 나타날 터미널: 목록에 나타나면 고른다
  let restored = false // 이 프로젝트의 지난 선택을 되살렸는지
  let waiting: Attention[] = []
  const handled = new Map<string, Set<string>>() // 프로젝트마다 이번에 버튼이 있었던 카드. 처리가 끝나도 결과를 남긴다
  const watched = new Map<string, number>() // 프로젝트마다 사람이 고른 실행. 프로젝트를 바꿨다 돌아와도 남는다
  const fresh = new Map<string, Set<string>>() // 프로젝트마다 이번에 세운 계획의 카드

  const openLand = landDialog(refresh)
  const layout = panels(() => { nextAttention() })
  menu(byId<HTMLButtonElement>('project-menu'), byId('project-menu-list'))
  const terminal = terminalBar()
  const asks = questions()
  const workers = workerList(() => {
    recipients()
    asked()
  })
  const canvas = hive(t => { reviewTask(t) })
  const branches = branchPicks(() => {
    lay()
    plan.redraw()
  })
  const plan = planner(useRun, updateRun, lay, branches)
  const settings = settingsDialog()
  const jobs = planJobs(planned, path => {
    if (path !== project) return
    lay()
    milestones.lock()
  })
  const planning = () => jobs.planning(project)
  const milestones = goalsDialog({
    planning,
    stage(goal, stage, title) {
      if (!jobs.start(project, { goal: title, stage, back: () => milestones.open(goal) })) return false
      layout.home() // 대화를 가린 패널을 닫아 카드를 보인다
      return true
    },
  }, id => {
    const found = runs.find(r => r.id === id)
    if (!found) return
    pendingFocus = undefined
    pick(found.id)
    show(found, true)
    remember()
    if (isLive(found)) layout.showWork()
    else layout.showSide()
  })
  const chat = goalChat({ planning, start: order => jobs.start(project, order) }, milestones.design, () => {
    // 새 대화: 처리가 끝난 카드를 치운다. 아직 할 일이 있는 카드와 이번에 세운 계획은 남는다.
    const drafts = runs.filter(r => r.state === 'draft').map(r => 'run' + r.id)
    handled.set(project, new Set(drafts.filter(key => fresh.get(project)?.has(key))))
    leavePast()
    lay()
  })
  const views = cardViews(act, branches)
  const review = reviewDialog(asks, (path, updated) => {
    if (path !== project) return
    adoptTask(updated)
    void refresh()
  }, () => { nextAttention() })
  homeButton(() => {
    layout.home()
    leavePast()
    lay()
    chat.home()
  })
  updateDialog()
  sessionNotices()
  folderOpener()
  projectRemover()

  // 사이드바에서 실행을 고른다.
  const list = runList(next => {
    if (busy) return
    pendingFocus = undefined
    pick(next.id)
    show(next, true)
    remember()
    chat.reveal('run' + next.id)
  }, t => { reviewTask(t) }, async (ids, archived) => {
    const path = project
    await ArchiveRuns(path, ids, archived)
    if (path !== project) return
    if (archived && run && ids.includes(run.id)) pick()
    await Promise.all([refresh(), readArchived()])
  })

  function pick(id?: number) {
    picked = id
    if (id === undefined) watched.delete(project)
    else watched.set(project, id)
  }

  // 지난 실행을 보던 것을 그만두고 진행 중인 실행으로 돌아간다.
  function leavePast() {
    pick()
    if (busy || !run || isLive(run) || run.state === 'draft') return
    show(panelRun(runs), true)
    remember()
  }

  async function readArchived() {
    const path = project
    try {
      const old = path ? await ArchivedRuns(path) : []
      if (path === project) list.archived(old ?? [])
    } catch { /* 치운 목록을 못 읽어도 나머지는 그대로 쓴다 */ }
  }

  // 결정 직후 받은 작업을 목록을 다시 읽기 전에 먼저 보인다.
  function adoptTask(updated?: store.TaskRow) {
    const owner = updated && runs.find(r => r.id === updated.run_id)
    if (!updated || !owner) return
    owner.tasks = owner.tasks.map(t => t.id === updated.id && !(t.updated_ms > updated.updated_ms) ? updated : t)
    if (task?.id === updated.id) task = owner.tasks.find(t => t.id === updated.id)
    render()
  }

  // 카드 버튼. 실패하면 던진 오류를 카드가 보여 준다.
  function act(card: CardModel, action: Action): Promise<void> | void {
    if (action === 'detail') {
      plan.edit(card.run)
      readBranches()
    } else if (action === 'review') reviewTask(card.task!)
    else if (action === 'land') void openLand(project, card.run)
    else return send(card, action)
  }

  // 터미널에서 브랜치를 바꿨을 수 있으므로 초안의 브랜치 목록을 다시 읽는다. 고른 값은 그대로다.
  function readBranches() {
    branches.expire(project)
    lay()
  }
  window.addEventListener('focus', readBranches)

  async function send(card: CardModel, action: Action) {
    const path = project
    if (action === 'run') {
      try {
        await plan.launch(card.run)
      } catch (e) {
        void refresh() // 초안으로 남은 계획과 지금 브랜치 목록을 다시 보인다
        throw e
      }
    } else if (action === 'start') useRun(path, await StartRun(path, card.run.id))
    else if (action === 'retry' || action === 'switch') {
      const t = card.task!
      const updated = action === 'switch'
        ? await SwitchAgent(path, t.id, t.attempt, t.agent === 'claude' ? 'codex' : 'claude')
        : await Retry(path, t.id, crypto.randomUUID())
      if (path === project) adoptTask(updated)
      void refresh()
    } else if (action === 'resume-all') {
      const failed: string[] = []
      for (const t of card.run.tasks.filter(t => t.state === 'interrupted')) {
        try {
          await Retry(path, t.id, crypto.randomUUID())
        } catch (e) {
          failed.push('#' + t.id + ' ' + errorText(e))
        }
      }
      void refresh()
      if (failed.length) throw new Error(failed.join('\n'))
    }
  }

  function reviewTask(t: store.TaskRow) {
    const owner = runs.find(r => r.tasks.some(x => x.id === t.id))
    if (!owner) return false
    review.open(project, owner, t)
    review.sync(project, runs, others())
    return true
  }

  const others = () => waiting.filter(a => a.task && a.task.id !== review.current()).length

  // 확인 필요: 지금 보던 작업 다음 것을 연다. 실행에 속하지 않은 터미널의 질문이면 대화의 그 카드로 간다.
  function nextAttention() {
    const now = review.current()
    const list = now === undefined ? waiting : waiting.filter(a => a.task)
    const next = list[(list.findIndex(a => a.task?.id === now && now !== undefined) + 1) % list.length]
    if (!next) return false
    if (next.task) return reviewTask(next.task)
    layout.reveal()
    asks.focus(next.question!)
    return true
  }

  // 대화의 카드와 "확인 필요" 수를 지금 상태에 맞춘다.
  function lay() {
    waiting = attention(runs, asks.live())
    const shown = handled.get(project) ?? new Set<string>()
    handled.set(project, shown)
    // 이미 끝난 실행은 직접 고른 때만 보인다. 앱을 켤 때 저절로 골라진 것이면 빈 대화를 보인다.
    const selected = run && (run.state === 'draft' || picked === run.id) ? run.id : undefined
    const models = cards(runs, selected, shown, plan.auto, new Set(asks.live().flatMap(q => q.task ?? [])))
    for (const m of models) if (m.actions.length) shown.add(m.key)
    if (online) for (const m of models) if (m.kind === 'run' && m.run.state === 'draft') branches.ensure(project, m.run.id)
    chat.place(() => [...views.render(models, project), ...asks.cards(project), ...jobs.cards(project)])
    const target = panelRun(runs, run)
    const needs = new Map<number, number>()
    for (const a of waiting) if (a.run) needs.set(a.run.id, (needs.get(a.run.id) ?? 0) + 1)
    list.render(runs, run?.id, target?.id, needs)
    layout.update(target && {
      agents: target.tasks.filter(t => beePlace(t) === 'fly').map(t => t.agent),
      merged: target.tasks.filter(t => t.state === 'merged').length, total: target.tasks.length,
    }, waiting.length)
    review.sync(project, runs, others())
  }

  function asked() {
    asks.sync(project, workers.blocked(project))
    lay()
  }

  function controls() {
    const target = panelRun(runs, run)
    const state = target?.state || ''
    const tasks = target?.tasks ?? []
    const merged = tasks.filter(t => t.state === 'merged').length
    const base = target ? targetBranch(target) : ''
    start.hidden = !['queued', 'paused'].includes(state)
    start.disabled = !online || busy
    stop.hidden = state !== 'running'
    stop.disabled = !online || busy
    land.hidden = state !== 'done'
    land.disabled = !online || busy
    branchButton(land, landLabel, base)
    const place = byId('run-target')
    place.hidden = !base
    say(place, m => m.branch.target(base))
    say(place, m => m.branch.target(base), 'title')
    say(byId('run-state'), target ? () => '#' + target.id + ' ' + runStatus(target) : '')
    say(byId('run-progress'), m => m.runs.mergedOf(merged, tasks.length) + (target?.auto_merge ? ' · ' + m.runs.auto : ''))
    bar.max = tasks.length || 1
    bar.value = merged
    plan.project(online ? project : '')
    jobs.ready(online)
    chat.project(project)
    chat.ready(online)
    views.ready(online)
    asks.ready(online)
    // 연결을 확인하기 전에는 프로젝트가 없는지 알 수 없다.
    const none = online && !project
    byId('no-project').hidden = !none
    byId('chat').hidden = none
    milestones.project(project, online)
    settings(project)
    say(byId('run-error'), failure)
  }

  // OS 알림(켜져 있고 창을 안 보고 있을 때). 확인할 것은 처음 본 것도 알리고, 완료·실패는 바뀔 때만 알린다.
  const seen = new Map<string, string>()
  function announce(latest: daemon.RunView[]) {
    const text = words().notify
    for (const r of latest) {
      const rk = project + '|run|' + r.id
      const before = seen.get(rk)
      if (before !== undefined && before !== r.state && r.state === 'done') {
        const branch = targetBranch(r)
        notify('done:' + rk, text.done(r.id), branch ? text.canMergeInto(branch) : text.canMerge)
      }
      seen.set(rk, r.state)
      const active = r.state === 'running' || r.state === 'paused'
      const stopped: string[] = []
      for (const t of r.tasks ?? []) {
        const tk = project + '|task|' + t.id + '|' + t.attempt
        const was = seen.get(tk)
        if (was !== undefined && was !== t.state && t.state === 'failed') {
          notify('failed:' + tk, text.failed(t.id), t.title + (t.note ? ' · ' + t.note : ''))
        }
        if (active && was !== t.state && t.state === 'usage_limit') {
          notify('limit:' + tk, t.agent + ' · ' + words().tasks.states.usage_limit, t.title + ' · ' + words().preserved)
        }
        if (active && was !== t.state && t.state === 'waiting_user') {
          notify('approval:' + tk, text.needsYou, '#' + t.id + ' ' + t.title + ' · ' + [t.agent, t.check?.trim() ? text.checkPassed : text.noCheck, t.note || text.checkYourself].join(' · '))
        }
        if (active && was !== t.state && t.state === 'interrupted') stopped.push(tk)
        seen.set(tk, t.state)
      }
      if (stopped.length) notify('resume:' + stopped[0], text.interrupted, text.canContinue(stopped.length))
    }
  }

  function recipients() {
    const tasks = run?.tasks ?? []
    const known = new Set<string>()
    // 병합된 작업의 작업자 터미널은 엔진이 정리했으므로 터미널 목록에서 뺀다.
    targets = []
    tasks.forEach((t, i) => {
      if (t.terminal) known.add(t.terminal)
      if (t.state === 'merged') return
      // 읽을 때마다 지금 언어로 만든다.
      targets.push({ project, task: t.id, address: t.terminal, get label() { return words().plan.task(i + 1) + ' · ' + t.agent + ' · ' + t.title } })
    })
    const merged = !other && task?.state === 'merged'
    targets.push(...workers.others(project, known))
    if (pendingFocus && targets.some(t => t.address === pendingFocus)) {
      other = pendingFocus
      task = undefined
      pendingFocus = undefined
      saveChoice(project, { run: run?.id, address: other })
    }
    if (other && !targets.some(t => t.address === other)) {
      // 데몬이나 hc가 재시작하면 목록이 잠시 빈다. 같은 터미널이 돌아오면 다시 고른다.
      pendingFocus ??= other
      other = undefined
    }
    const index = other ? targets.findIndex(t => t.address === other) : targets.findIndex(t => t.task !== undefined && t.task === task?.id)
    const target: Recipient | undefined = targets[index]
    recipient.replaceChildren(...targets.map((t, i) => say(new Option('', String(i)), () => t.label)))
    if (!target) recipient.add(say(new Option('', ''), m => m.page.pickWorker), 0)
    recipient.value = target ? String(index) : ''
    const label = () => target?.label ?? ''
    say(recipient, label, 'title')
    recipient.disabled = !targets.length
    terminal.select(target?.address, label, merged ? m => m.runs.terminalClosed : '', target?.session)
  }

  function render() {
    recipients() // 기다리던 터미널이 나타나면 task가 바뀌므로 먼저 한다
    canvas.render(panelRun(runs, run)?.tasks ?? [])
    controls()
    lay()
  }

  // 사람이 고른 것만 기억한다.
  function remember() {
    restored = true
    pendingFocus = undefined
    if (project) saveChoice(project, { run: run?.id, task: task?.id, address: other })
  }

  function show(next?: daemon.RunView, reset = false, choice?: Choice) {
    if (reset || next?.id !== run?.id) {
      task = next?.tasks.find(t => t.id === choice?.task)
      other = undefined
    }
    run = next
    if (!other) task = run?.tasks.find(t => t.id === task?.id) ?? run?.tasks[0]
    useCost(project, run?.id ?? 0)
    render()
  }

  async function refresh() {
    if (!project || !online) return
    const request = ++generation
    try {
      const latest = await Runs(project)
      if (request !== generation) return
      announce(latest ?? [])
      runs = latest ?? []
      failure = ''
      if (!restored) {
        restored = true
        const saved = savedChoice(project)
        pendingFocus ??= saved.address
        show(runs.find(r => r.id === saved.run) ?? runs[0], true, saved)
      } else show(runs.find(r => r.id === run?.id) ?? runs[0])
      plan.sync(project, runs)
      milestones.refresh()
    } catch (e) {
      if (request !== generation) return
      failure = m => m.runs.unread(errorText(e))
      controls()
    }
  }

  // 계획이 만들어졌다: 세우는 중이던 카드 자리에 계획 카드를 놓는다. 그 프로젝트를 보고 있지 않으면 돌아왔을 때 보인다.
  // 사람이 고른 실행이나 터미널을 보고 있으면 선택은 그대로 둔다.
  function planned(path: string, result: daemon.RunView, card: string, focused: boolean) {
    const key = 'run' + result.id
    for (const keys of [handled, fresh]) keys.set(path, (keys.get(path) ?? new Set()).add(key))
    chat.swap(path, card, key)
    if (path !== project) return
    generation++
    failure = ''
    runs = [result, ...runs.filter(r => r.id !== result.id)].sort((a, b) => b.id - a.id)
    // 지난 선택을 아직 되살리지 않았으면 다시 읽을 때 되살린다.
    if (!restored || other || (run && run.id === watched.get(project))) render()
    else {
      show(result, true)
      remember()
    }
    if (focused) document.querySelector<HTMLElement>('[data-card="' + key + '"]')?.focus({ preventScroll: true })
    void refresh()
  }

  // 막 시작한 실행을 고르고 작업 패널을 연다.
  function useRun(path: string, result: daemon.RunView) {
    if (project !== path) return
    generation++
    failure = ''
    runs = [result, ...runs.filter(r => r.id !== result.id)].sort((a, b) => b.id - a.id)
    if (result.state === 'running') layout.showWork()
    show(result, true)
    remember()
    void refresh()
  }

  // 계획 창에서 고친 초안을 반영한다. 고른 실행과 작업은 그대로 둔다.
  function updateRun(path: string, result: daemon.RunView) {
    if (project !== path) return
    generation++ // 저장하기 전에 읽기 시작한 목록이 새 계획을 덮지 않게 한다
    runs = runs.map(r => r.id === result.id ? result : r)
    show(run?.id === result.id ? result : run)
    void refresh()
  }

  // 작업 패널의 시작·멈춤
  async function execute(action: typeof StartRun) {
    const target = panelRun(runs, run)
    if (!target || busy || !online) return
    const path = project
    busy = true
    failure = ''
    controls()
    try {
      const result = await action(path, target.id)
      if (path !== project) return
      generation++
      runs = runs.map(r => r.id === target.id ? result : r)
      show(run?.id === target.id ? result : run)
      void refresh()
    } catch (e) {
      if (path === project) failure = () => errorText(e)
      // 고른 브랜치가 없어져 초안으로 돌아가면 작업 패널이 사라지고 목록을 다시 읽으므로 이유를 따로 남긴다.
      if (target.state === 'queued') window.dispatchEvent(new CustomEvent('cera:notice', { detail: { text: errorText(e), ms: 20000 } }))
    } finally {
      busy = false
      controls()
    }
  }

  start.onclick = () => void execute(StartRun)
  stop.onclick = () => void execute(StopRun)
  land.onclick = () => {
    const target = panelRun(runs, run)
    if (target) void openLand(project, target)
  }
  recipient.onchange = () => {
    if (!recipient.value) return
    const target = targets[Number(recipient.value)]
    const owner = target.task && sameProject(target.project, project) ? runs.find(r => r.tasks.some(t => t.id === target.task)) : undefined
    if (owner) {
      other = undefined
      run = owner
      task = owner.tasks.find(t => t.id === target.task)
      watched.set(project, owner.id)
      remember()
      show(owner)
      return
    }
    other = target.address
    task = undefined
    remember()
    render()
  }

  shortcuts(index => {
    const t = panelRun(runs, run)?.tasks[index]
    return !!t && reviewTask(t)
  }, nextAttention)
  show()
  return {
    update: workers.update, remove: workers.remove, tasks: refresh,
    replace(next: daemon.Worker[], path: string) {
      workers.replace(next)
      if (path !== project) {
        project = path
        branches.expire(path)
        restored = false
        picked = undefined
        pendingFocus = undefined
        generation++
        runs = []
        list.archived([])
        failure = ''
        asks.sync(project, workers.blocked(project))
        show(undefined, true)
      } else {
        recipients()
        asked()
      }
    },
    ready(value: boolean) {
      online = value
      review.ready(value)
      controls()
      if (value) {
        retryLanguage()
        branches.expire(project)
        void refresh()
        void readArchived()
      }
      else generation++
    },
  }
}
