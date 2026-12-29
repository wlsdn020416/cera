import { ArchiveGoal, DesignGoal, Goals, PickDocs, SaveGoal, StageDone } from '../wailsjs/go/main/App'
import { store, type daemon } from '../wailsjs/go/models'
import { errorText } from './bridge'
import type { Done } from './chat'
import { planningNote } from './planjobs'
import { popup } from './popup'
import { sideRow } from './side'
import { arrange, byId, element } from './ui'

const runStates = new Map([['draft', '계획 확인 전'], ['queued', '시작 전'], ['running', '진행 중'], ['paused', '멈춤'], ['done', '작업 완료'], ['cancelled', '취소']])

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
  text.placeholder = '예: 반품 사진을 올리면 손상 여부를 판별하고 관리자가 확인하는 서비스를 만들고 싶어'

  const goal = () => goals.find(g => g.id === current)
  const base = (path: string) => path.split(/[\\/]/).pop() || path

  function controls() {
    const g = goal()
    pick.hidden = mode !== 'view' || goals.length < 2
    add.hidden = mode !== 'view'
    edit.hidden = mode !== 'view' || !g
    archive.hidden = mode !== 'view' || !g
    archive.textContent = confirming === 'archive' ? '한 번 더 누르면 뺍니다' : '목록에서 빼기'
    submit.hidden = mode === 'view'
    submit.textContent = mode === 'new' ? '단계 나누기' : '이대로 확정'
    submit.disabled = busy || (mode === 'new' && !text.value.trim())
    close.textContent = mode === 'view' || !goals.length ? '닫기' : '뒤로'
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
      b.title = planning ? planningNote : ''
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
        const bar = element('progress')
        bar.setAttribute('aria-label', '단계 진행률')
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
      row.status.textContent = g.state === 'draft' ? '초안 · ' + g.stages.length + '단계' : g.done + '/' + g.stages.length + ' 단계 완료'
      row.need.textContent = waiting ? '확인 필요 ' + waiting : ''
      return row.node
    }) : [element('small', '없음')])
  }

  function small(label: string, run: () => void, style = '') {
    const b = element('button', label, style)
    b.disabled = busy
    b.onclick = run
    return b
  }

  function view() {
    const g = goal()
    starts = []
    if (!g) return body.replaceChildren(element('p', '단계로 나누고, 단계마다 계획해 실행합니다.', 'hint'))
    const head = element('div', undefined, 'goal-head')
    const bar = element('progress')
    bar.max = g.stages.length || 1
    bar.value = g.done
    bar.setAttribute('aria-label', '단계 진행률')
    head.append(element('h3', g.title), element('small', g.done + '/' + g.stages.length + ' 단계 완료 · 누적 ' + g.token_sum.toLocaleString('ko-KR') + ' 토큰'), bar)
    const list = element('ol')
    for (const s of g.stages) {
      const row = element('li')
      const landed = s.runs.some(r => r.landed)
      const going = s.runs.some(r => r.state !== 'done' && r.state !== 'cancelled')
      const state = s.done_ms ? 'done' : landed && !going ? 'landed' : going ? 'going' : s.ready ? 'ready' : 'waiting'
      row.dataset.state = state
      const top = element('div', undefined, 'stage-top')
      top.append(element('strong', s.seq + '. ' + s.title),
        element('span', { done: '✓ 완료', landed: '합쳐짐 · 완료 확인 필요', going: '◆ 진행 중', ready: '○ 시작 가능', waiting: '⏳ 앞 단계 대기' }[state]))
      row.append(top, element('p', s.goal))
      if (s.done_when) row.append(element('p', '완료 기준: ' + s.done_when, 'stage-when'))
      for (const r of s.runs) {
        const line = r.landed ? '합쳐짐' : runStates.get(r.state) || r.state
        row.append(small('실행 #' + r.id + ' · ' + line + ' · 작업 ' + r.merged + '/' + r.tasks + (r.waiting ? ' · 확인 필요 ' + r.waiting : ''), () => { pop.close(); showRun(r.id) }, 'stage-run'))
      }
      const actions = element('div', undefined, 'stage-actions')
      if (g.state === 'active' && s.done_ms) actions.append(small('완료 취소', () => void done(s.id, false)))
      if (g.state === 'active' && !s.done_ms) {
        if (s.ready) {
          const start = small(s.runs.length ? '작업 더 계획하기' : '이 단계 계획하기', () => {
            if (plan.stage(g.id, s.id, g.title + ' · ' + s.seq + '단계 ' + s.title)) pop.close()
          }, s.runs.length ? '' : 'cyan')
          starts.push(start)
          actions.append(start)
        }
        const sure = landed || confirming === 'done' + s.id
        actions.append(small(confirming === 'done' + s.id ? '합친 실행이 없습니다. 그래도 완료' : '완료로 표시', () => {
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
    if (g.state === 'draft') body.append(element('p', '초안입니다. [단계 고치기]에서 확정하세요.', 'goal-draft'))
    body.append(list)
  }

  function form() {
    const label = element('label', '이루고 싶은 큰 목표')
    label.htmlFor = text.id
    const files = element('div', undefined, 'goal-docs')
    files.append(small('📄 참고 문서 넣기', () => void choose()))
    for (const path of docs) files.append(small(base(path) + ' ✕', () => { docs = docs.filter(d => d !== path); render() }))
    body.replaceChildren(label, text, files,
      element('p', '코드는 읽지 않습니다. 기획서나 설계 문서를 넣으면 더 정확하지만 토큰을 더 씁니다.', 'hint'))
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
      c.title.placeholder = '단계 이름'
      c.goal.placeholder = '이 단계에서 만들 것'
      c.when.placeholder = '완료 기준'
      c.title.setAttribute('aria-label', (i + 1) + '단계 이름')
      c.goal.setAttribute('aria-label', (i + 1) + '단계 목표')
      c.when.setAttribute('aria-label', (i + 1) + '단계 완료 기준')
      const move = (to: number) => { cards.splice(i, 1); cards.splice(to, 0, c); render() }
      const up = small('↑', () => move(i - 1)), down = small('↓', () => move(i + 1))
      up.title = '앞으로'
      down.title = '뒤로'
      // 먼저 끝낼 단계보다 앞으로, 이 단계에 기대는 단계보다 뒤로는 옮기지 못한다.
      up.disabled = busy || i === 0 || c.deps.has(cards[i - 1])
      down.disabled = busy || i === cards.length - 1 || cards[i + 1].deps.has(c)
      const remove = small('빼기', () => { cards.splice(i, 1); cards.forEach(x => x.deps.delete(c)); render() })
      remove.disabled = busy || c.locked || cards.length === 1
      if (c.locked) remove.title = '이미 시작했거나 끝난 단계입니다'
      top.append(element('strong', String(i + 1)), c.title, up, down, remove)
      row.append(top, c.goal, c.when)
      if (i) {
        const deps = element('div', undefined, 'stage-deps')
        deps.append(element('small', '먼저 끝낼 단계'))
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
    tools.append(small('고친 내용 버리기', () => { drafts.delete(current); startEdit(); render() }),
      small('+ 단계 추가', () => { cards.push(card()); render(); cards[cards.length - 1].title.focus() }))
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
    name.setAttribute('aria-label', '큰 목표 이름')
    cards = g.stages.map(card)
    g.stages.forEach((s, i) => s.depends_on.forEach(d => {
      const j = g.stages.findIndex(x => x.id === d)
      if (j >= 0) cards[i].deps.add(cards[j])
    }))
    drafts.set(g.id, { name, cards, stages: stageIDs(g), before: content() })
    body.scrollTop = 0
  }

  async function work<T>(message: string, action: () => Promise<T>) {
    if (busy) return undefined
    busy = true
    confirming = error.textContent = ''
    status.textContent = message
    render()
    try {
      return await action()
    } catch (e) {
      error.textContent = errorText(e)
      return undefined
    } finally {
      busy = false
      status.textContent = ''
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
    await work('저장하는 중…', async () => adopt(path, await StageDone(path, stage, value)))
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
      void work('단계를 나누는 중… (1분 정도 소요)', async () => {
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
    void work('저장하는 중…', async () => {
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
    confirming = error.textContent = status.textContent = ''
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
      listError.textContent = ''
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
      listError.textContent = '큰 목표 조회 실패 · ' + errorText(e)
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
        listError.textContent = ''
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
