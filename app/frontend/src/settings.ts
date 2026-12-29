import { AgentSettings, SetAgentSettings, Concurrency, SaveWorkerSettings, SetConcurrency, WorkerSettings } from '../wailsjs/go/main/App'
import type { agents, claudeinv, engine } from '../wailsjs/go/models'
import { errorText } from './bridge'
import { onLanguage, say, worded, WordsError, type Words } from './i18n'
import { chooseLanguage, languageChoice, type Choice } from './language'
import { notifyEnabled, setNotifyEnabled } from './notify'
import { skillsSection } from './skills'
import { popup } from './popup'
import { quotaSection } from './quota'
import { byId, element } from './ui'

interface SettingsView { settings: engine.WorkerSettings, inventory: claudeinv.Inventory, connector_error?: string }

// 설정 팝업. 작업자·스킬·터미널·앱 상태를 구역으로 나눈다. 터미널(terminal.ts), 환경 점검(setup.ts),
// 토큰(cost.ts), hc(bridge.ts)는 각자 자기 칸을 채우고, 여기서는 구역 전환과 저장하는 작업자 설정을 맡는다.
// 작업자 설정은 기본을 모두 꺼서 가볍게 띄우고, 저장하면 다음에 띄우는 작업자부터 적용된다.
// 동시 작업 수만 프로젝트마다 따로 저장한다.
export function settingsDialog() {
  const quota = quotaSection()
  const pop = popup(byId<HTMLDialogElement>('settings-dialog'), { busy: () => close.disabled, closed: () => { quota.close(); keep() } })
  const open = byId<HTMLButtonElement>('settings')
  const body = byId('settings-body')
  const pick = document.querySelector<HTMLElement>('#settings-dialog [role=tablist]')!
  const status = byId('settings-status')
  const save = byId<HTMLButtonElement>('save-settings')
  const refresh = byId<HTMLButtonElement>('refresh-settings')
  const close = byId<HTMLButtonElement>('close-settings')
  const undo = byId<HTMLButtonElement>('undo-settings')
  const tabs = Array.from(pick.querySelectorAll<HTMLButtonElement>('[data-pane]'))
  const workers = byId('pane-workers')
  const skills = byId('pane-skills')
  close.onclick = () => pop.close()
  let pane = 'workers' // 다시 열면 보던 구역을 보인다
  let view:SettingsView | undefined // 마지막으로 읽은 설정
  let base = '' // 저장된 설정을 그렸을 때의 선택
  let kept: engine.WorkerSettings | undefined // 저장하지 않고 닫은 선택. 다시 열면 이어서 보여 준다.
  const keptCounts = new Map<string, string>() // 프로젝트마다 저장하지 않은 동시 작업 수
  let project = ''
  let current: engine.WorkerSettings | undefined
  let busy = false
  let path = '' // 창을 연 프로젝트. 열려 있는 동안 고른 프로젝트가 바뀌어도 여기에 저장한다.
  let opened = 0
  let saved: number | undefined // 저장된 동시 작업 수. 아직 못 읽었으면 undefined

  const agentPanel = byId('pane-agents')
  const agentStatus = element('p')
  agentStatus.setAttribute('role', 'status')
  const provider = (name: string, title: Words, assign = false) => {
    const label = element('label', undefined, 'agent-choice')
    const select = element('select')
    select.name = name
    if (assign) select.add(say(new Option('', 'auto'), m => m.settings.assigned))
    select.add(new Option('Claude', 'claude'))
    select.add(new Option('Codex', 'codex'))
    label.append(worded('span', title), select)
    return { label, select }
  }
  const chat = provider('chat', m => m.settings.chatAgent)
  const plan = provider('plan', m => m.settings.planAgent)
  const review = provider('review', m => m.settings.reviewAgent)
  const worker = provider('worker', m => m.settings.workerAgent, true)
  const roles = group(m => m.settings.agentRoles, m => m.settings.rolesHint, [chat.label, plan.label, review.label, worker.label])
  const auto = element('input')
  auto.type = 'checkbox'
  auto.name = 'auto_switch'
  const row = element('label', undefined, 'opt')
  row.append(auto, worded('span', m => m.settings.switchOn), worded('small', m => m.settings.switchHint))
  const limits = group(m => m.settings.limit, '', [row])
  agentPanel.append(roles, limits, agentStatus, quota.box)
  let last: agents.Settings | undefined
  let savingAgents: Promise<void> | undefined
  function showAgents(s: agents.Settings) {
    chat.select.value = s.chat
    plan.select.value = s.plan
    review.select.value = s.review
    worker.select.value = s.worker
    auto.checked = s.auto_switch
    last = s
    roles.disabled = limits.disabled = false
  }
  async function loadAgents(request: number) {
    roles.disabled = limits.disabled = true
    say(agentStatus, m => m.settings.loading)
    try {
      await savingAgents
      const next = await AgentSettings()
      if (request !== opened) return
      showAgents(next)
      say(agentStatus, '')
    } catch (err) {
      if (request === opened) say(agentStatus, errorText(err))
    }
  }
  agentPanel.onchange = async () => {
    if (!last || roles.disabled) return
    const request = opened
    const next = { chat: chat.select.value, plan: plan.select.value, review: review.select.value,
      worker: worker.select.value, auto_switch: auto.checked }
    roles.disabled = limits.disabled = true
    say(agentStatus, m => m.saving)
    try {
      savingAgents = SetAgentSettings(next)
      await savingAgents
      if (request !== opened) return
      showAgents(next)
      say(agentStatus, m => m.settings.agentSaved)
    } catch (err) {
      if (request !== opened) return
      showAgents(last)
      say(agentStatus, errorText(err))
    } finally { savingAgents = undefined }
  }

  const count = element('select')
  for (const n of [1, 2, 3, 4]) count.add(say(new Option('', String(n)), m => m.settings.count(n)))
  const countLabel = element('label', undefined, 'count')
  countLabel.append(say(document.createTextNode(''), m => m.settings.max), count)
  const countBox = group(m => m.settings.parallel, m => m.settings.parallelHint, [countLabel])
  const countError = element('p')
  countError.setAttribute('role', 'alert')
  countBox.append(countError)

  // OS 알림: 바로 적용한다(저장 버튼과 무관). 처음 켤 때 운영체제에 Cera 알림을 등록한다.
  const notifyBox = element('input')
  notifyBox.type = 'checkbox'
  const notifyRow = element('label')
  notifyRow.className = 'opt'
  notifyRow.append(notifyBox, worded('span', m => m.settings.notifyOn), worded('small', m => m.settings.notifyHint))
  const notifyError = element('p')
  notifyError.setAttribute('role', 'alert')
  const notifyGroup = group(m => m.settings.notify, '', [notifyRow])
  notifyGroup.append(notifyError)

  // 언어: 고르면 바로 바꾸고 저장한다. 언어 이름은 어느 언어에서도 알아보게 그 언어로 쓴다.
  const languages = element('select')
  languages.id = 'language'
  languages.append(say(new Option('', 'system'), m => m.settings.languageSystem), new Option('한국어', 'ko'), new Option('English', 'en'))
  say(languages, m => m.settings.language, 'aria-label')
  const languageError = element('p')
  languageError.setAttribute('role', 'alert')
  const languageGroup = group(m => m.settings.language, '', [languages])
  languageGroup.append(languageError)
  byId('pane-app').prepend(languageGroup, notifyGroup)
  const showLanguage = () => { languages.value = languageChoice() }
  onLanguage(showLanguage)
  languages.onchange = async () => {
    say(languageError, '')
    try {
      await chooseLanguage(languages.value as Choice)
    } catch (e) {
      showLanguage()
      say(languageError, m => m.settings.languageUnsaved(errorText(e)))
    }
  }
  notifyBox.onchange = async () => {
    say(notifyError, '')
    notifyBox.disabled = true
    try {
      await setNotifyEnabled(notifyBox.checked)
    } catch (e) {
      notifyBox.checked = false
      say(notifyError, m => m.settings.notifyFailed(errorText(e)))
    } finally {
      notifyBox.disabled = false
    }
  }

  // 동기화로 Claude 스킬이 늘거나 줄면 '내 스킬'만 새로 그린다. 저장하지 않은 선택은 그대로 둔다.
  const skillBox = skillsSection(async () => {
    const request = opened
    try {
      const next = await WorkerSettings(path, false)
      if (request === opened && current && !busy) fill(next)
    } catch { /* 설정창을 다시 열면 읽는다 */ }
  })

  const countChanged = () => saved !== undefined && count.value !== String(saved)
  const changed = () => !!current && JSON.stringify(collect()) !== base
  // 저장이 필요한 구역에만 저장 단추를 둔다. 나머지는 바로 적용된다.
  const editing = () => pane === 'workers' || pane === 'skills'
  function controls() {
    save.hidden = status.hidden = !editing()
    refresh.hidden = pane !== 'skills'
    undo.hidden = !editing() || (!changed() && !countChanged())
  }

  function show(name: string) {
    pane = name
    for (const tab of tabs) {
      const on = tab.dataset.pane === name
      tab.setAttribute('aria-selected', String(on))
      byId('pane-' + tab.dataset.pane).hidden = !on
    }
    body.scrollTop = 0
    controls()
  }
  for (const tab of tabs) tab.onclick = () => show(tab.dataset.pane!)

  // 저장하지 않은 선택을 챙긴다. 아직 읽는 중이면 전에 챙긴 것을 그대로 둔다.
  function keep() {
    if (current) kept = changed() ? collect() : undefined
    if (countChanged()) keptCounts.set(path, count.value)
    else if (saved !== undefined) keptCounts.delete(path)
  }

  // 읽은 설정을 그리고, 저장하지 않은 선택이 있으면 그 위에 되살린다.
  function fill(next: SettingsView) {
    keep()
    const before: string[] = view?.settings.allow ?? []
    view = next
    render(next)
    base = JSON.stringify(collect())
    if (kept) {
      // 허용한 명령은 지운 것만 되살린다. 그 사이 새로 허용한 명령을 지우지 않기 위해서다.
      const removed = before.filter(rule => !kept!.allow?.includes(rule))
      const allow = (next.settings.allow ?? []).filter(rule => !removed.includes(rule))
      render({ ...next, settings: { ...kept, allow, known_connectors: next.settings.known_connectors } as engine.WorkerSettings })
      if (changed()) say(status, m => m.settings.unsaved)
    }
    controls()
  }

  undo.onclick = () => {
    kept = undefined
    keptCounts.delete(path)
    if (saved !== undefined) showCount(saved)
    if (view && current) render(view)
    controls()
  }
  body.addEventListener('change', controls)

  function showCount(value?: number) {
    saved = value
    count.value = value === undefined ? '' : String(value)
    count.disabled = value === undefined
  }

  async function loadCount() {
    const request = opened
    showCount()
    say(countError, '')
    try {
      const value = await Concurrency(path)
      if (request !== opened) return
      showCount(value)
      count.value = keptCounts.get(path) ?? count.value
      controls()
    } catch (e) {
      if (request === opened) say(countError, m => m.settings.parallelUnread(errorText(e)))
    }
  }

  // 바꿨을 때만 저장한다. 실패하면 저장된 값으로 되돌린다.
  async function saveCount() {
    say(countError, '')
    if (saved === undefined || count.value === String(saved)) return
    const before = saved
    count.disabled = true
    try {
      showCount(await SetConcurrency(path, Number(count.value)))
    } catch (e) {
      showCount(await Concurrency(path).catch(() => before))
      say(countError, m => m.settings.parallelUnsaved(errorText(e)))
      countBox.scrollIntoView({ block: 'nearest' })
      throw new WordsError(m => m.settings.parallelCheck)
    }
  }

  const short = (s = '') => s.length > 90 ? s.slice(0, 88) + '…' : s

  function check(name: string, value: string, label: Words | string, on: boolean, note?: Words | string, title?: Words | string) {
    const row = element('label')
    row.className = 'opt'
    const box = element('input')
    box.type = 'checkbox'
    box.name = name
    box.value = value
    box.checked = on
    row.append(box, worded('span', label))
    if (note) row.append(worded('small', note))
    if (title) say(row, title, 'title')
    return row
  }

  function group(title: Words, hint: Words | '', rows: HTMLElement[]) {
    const box = element('fieldset')
    box.append(worded('legend', title))
    if (hint) box.append(worded('p', hint))
    if (!rows.length) box.append(worded('p', m => m.none))
    box.append(...rows)
    return box
  }

  function render(view: SettingsView) {
    const ws = view.settings
    const inv = view.inventory
    current = ws
    const has = (list: string[] | undefined, v: string) => (list ?? []).includes(v)
    const all = inv.skills ?? []
    const mine = all.filter(s => s.source !== 'synced')
    const synced = all.filter(s => s.source === 'synced')
    const mcp = inv.mcp ?? []
    const connectorError = view.connector_error
    workers.replaceChildren(
      countBox,
      group(m => m.settings.permission, '', [
        check('auto_mode', '1', 'auto mode', ws.auto_mode, m => m.settings.autoHint),
      ]),
      group(m => m.settings.allowed, m => m.settings.allowedHint, (ws.allow ?? []).map(rule => {
        const row = element('div')
        row.dataset.rule = rule
        const remove = worded('button', m => m.settings.remove)
        remove.type = 'button'
        remove.onclick = () => { row.remove(); controls() }
        row.append(rule + ' ', remove)
        return row
      })),
      group(m => m.settings.tools, '', [
        check('all_tools', '1', m => m.settings.allTools, ws.all_tools, m => m.settings.allToolsHint),
        check('bundled_skills', '1', m => m.settings.bundled, ws.bundled_skills, m => m.settings.bundledHint),
      ]),
    )
    skills.replaceChildren(
      group(m => m.settings.mySkills, m => m.settings.mySkillsHint, mine.map(s => check('skills', s.name, s.name, has(ws.skills, s.name), short(s.description), s.description))),
      skillBox.box,
      group(m => m.settings.claudeSkills, '', synced.map(s => {
        const name = s.name.replace(/^anthropic-skills:/, '')
        return check('skills', s.name, name, has(ws.skills, s.name), short(s.description), s.description)
      })),
      group(m => m.settings.plugins, '', (inv.plugins ?? []).map(p =>
        check('plugins', p.id, p.id, has(ws.plugins, p.id), m => (p.skills ?? []).length ? m.settings.pluginSkills(p.skills.join(', ')) : m.settings.noSkills,
          p.enabled ? '' : m => m.settings.pluginOff))),
      group(m => m.settings.mcp, connectorError ? m => m.settings.connectorsUnread(connectorError) : '', mcp.map(s =>
        check('mcp', s.name, s.name, has(ws.mcp, s.name), m => s.connector ? m.settings.connector : s.source === 'project' ? m.settings.projectServer : m.settings.myServer))),
    )
    say(status, m => m.settings.tokens)
  }

  function collect(): engine.WorkerSettings {
    const on = (name: string) => Array.from(body.querySelectorAll<HTMLInputElement>(`input[name="${name}"]:checked`), i => i.value)
    return {
      auto_mode: on('auto_mode').length > 0,
      all_tools: on('all_tools').length > 0,
      bundled_skills: on('bundled_skills').length > 0,
      skills: on('skills'),
      plugins: on('plugins'),
      mcp: on('mcp'),
      allow: Array.from(body.querySelectorAll<HTMLElement>('[data-rule]'), row => row.dataset.rule!),
      known_connectors: current?.known_connectors,
    } as engine.WorkerSettings
  }

  async function load(fresh: boolean) {
    const request = opened
    busy = true
    save.disabled = refresh.disabled = true
    say(status, m => fresh ? m.settings.checkingMcp : m.settings.loading)
    try {
      const next = await WorkerSettings(path, fresh)
      if (request === opened) fill(next)
    } catch (e) {
      if (request === opened) say(status, () => errorText(e))
    } finally {
      if (request === opened) {
        busy = false
        save.disabled = refresh.disabled = false
      }
    }
  }

  open.onclick = () => {
    if (!pop.open()) return
    opened++
    void loadAgents(opened)
    quota.open()
    path = project
    current = undefined
    workers.replaceChildren(countBox)
    skills.replaceChildren(skillBox.box)
    showLanguage()
    say(languageError, '')
    void notifyEnabled().then(on => { notifyBox.checked = on })
    showCount()
    show(pane)
    void loadCount()
    void load(false)
    skillBox.load()
  }
  refresh.onclick = () => void load(true)
  save.onclick = async () => {
    if (busy) return
    // 작업자 설정을 못 읽었으면 빈 화면을 저장해 기존 설정을 지우지 않는다.
    const chosen = current && collect()
    if (!chosen && saved === undefined) {
      say(status, m => m.settings.nothingToSave)
      return
    }
    const request = opened
    busy = true
    save.disabled = refresh.disabled = close.disabled = undo.disabled = true
    try {
      await saveCount()
      if (chosen) {
        current = await SaveWorkerSettings(chosen)
        base = JSON.stringify(chosen)
        kept = undefined
        if (view) view = { ...view, settings: current }
      }
      say(status, m => chosen ? m.settings.saved : m.settings.savedParallelOnly)
      // 그 사이 다른 구역을 보거나 다시 고쳤으면 닫지 않는다.
      if (chosen) window.setTimeout(() => { if (request === opened && pop.isOpen() && !busy && editing() && undo.hidden) pop.close() }, 700)
    } catch (e) {
      say(status, () => errorText(e))
    } finally {
      busy = false
      save.disabled = refresh.disabled = close.disabled = undo.disabled = false
      controls()
    }
  }

  // 데몬이 끊겨도 환경 점검과 연결 상태는 볼 수 있어야 하므로 앱 안에서는 늘 열 수 있다.
  open.disabled = !('go' in window)
  return (value: string) => { project = value }
}
