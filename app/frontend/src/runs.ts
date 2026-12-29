import { Retry, Runs, StartRun, StopRun, StopSession } from '../wailsjs/go/main/App'
import { useCost } from './cost'
import type { daemon, store } from '../wailsjs/go/models'
import { questions } from './blocked'
import { errorText, sameProject } from './bridge'
import { cardViews } from './cards'
import { goalChat } from './chat'
import { folderOpener, projectRemover } from './folder'
import { goalsDialog } from './goals'
import { hive } from './hive'
import { landDialog } from './land'
import { menu, panels } from './layout'
import { notify } from './notify'
import { planner } from './plan'
import { saveChoice, savedChoice, type Choice } from './remember'
import { reviewDialog } from './review'
import { sessionNotices } from './session'
import { settingsDialog } from './settings'
import { shortcuts } from './shortcuts'
import { attention, beePlace, cards, isLive, panelRun, type Action, type Attention, type CardModel } from './state'
import { terminalBar } from './terminal'
import { byId, element, statusText } from './ui'
import { workerList, type Recipient } from './workers'

const runStates = new Map(Object.entries({
  draft: '초안', queued: '대기', paused: '멈춤', running: '실행 중', done: '완료', cancelled: '취소',
}))

export function workspace() {
  const dropdown = byId<HTMLSelectElement>('runs')
  const recipient = byId<HTMLSelectElement>('recipient')
  const start = byId<HTMLButtonElement>('start')
  const stop = byId<HTMLButtonElement>('stop')
  const land = byId<HTMLButtonElement>('land')
  const bar = byId<HTMLProgressElement>('run-bar')
  const past = byId('past-tasks')
  const closeSession = byId<HTMLButtonElement>('close-session')

  let project = ''
  let runs: daemon.RunView[] = []
  let run: daemon.RunView | undefined // 사이드바에서 고른 실행
  let picked: number | undefined // 이번에 사람이 직접 고른 실행
  let task: store.TaskRow | undefined // 터미널 목록에서 고른 작업
  let other: string | undefined
  let targets: Recipient[] = []
  let last: Recipient | undefined
  let online = false
  let busy = false
  let generation = 0
  let failure = ''
  let pendingFocus: string | undefined // 새로 띄웠거나 다시 나타날 터미널: 목록에 나타나면 고른다
  let restored = false // 이 프로젝트의 지난 선택을 되살렸는지
  let waiting: Attention[] = []
  const handled = new Map<string, Set<string>>() // 프로젝트마다 이번에 버튼이 있었던 카드. 처리가 끝나도 결과를 남긴다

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
  const plan = planner(useRun, updateRun, lay)
  const settings = settingsDialog()
  const milestones = goalsDialog((stage, title) => plan.start(title, '', stage), id => {
    const found = runs.find(r => r.id === id)
    if (!found) return
    pendingFocus = undefined
    picked = found.id
    show(found, true)
    remember()
    if (isLive(found)) layout.showWork()
    else layout.showSide()
  })
  const chat = goalChat((text, id, done) => plan.start(text, id, 0, done), milestones.design)
  const views = cardViews(act)
  const review = reviewDialog(asks, (path, updated) => {
    if (path !== project) return
    adoptTask(updated)
    void refresh()
  }, () => { nextAttention() })
  sessionNotices()
  folderOpener()
  projectRemover()

  closeSession.onclick = async () => {
    const t = last
    if (!t?.session || !t.address) return
    closeSession.disabled = true
    window.dispatchEvent(new CustomEvent('cera:session-closing', { detail: t.address }))
    try {
      await StopSession(t.address)
    } catch (e) {
      window.dispatchEvent(new CustomEvent('cera:notice', { detail: '터미널 닫기 실패 · ' + errorText(e) }))
    } finally {
      closeSession.disabled = false
    }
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
    if (action === 'detail') plan.edit(card.run)
    else if (action === 'review') reviewTask(card.task!)
    else if (action === 'land') void openLand(project, card.run.id)
    else return send(card, action)
  }

  async function send(card: CardModel, action: Action) {
    const path = project
    if (action === 'run') await plan.launch(card.run)
    else if (action === 'start') useRun(path, await StartRun(path, card.run.id))
    else if (action === 'retry') {
      const updated = await Retry(path, card.task!.id, crypto.randomUUID())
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
    chat.place([...views.render(models), ...asks.cards(project)])
    const target = panelRun(runs, run)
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
    const base = target?.base_branch || 'main'
    start.hidden = !['queued', 'paused'].includes(state)
    start.disabled = !online || busy
    stop.hidden = state !== 'running'
    stop.disabled = !online || busy
    land.hidden = state !== 'done'
    land.disabled = !online || busy
    land.textContent = base + '에 합치기'
    byId('run-state').textContent = target ? '#' + target.id + ' ' + (runStates.get(state) || state) : ''
    byId('run-progress').textContent = '합침 ' + merged + '/' + tasks.length + (target?.auto_merge ? ' · 조건부 자동' : '')
    bar.max = tasks.length || 1
    bar.value = merged
    dropdown.disabled = !runs.length || busy
    plan.project(online ? project : '')
    chat.project(project)
    chat.ready(online)
    views.ready(online)
    asks.ready(online)
    // 연결을 확인하기 전에는 프로젝트가 없는지 알 수 없다.
    const none = online && !project
    byId('no-project').hidden = !none
    byId('chat').hidden = none
    milestones.project(online ? project : '')
    if (online) settings(project)
    byId('run-error').textContent = failure
  }

  // OS 알림(켜져 있고 창을 안 보고 있을 때). 확인할 것은 처음 본 것도 알리고, 완료·실패는 바뀔 때만 알린다.
  const seen = new Map<string, string>()
  function announce(latest: daemon.RunView[]) {
    for (const r of latest) {
      const rk = project + '|run|' + r.id
      const before = seen.get(rk)
      if (before !== undefined && before !== r.state && r.state === 'done') {
        notify('done:' + rk, '실행 #' + r.id + ' 완료', '모든 작업이 병합됐습니다. ' + (r.base_branch || 'main') + '에 합칠 수 있습니다.')
      }
      seen.set(rk, r.state)
      const active = r.state === 'running' || r.state === 'paused'
      const stopped: string[] = []
      for (const t of r.tasks ?? []) {
        const tk = project + '|task|' + t.id + '|' + t.attempt
        const was = seen.get(tk)
        if (was !== undefined && was !== t.state && t.state === 'failed') {
          notify('failed:' + tk, '작업 #' + t.id + ' 실패', t.title + (t.note ? ' · ' + t.note : ''))
        }
        if (active && was !== t.state && t.state === 'waiting_user') {
          notify('approval:' + tk, '확인이 필요합니다', '#' + t.id + ' ' + t.title + ' · ' + [t.agent, t.check?.trim() ? '검사 통과' : '검사 없음', t.note || '직접 확인'].join(' · '))
        }
        if (active && was !== t.state && t.state === 'interrupted') stopped.push(tk)
        seen.set(tk, t.state)
      }
      if (stopped.length) notify('resume:' + stopped[0], '중단된 작업이 있습니다', stopped.length + '개를 이어서 할 수 있습니다.')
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
      targets.push({ project, task: t.id, address: t.terminal, label: '일벌 ' + (i + 1) + ' · ' + t.agent + ' · ' + t.title })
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
    recipient.replaceChildren(...targets.map((t, i) => new Option(t.label, String(i))))
    if (!target) recipient.add(new Option('작업자 선택', ''), 0)
    recipient.value = target ? String(index) : ''
    recipient.title = target?.label || ''
    recipient.disabled = !targets.length
    terminal.select(target?.address, target?.label, merged ? '병합이 끝나 작업자 터미널을 정리했습니다. 작업 기록은 검토 팝업의 기록 탭에 있습니다.' : undefined)
    closeSession.hidden = !target?.session
    last = target
  }

  // 작업 패널에 없는 실행(초안, 지난 실행)을 골랐으면 그 작업을 사이드바에서 열어 볼 수 있게 한다.
  function pastTasks(target?: daemon.RunView) {
    const list = run && run.id !== target?.id ? run.tasks : []
    past.hidden = !list.length
    past.replaceChildren(...list.map(t => {
      const row = element('button', t.title)
      row.title = t.title
      row.append(element('span', statusText(t.state, t.depends_on), 'badge'))
      row.dataset.state = t.state
      row.onclick = () => { reviewTask(t) }
      return row
    }))
  }

  function render() {
    recipients() // 기다리던 터미널이 나타나면 task가 바뀌므로 먼저 한다
    const target = panelRun(runs, run)
    canvas.render(target?.tasks ?? [])
    pastTasks(target)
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
    dropdown.replaceChildren(...runs.map(r => new Option('#' + r.id + ' · ' + r.goal, String(r.id))))
    if (!run) dropdown.add(new Option('최근 실행 없음', ''))
    dropdown.value = run ? String(run.id) : ''
    dropdown.title = run?.goal || ''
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
      failure = '실행 조회 실패 · ' + errorText(e)
      controls()
    }
  }

  // 새 계획이나 막 시작한 실행을 고른다. 시작했으면 작업 패널을 연다.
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

  // 정찰벌 창에서 고친 초안을 반영한다. 고른 실행과 작업은 그대로 둔다.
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
      if (path === project) failure = errorText(e)
    } finally {
      busy = false
      controls()
    }
  }

  start.onclick = () => void execute(StartRun)
  stop.onclick = () => void execute(StopRun)
  land.onclick = () => {
    const target = panelRun(runs, run)
    if (target) void openLand(project, target.id)
  }
  dropdown.onchange = () => {
    pendingFocus = undefined
    picked = Number(dropdown.value)
    show(runs.find(r => r.id === picked), true)
    remember()
  }
  recipient.onchange = () => {
    if (!recipient.value) return
    const target = targets[Number(recipient.value)]
    const owner = target.task && sameProject(target.project, project) ? runs.find(r => r.tasks.some(t => t.id === target.task)) : undefined
    if (owner) {
      other = undefined
      run = owner
      task = owner.tasks.find(t => t.id === target.task)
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
        restored = false
        picked = undefined
        pendingFocus = undefined
        generation++
        runs = []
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
      if (value) void refresh()
      else generation++
    },
  }
}
