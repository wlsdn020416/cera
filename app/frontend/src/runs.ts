import { Runs, StartRun, StopRun, StopSession } from '../wailsjs/go/main/App'
import { useCost } from './cost'
import type { daemon, store } from '../wailsjs/go/models'
import { errorText, sameProject } from './bridge'
import { hive } from './hive'
import { landDialog } from './land'
import { planner } from './plan'
import { settingsDialog } from './settings'
import { sessionNotices } from './session'
import { folderOpener, projectRemover } from './folder'
import { menu, panels } from './layout'
import { onIdle } from './popup'
import { answerBar, type Recipient } from './prompt'
import { saveChoice, savedChoice, type Choice } from './remember'
import { shortcuts } from './shortcuts'
import { approvalPopup } from './approval'
import { blockedPopup } from './blocked'
import { notify } from './notify'
import { goalChat } from './chat'
import { resumePopup } from './resume'
import { goalsDialog } from './goals'
import { taskPanel } from './taskpanel'
import { terminalBar } from './terminal'
import { byId, canDecide } from './ui'
import { workerList } from './workers'

const runStates = new Map(Object.entries({
  draft: '초안', queued: '대기', paused: '멈춤', running: '실행 중', done: '완료', cancelled: '취소',
}))

export function workspace() {
  const dropdown = byId<HTMLSelectElement>('runs')
  const recipient = byId<HTMLSelectElement>('recipient')
  const start = byId<HTMLButtonElement>('start')
  const land = byId<HTMLButtonElement>('land')
  const openLand = landDialog(refresh)
  land.onclick = () => { if (run) void openLand(project, run.id) }
  const stop = byId<HTMLButtonElement>('stop')
  const note = byId('run-note')
  const meter = byId('run-meter')
  const bar = byId<HTMLProgressElement>('run-bar')
  const attention = byId<HTMLButtonElement>('focus-waiting')
  const needsInput = (t: store.TaskRow) => ['waiting_user', 'blocked', 'conflict', 'failed', 'timed_out', 'send_failed', 'interrupted'].includes(t.state)
  attention.onclick = () => {
    if (!run) return
    const index = run.tasks.findIndex(t => t.id === task?.id)
    for (let step = 1; step <= run.tasks.length; step++) {
      const next = (index + step) % run.tasks.length
      if (needsInput(run.tasks[next])) { open(next); return }
    }
  }
  const layout = panels()
  menu(byId<HTMLButtonElement>('project-menu'), byId('project-menu-list'))
  const prompt = answerBar()
  const terminal = terminalBar()
  const blockedAsk = blockedPopup()
  const workers = workerList(() => {
    recipients()
    blockedAsk.check(workers.blocked(project))
  })
  const canvas = hive(open)
  const plan = planner(canvas.planning, useRun, updateRun)
  const settings = settingsDialog()
  const milestones = goalsDialog((stage, title) => plan.start(title, '', stage), id => {
    const found = runs.find(r => r.id === id)
    if (!found) return
    pendingFocus = undefined
    show(found, true)
    remember()
    layout.showSide()
    layout.showWork()
  })
  const chat = goalChat((text, id, done) => plan.start(text, id, 0, done), milestones.design)
  sessionNotices()
  // 확인 대기 작업이 생기면 가운데 팝업으로 알린다. 팝업을 띄울 때 그 작업을 골라 둔다.
  const approval = approvalPopup(id => {
    const i = run?.tasks.findIndex(t => t.id === id) ?? -1
    if (i >= 0 && run?.tasks[i].id !== task?.id) choose(i)
  }, layout.showWork, () => {
    layout.showWork()
    byId<HTMLButtonElement>('reject').click()
  })
  const resume = resumePopup(() => void refresh())
  // 팝업이 떠 있어 미룬 것을 닫힌 뒤에 띄운다. 승인 팝업을 막 닫았으면 그 작업을 보거나 반려하는 중이므로 다음 승인은 미룬다.
  onIdle(closed => {
    if (!project || !online) return
    blockedAsk.check(workers.blocked(project))
    if (closed.id !== 'approval-dialog') askApproval()
    resume.check(project, runs)
  })
  function askApproval() {
    // 반려 의견을 쓰는 중이면 다른 작업으로 넘어가 의견을 지우지 않는다.
    if (!byId<HTMLInputElement>('comment').value.trim()) approval.check(project, run)
  }
  folderOpener()
  projectRemover()
  const closeSession = byId<HTMLButtonElement>('close-session')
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
  const panel = taskPanel((path, updated) => {
    if (path !== project) return
    if (updated && run?.id === updated.run_id) {
      run.tasks = run.tasks.map(t => t.id === updated.id && !(t.updated_ms > updated.updated_ms) ? updated : t)
      task = run.tasks.find(t => t.id === task?.id)
      render()
    }
    void refresh()
  })
  let project = ''
  let runs: daemon.RunView[] = []
  let run: daemon.RunView | undefined
  let task: store.TaskRow | undefined
  let other: string | undefined
  let targets: Recipient[] = []
  let last: Recipient | undefined
  let online = false
  let busy = false
  let generation = 0
  let failure = ''
  let pendingFocus: string | undefined // 새로 띄웠거나 다시 나타날 터미널: 목록에 나타나면 고른다
  let restored = false // 이 프로젝트의 지난 선택을 되살렸는지

  function controls() {
    const state = run?.state || ''
    start.textContent = state === 'draft' ? '계획 확인' : '▶ 전체 실행'
    start.disabled = !online || busy || !['draft', 'queued', 'paused'].includes(state)
    const target = run?.base_branch || 'main'
    land.hidden = state !== 'done' || !!run?.landed_commit
    land.disabled = !online || busy
    land.textContent = '⤴ ' + target + '에 합치기'
    stop.disabled = !online || busy || state !== 'running'
    // 초안은 멈출 것이 없다. 계획은 [계획 확인] 버튼으로 연다.
    stop.hidden = state === 'draft'
    dropdown.disabled = !runs.length || busy
    plan.project(online ? project : '')
    chat.project(project)
    chat.ready(online)
    // 연결을 확인하기 전에는 프로젝트가 없는지 알 수 없다.
    const none = online && !project
    byId('no-project').hidden = !none
    byId('chat').hidden = none
    milestones.project(online ? project : '')
    if (online) settings(project)
    byId('run-state').textContent = runStates.get(state) || state
    const tasks = run?.tasks ?? []
    meter.hidden = !run || !tasks.length || state === 'draft'
    const merged = tasks.filter(t => t.state === 'merged').length
    const waiting = tasks.filter(needsInput).length
    byId('run-progress').textContent = merged + '/' + tasks.length + ' 병합 · ' + (run?.auto_merge ? '조건부 자동' : '직접 승인')
    bar.max = tasks.length || 1
    bar.value = merged
    attention.hidden = !waiting
    attention.textContent = '확인 필요 ' + waiting + ' ›'
    byId('run-error').textContent = failure
    note.textContent = busy ? '처리 중…' :
      run?.landed_commit ? '✓ ' + (run.landed_into || target) + '에 합침 · ' + run.landed_commit.slice(0, 8) :
      state === 'draft' ? '계획 확인 후 실행' : ''
    layout.run(!!run, waiting)
  }

  // 실행이 끝나거나 작업이 실패하면 Windows 알림(켜져 있고 창을 안 보고 있을 때). 처음 읽은 상태는 알리지 않는다.
  const seen = new Map<string, string>()
  function announce(latest: daemon.RunView[]) {
    for (const r of latest) {
      const rk = project + '|run|' + r.id
      const before = seen.get(rk)
      if (before !== undefined && before !== r.state && r.state === 'done') {
        notify('done:' + rk, '실행 #' + r.id + ' 완료', '모든 작업이 병합됐습니다. ' + (r.base_branch || 'main') + '에 합칠 수 있습니다.')
      }
      seen.set(rk, r.state)
      for (const t of r.tasks ?? []) {
        const tk = project + '|task|' + t.id + '|' + t.attempt
        const was = seen.get(tk)
        if (was !== undefined && was !== t.state && t.state === 'failed') {
          notify('failed:' + tk, '작업 #' + t.id + ' 실패', t.title + (t.note ? ' · ' + t.note : ''))
        }
        seen.set(tk, t.state)
      }
    }
  }

  function recipients() {
    const tasks = run?.tasks ?? []
    const known = new Set<string>()
    // 병합된 작업의 작업자 터미널은 엔진이 정리했으므로 터미널 목록에서 뺀다(작업은 왼쪽 작업 목록에서 고른다).
    targets = []
    tasks.forEach((t, i) => {
      if (t.terminal) known.add(t.terminal)
      if (t.state === 'merged') return
      targets.push({
        project, task: t.id, address: t.terminal, blocked: t.state === 'blocked',
        label: '일벌 ' + (i + 1) + ' · ' + t.agent + ' · ' + t.title,
      })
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
    terminal.select(target?.address, target?.label, merged ? '병합이 끝나 작업자 터미널을 정리했습니다. 작업 기록은 기록 탭에 있습니다.' : undefined)
    prompt.select(target)
    closeSession.hidden = !target?.session
    last = target
  }

  function render() {
    const tasks = run?.tasks ?? []
    recipients() // 기다리던 터미널이 나타나면 task가 바뀌므로 먼저 한다
    canvas.render(tasks, tasks.findIndex(t => t.id === task?.id))
    void panel.select(project, task)
    controls()
    askApproval()
  }

  // 사람이 고른 것만 기억한다.
  function remember() {
    restored = true
    pendingFocus = undefined
    if (project) saveChoice(project, { run: run?.id, task: task?.id, address: other })
  }

  function choose(index: number) {
    const next = run?.tasks[index]
    if (!next) return false
    other = undefined
    task = next
    remember()
    render()
    return true
  }

  // 사람이 작업을 골랐으면 작업 패널도 열어 보여 준다.
  function open(index: number) {
    if (!choose(index)) return false
    layout.showWork()
    return true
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
      resume.check(project, runs)
      milestones.refresh()
    } catch (e) {
      if (request !== generation) return
      failure = '실행 조회 실패 · ' + errorText(e)
      controls()
    }
  }

  function useRun(path: string, result: daemon.RunView) {
    if (project !== path) return
    generation++
    failure = ''
    runs = [result, ...runs.filter(r => r.id !== result.id)].sort((a, b) => b.id - a.id)
    show(result, true)
    remember()
    layout.showSide() // 계획 확인·전체 실행 버튼과 진행 상황이 사이드바에 있다
    void refresh()
  }

  // 정찰벌 창에서 고친 초안을 반영한다. 고른 실행과 작업은 그대로 둔다.
  function updateRun(path: string, result: daemon.RunView) {
    if (project !== path) return
    generation++ // 저장하기 전에 읽기 시작한 목록이 새 계획을 덮지 않게 한다
    runs = runs.map(r => r.id === result.id ? result : r)
    if (run?.id === result.id) show(result)
    void refresh()
  }

  async function execute(action: typeof StartRun) {
    if (!run || busy || !online) return
    const path = project
    const id = run.id
    busy = true
    failure = ''
    controls()
    try {
      if (action === StartRun && !await plan.saved()) throw new Error('계획을 저장하지 못해 실행하지 않았습니다. 계획을 확인하고 다시 실행하세요.')
      const result = await action(path, id)
      if (path !== project) return
      generation++
      runs = runs.map(r => r.id === id ? result : r)
      show(result)
      void refresh()
    } catch (e) {
      if (path === project) failure = errorText(e)
    } finally {
      busy = false
      controls()
    }
  }

  start.onclick = () => {
    if (run?.state === 'draft') plan.edit(run)
    else void execute(StartRun)
  }
  stop.onclick = () => void execute(StopRun)
  dropdown.onchange = () => {
    pendingFocus = undefined
    show(runs.find(r => r.id === Number(dropdown.value)), true)
    remember()
  }
  recipient.onchange = () => {
    if (!recipient.value) return
    const target = targets[Number(recipient.value)]
    const inRun = target.task ? run?.tasks.findIndex(t => t.id === target.task) ?? -1 : -1
    if (inRun >= 0 && choose(inRun)) return
    if (target.task && sameProject(target.project, project)) {
      const owner = runs.find(r => r.tasks.some(t => t.id === target.task))
      if (owner) {
        other = undefined
        run = owner
        task = owner.tasks.find(t => t.id === target.task)
        remember()
        show(owner)
        return
      }
    }
    other = target.address
    task = undefined
    remember()
    render()
  }

  shortcuts(open, () => {
    const tasks = run?.tasks ?? []
    const index = tasks.findIndex(t => t.id === task?.id)
    for (let offset = 1; offset <= tasks.length; offset++) {
      const i = (index + offset) % tasks.length
      const state = tasks[i].state
      if (['blocked', 'send_failed', 'timed_out', 'interrupted'].includes(state) || canDecide(state)) return open(i)
    }
    return false
  }, layout.showWork)
  show()
  return {
    update: workers.update, remove: workers.remove, tasks: refresh,
    replace(next: daemon.Worker[], path: string) {
      workers.replace(next)
      blockedAsk.check(workers.blocked(path))
      if (path !== project) {
        project = path
        restored = false
        pendingFocus = undefined
        generation++
        runs = []
        failure = ''
        show(undefined, true)
      } else recipients()
    },
    ready(value: boolean) {
      online = value
      prompt.ready(value)
      panel.ready(value)
      controls()
      if (value) void refresh()
      else generation++
    },
  }
}
