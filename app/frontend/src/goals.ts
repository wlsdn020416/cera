import { ArchiveGoal, DesignGoal, Goals, PickDocs, SaveGoal, StageDone } from '../wailsjs/go/main/App'
import { store, type daemon } from '../wailsjs/go/models'
import { errorText } from './bridge'
import type { Done } from './chat'
import { lookup, say, worded, words, type Words } from './i18n'
import { popup } from './popup'
import { sideRow } from './side'
import { arrange, byId, element } from './ui'

interface Card { id: number, title: HTMLInputElement, goal: HTMLTextAreaElement, when: HTMLTextAreaElement, deps: Set<Card>, locked: boolean }

// 사이드바의 큰 목표 목록과 큰 목표 창: 단계로 나누고, 사람이 고쳐 확정하고, 단계마다 따로 계획한다.
// 진행률은 데몬이 DB에서 센 값이라 토큰을 쓰지 않는다. 다음 단계를 저절로 시작하지 않는다.
// 단계 계획을 시작하면(plan.stage가 true) 창을 닫고, 진행은 대화의 카드로 보인다.
export function goalsDialog(plan: { stage(goal: number, stage: number, title: string): boolean, planning(): boolean }, showRun: (id: number) => void) {
  // 적던 큰 목표와 고치던 단계는 닫거나 바뀌어도 들고 있다가 다시 열면 이어서 보여 준다.
  const pop = popup(byId<HTMLDialogElement>('goals-dialog'), { busy: () => busy, closed() { handed = undefined } })
  const button = byId<HTMLButtonElement>('goals') // 사이드바의 [새 큰 목표]
  const list = byId('goal-list')
  const listError = byId('goal-list-error')
  const rows = new Map<number, ReturnType<typeof sideRow> & { bar: HTMLProgressElement }>()
  const pick = byId<HTMLSelectElement>('goals-pick')
  const body = byId('goals-body')
  const status = byId('goals-status')
  const error = byId('goals-error')
  const add = byId<HTMLButtonElement>('goals-new')
  const edit = byId<HTMLButtonElement>('goals-edit')
  const archive = byId<HTMLButtonElement>('goals-archive')
  const submit = byId<HTMLButtonElement>('goals-submit')
  const close = byId<HTMLButtonElement>('goals-close')
  let project = ''
  let ready = false // 데몬에 연결됐는지
  let goals: daemon.GoalView[] = []
  let current = 0
  let mode: 'view' | 'new' | 'edit' = 'view'
  let busy = false
  let generation = 0
  let confirming = '' // 한 번 더 눌러야 하는 버튼
  let docs: string[] = []
  let cards: Card[] = []
  let name: HTMLInputElement | undefined
  const drafts = new Map<number, { name: HTMLInputElement, cards: Card[], stages: string, before: string }>() // 목표마다 고치던 칸과 고치기 전 내용
  let handed: Done | undefined // 대화에서 넘어온 글이면 단계를 만든 뒤 알린다
  let given = '' // 대화에서 마지막으로 넘어온 글
  let starts: HTMLButtonElement[] = [] // 단계마다 있는 계획 버튼
  const text = element('textarea')
  text.rows = 6
  text.id = 'goals-text'
  say(text, m => m.goals.example, 'placeholder')

  const goal = () => goals.find(g => g.id === current)
  const base = (path: string) => path.split(/[\\/]/).pop() || path

  function controls() {
    const g = goal()
    pick.hidden = mode !== 'view' || goals.length < 2
    add.hidden = mode !== 'view'
    edit.hidden = mode !== 'view' || !g
    archive.hidden = mode !== 'view' || !g
    say(archive, confirming === 'archive' ? m => m.goals.archiveSure : m => m.goals.archive)
    submit.hidden = mode === 'view'
    say(submit, mode === 'new' ? m => m.goals.split : m => m.goals.confirm)
    submit.disabled = busy || (mode === 'new' && !text.value.trim())
    say(close, mode === 'view' || !goals.length ? m => m.close : m => m.goals.back)
    for (const b of [add, edit, archive, close]) b.disabled = busy
    pick.disabled = busy
    button.disabled = !project || !ready
    lock()
    side()
  }

  // 이미 계획을 세우는 중이면 다른 단계도 계획하지 못한다.
  function lock() {
    const planning = plan.planning()
    for (const b of starts) {
      b.disabled = busy || planning
      say(b, planning ? m => m.goals.planning : '', 'title')
    }
  }

  // 목표를 연다. 고치다가 닫았으면 이어서 고친다.
  function openGoal(id: number) {
    const resume = mode === 'edit' && current === id
    if (!ready || !pop.open()) return false
    current = id
    enter(resume ? 'edit' : 'view')
    void refresh()
    return true
  }

  // 사이드바 목록: 목표마다 진행 막대와 완료한 단계 수. 누르면 그 목표를 연다.
  function side() {
    for (const id of rows.keys()) if (!goals.some(g => g.id === id)) rows.delete(id)
    arrange(list, goals.length ? goals.map(g => {
      let row = rows.get(g.id)
      if (!row) {
        const made = sideRow()
        const bar = say(element('progress'), m => m.goals.progress, 'aria-label')
        made.title.after(bar)
        made.node.dataset.goal = String(g.id)
        made.node.onclick = () => { openGoal(g.id) }
        rows.set(g.id, row = { ...made, bar })
      }
      const waiting = g.stages.flatMap(s => s.runs).reduce((n, r) => n + r.waiting, 0)
      row.node.disabled = !ready
      row.node.title = row.title.textContent = g.title
      row.bar.max = g.stages.length || 1
      row.bar.value = g.done
      say(row.status, m => g.state === 'draft' ? m.goals.draft(g.stages.length) : m.goals.done(g.done, g.stages.length))
      say(row.need, waiting ? m => m.needsYou(waiting) : '')
      return row.node
    }) : [worded('small', m => m.none)])
  }

  function small(label: Words | string, run: () => void, style = '') {
    const b = worded('button', label, style)
    b.disabled = busy
    b.onclick = run
    return b
  }

  function view() {
    const g = goal()
    starts = []
    if (!g) return body.replaceChildren(worded('p', m => m.goals.intro, 'hint'))
    const head = element('div', undefined, 'goal-head')
    const bar = say(element('progress'), m => m.goals.progress, 'aria-label')
    bar.max = g.stages.length || 1
    bar.value = g.done
    head.append(element('h3', g.title), worded('small', m => m.goals.doneTokens(g.done, g.stages.length, g.token_sum)), bar)
    const list = element('ol')
    for (const s of g.stages) {
      const row = element('li')
      const landed = s.runs.some(r => r.landed)
      const going = s.runs.some(r => r.state !== 'done' && r.state !== 'cancelled')
      const state = s.done_ms ? 'done' : landed && !going ? 'landed' : going ? 'going' : s.ready ? 'ready' : 'waiting'
      row.dataset.state = state
      const top = element('div', undefined, 'stage-top')
      top.append(element('strong', s.seq + '. ' + s.title),
        worded('span', m => m.goals.stageStates[state]))
      row.append(top, element('p', s.goal))
      if (s.done_when) row.append(worded('p', m => m.goals.doneWhen(s.done_when), 'stage-when'))
      for (const r of s.runs) {
        const line: Words = m => r.landed ? m.goals.merged : lookup(m.goals.runStates, r.state) ?? r.state
        row.append(small(m => m.goals.run(r.id, line(m), r.merged, r.tasks) + (r.waiting ? ' · ' + m.needsYou(r.waiting) : ''), () => { pop.close(); showRun(r.id) }, 'stage-run'))
      }
      const actions = element('div', undefined, 'stage-actions')
      if (g.state === 'active' && s.done_ms) actions.append(small(m => m.goals.undoDone, () => void done(s.id, false)))
      if (g.state === 'active' && !s.done_ms) {
        if (s.ready) {
          const start = small(m => s.runs.length ? m.goals.planMore : m.goals.planStage, () => {
            if (plan.stage(g.id, s.id, words().goals.stageTitle(g.title, s.seq, s.title))) pop.close()
          }, s.runs.length ? '' : 'cyan')
          starts.push(start)
          actions.append(start)
        }
        const asked = confirming === 'done' + s.id
        const sure = landed || asked
        actions.append(small(m => asked ? m.goals.markDoneSure : m.goals.markDone, () => {
          if (sure) return void done(s.id, true)
          confirming = 'done' + s.id
          render()
        }, landed ? 'cyan' : ''))
      }
      if (actions.childElementCount) row.append(actions)
      list.append(row)
    }
    body.replaceChildren(head)
    if (g.summary) body.append(element('p', g.summary, 'goal-summary'))
    if (g.state === 'draft') body.append(worded('p', m => m.goals.draftNote, 'goal-draft'))
    body.append(list)
  }

  function form() {
    const label = worded('label', m => m.goals.want)
    label.htmlFor = text.id
    const files = element('div', undefined, 'goal-docs')
    files.append(small(m => m.goals.addDocs, () => void choose()))
    for (const path of docs) files.append(small(base(path) + ' ✕', () => { docs = docs.filter(d => d !== path); render() }))
    body.replaceChildren(label, text, files,
      worded('p', m => m.goals.docsHint, 'hint'))
  }

  function card(s?: daemon.StageView): Card {
    const c: Card = { id: s?.id ?? 0, title: element('input'), goal: element('textarea'), when: element('textarea'), deps: new Set(), locked: !!s && (!!s.done_ms || s.runs.length > 0) }
    c.title.value = s?.title ?? ''
    c.goal.value = s?.goal ?? ''
    c.when.value = s?.done_when ?? ''
    c.goal.rows = 3
    c.when.rows = 2
    return c
  }

  function editor() {
    if (!name) return
    const list = element('ol')
    cards.forEach((c, i) => {
      const row = element('li')
      const top = element('div', undefined, 'stage-top')
      say(c.title, m => m.goals.stageName, 'placeholder')
      say(c.goal, m => m.goals.stageGoal, 'placeholder')
      say(c.when, m => m.goals.stageWhen, 'placeholder')
      say(c.title, m => m.goals.stageNameOf(i + 1), 'aria-label')
      say(c.goal, m => m.goals.stageGoalOf(i + 1), 'aria-label')
      say(c.when, m => m.goals.stageWhenOf(i + 1), 'aria-label')
      const move = (to: number) => { cards.splice(i, 1); cards.splice(to, 0, c); render() }
      const up = small('↑', () => move(i - 1)), down = small('↓', () => move(i + 1))
      say(up, m => m.goals.up, 'title')
      say(down, m => m.goals.down, 'title')
      // 먼저 끝낼 단계보다 앞으로, 이 단계에 기대는 단계보다 뒤로는 옮기지 못한다.
      up.disabled = busy || i === 0 || c.deps.has(cards[i - 1])
      down.disabled = busy || i === cards.length - 1 || cards[i + 1].deps.has(c)
      const remove = small(m => m.goals.remove, () => { cards.splice(i, 1); cards.forEach(x => x.deps.delete(c)); render() })
      remove.disabled = busy || c.locked || cards.length === 1
      if (c.locked) say(remove, m => m.goals.locked, 'title')
      top.append(element('strong', String(i + 1)), c.title, up, down, remove)
      row.append(top, c.goal, c.when)
      if (i) {
        const deps = element('div', undefined, 'stage-deps')
        deps.append(worded('small', m => m.goals.depends))
        cards.slice(0, i).forEach((other, j) => {
          const label = element('label')
          const box = element('input')
          box.type = 'checkbox'
          box.checked = c.deps.has(other)
          box.disabled = busy
          box.onchange = () => { if (box.checked) c.deps.add(other); else c.deps.delete(other); render() }
          label.append(box, String(j + 1))
          deps.append(label)
        })
        row.append(deps)
      }
      for (const field of [c.title, c.goal, c.when]) field.readOnly = busy
      list.append(row)
    })
    const summary = goal()?.summary
    const tools = element('div', undefined, 'stage-actions')
    tools.append(small(m => m.goals.discard, () => { drafts.delete(current); startEdit(); render() }),
      small(m => m.goals.addStage, () => { cards.push(card()); render(); cards[cards.length - 1].title.focus() }))
    body.replaceChildren(name, ...(summary ? [element('p', summary, 'goal-summary')] : []), list, tools)
  }

  const content = () => JSON.stringify([name?.value, cards.map(c => [c.id, c.title.value, c.goal.value, c.when.value, [...c.deps].map(d => cards.indexOf(d))])])
  const stageIDs = (g: daemon.GoalView) => g.stages.map(s => s.id).join()

  function render() {
    const top = body.scrollTop
    if (mode === 'view') view()
    else if (mode === 'new') form()
    else editor()
    body.scrollTop = top
    text.readOnly = busy
    pick.replaceChildren(...goals.map(g => new Option(g.title + ' (' + g.done + '/' + g.stages.length + ')', String(g.id))))
    pick.value = String(current)
    controls()
  }

  function startEdit() {
    const g = goal()
    if (!g) return
    mode = 'edit'
    // 고치다 만 내용이 있으면 이어서 고친다. 그 사이 시작한 단계는 빼지 못하게 다시 잠근다.
    const kept = drafts.get(g.id)
    if (kept) ({ name, cards } = kept)
    if (kept?.stages === stageIDs(g) && kept.before !== content()) {
      for (const c of cards) {
        const s = g.stages.find(x => x.id === c.id)
        c.locked = !!s && (!!s.done_ms || s.runs.length > 0)
      }
      return
    }
    name = element('input')
    name.value = g.title
    say(name, m => m.goals.name, 'aria-label')
    cards = g.stages.map(card)
    g.stages.forEach((s, i) => s.depends_on.forEach(d => {
      const j = g.stages.findIndex(x => x.id === d)
      if (j >= 0) cards[i].deps.add(cards[j])
    }))
    drafts.set(g.id, { name, cards, stages: stageIDs(g), before: content() })
    body.scrollTop = 0
  }

  async function work<T>(message: Words | '', action: () => Promise<T>) {
    if (busy) return undefined
    busy = true
    confirming = error.textContent = ''
    say(status, message)
    render()
    try {
      return await action()
    } catch (e) {
      error.textContent = errorText(e)
      return undefined
    } finally {
      busy = false
      say(status, '')
      render()
    }
  }

  function adopt(path: string, g: daemon.GoalView) {
    if (path !== project) return
    generation++
    goals = goals.some(x => x.id === g.id) ? goals.map(x => x.id === g.id ? g : x) : [g, ...goals]
    current = g.id
  }

  async function done(stage: number, value: boolean) {
    const path = project
    await work(m => m.saving, async () => adopt(path, await StageDone(path, stage, value)))
  }

  async function choose() {
    const path = project
    await work('', async () => {
      const picked = await PickDocs(path)
      if (path === project) docs = [...new Set([...docs, ...(picked ?? [])])]
    })
  }

  submit.onclick = () => {
    const path = project
    if (mode === 'new') {
      void work(m => m.goals.splitting, async () => {
        const g = await DesignGoal(path, text.value.trim(), docs, crypto.randomUUID())
        handed?.(true, '')
        handed = undefined
        if (path !== project) return
        adopt(path, g)
        text.value = ''
        docs = []
        startEdit()
      })
      return
    }
    void work(m => m.saving, async () => {
      const stages = cards.map(c => store.StageInput.createFrom({
        id: c.id, title: c.title.value, goal: c.goal.value, done_when: c.when.value,
        depends_on: [...c.deps].map(d => cards.indexOf(d) + 1).sort((a, b) => a - b),
      }))
      const id = current
      adopt(path, await SaveGoal(path, id, name!.value, stages))
      drafts.delete(id)
      mode = 'view'
    })
  }
  add.onclick = () => { mode = 'new'; error.textContent = ''; render(); text.focus() }
  edit.onclick = () => { startEdit(); error.textContent = ''; render() }
  archive.onclick = () => {
    if (confirming !== 'archive') {
      confirming = 'archive'
      return controls()
    }
    const path = project
    const id = current
    void work('', async () => {
      await ArchiveGoal(path, id)
      goals = goals.filter(g => g.id !== id)
      current = goals[0]?.id ?? 0
    })
  }
  pick.onchange = () => { current = Number(pick.value); confirming = ''; render() }
  text.oninput = controls
  function leave() {
    if (busy) return
    if (mode === 'view' || !goals.length) return pop.close()
    handed = undefined // 대화에서 넘어온 글을 두고 나갔으니 다음에 만드는 목표는 그 대화와 무관하다
    mode = 'view'
    error.textContent = ''
    render()
  }
  close.onclick = leave

  function enter(next: typeof mode) {
    mode = next
    confirming = error.textContent = ''
    say(status, '')
    render()
  }
  // 새 목표를 적는다. 적다가 닫은 글은 그대로 남아 있다.
  function compose() {
    if (!project || !ready || !pop.open()) return false
    enter('new')
    return true
  }
  button.onclick = () => { if (compose()) text.focus() }

  async function refresh() {
    const path = project
    if (!path || !ready) return
    const request = ++generation
    try {
      const latest = await Goals(path) ?? []
      if (request !== generation || path !== project || busy) return
      const same = JSON.stringify(latest) === JSON.stringify(goals)
      goals = latest
      say(listError, '')
      if (!goals.some(g => g.id === current)) {
        current = (goals.find(g => g.state === 'active') ?? goals[0])?.id ?? 0
        if (mode === 'edit') { // 고치던 목표가 목록에서 사라졌다
          mode = 'view'
          return render()
        }
      }
      // 적는 중인 칸은 다시 그리지 않는다.
      if (mode === 'view' && !same) render()
      else controls()
    } catch (e) {
      if (request !== generation) return
      say(listError, m => m.goals.unread(errorText(e)))
      if (pop.isOpen()) error.textContent = errorText(e)
    }
  }

  return {
    project(value: string, online: boolean) {
      ready = online
      if (value !== project) {
        goals = []
        docs = []
        current = 0
        mode = 'view'
        generation++
        drafts.clear()
        say(listError, '')
        pop.close()
      }
      project = value
      controls()
    },
    refresh: () => void refresh(),
    open: openGoal,
    /** 계획을 세우기 시작하거나 끝나면 계획 버튼을 끄고 켠다. */
    lock,
    // 대화로 다듬은 목표를 단계 설계로 넘긴다.
    design(value: string, done: Done) {
      if (!compose()) return false
      // 따로 적어 둔 글이 있으면 지우지 않고 뒤에 남긴다.
      const own = text.value.trim()
      text.value = own && own !== given && own !== value ? value + '\n\n' + own : value
      given = value
      handed = done
      controls()
      return true
    },
  }
}
