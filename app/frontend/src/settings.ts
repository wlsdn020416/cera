import { Concurrency, SaveWorkerSettings, SetConcurrency, WorkerSettings } from '../wailsjs/go/main/App'
import type { claudeinv, engine } from '../wailsjs/go/models'
import { errorText } from './bridge'
import { notifyEnabled, setNotifyEnabled } from './notify'
import { skillsSection } from './skills'
import { popup } from './popup'
import { byId, element } from './ui'

interface SettingsView { settings: engine.WorkerSettings, inventory: claudeinv.Inventory, connector_error?: string }

// 설정 팝업. 작업자·스킬·터미널·앱 상태를 구역으로 나눈다. 터미널(terminal.ts), 환경 점검(setup.ts),
// 토큰(cost.ts), hc(bridge.ts)는 각자 자기 칸을 채우고, 여기서는 구역 전환과 저장하는 작업자 설정을 맡는다.
// 작업자 설정은 기본을 모두 꺼서 가볍게 띄우고, 저장하면 다음에 띄우는 작업자부터 적용된다.
// 동시 작업 수만 프로젝트마다 따로 저장한다.
export function settingsDialog() {
  const pop = popup(byId<HTMLDialogElement>('settings-dialog'), { busy: () => close.disabled, closed: keep })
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

  const count = element('select')
  for (const n of ['1', '2', '3', '4']) count.add(new Option(n + '개', n))
  const countLabel = element('label', '동시에 일하는 작업자', 'count')
  countLabel.append(count)
  const countBox = group('동시 작업 수', '이 프로젝트에서 한꺼번에 맡기는 작업 수입니다(기본 2개). 줄여도 이미 일하는 작업자는 멈추지 않습니다.', [countLabel])
  const countError = element('p')
  countError.setAttribute('role', 'alert')
  countBox.append(countError)

  // OS 알림: 바로 적용한다(저장 버튼과 무관). 처음 켤 때 운영체제에 Cera 알림을 등록한다.
  const notifyBox = element('input')
  notifyBox.type = 'checkbox'
  const notifyRow = element('label')
  notifyRow.className = 'opt'
  notifyRow.append(notifyBox, element('span', 'OS 알림 받기'), element('small', '창을 보고 있지 않을 때, 작업자가 답을 기다리거나 확인이 필요하거나 실행이 끝나면 알려 줍니다. 처음 켜면 운영체제에 Cera 알림을 등록합니다(Windows는 현재 사용자 레지스트리).'))
  const notifyError = element('p')
  notifyError.setAttribute('role', 'alert')
  const notifyGroup = group('알림', '', [notifyRow])
  notifyGroup.append(notifyError)
  byId('pane-app').prepend(notifyGroup)
  notifyBox.onchange = async () => {
    notifyError.textContent = ''
    notifyBox.disabled = true
    try {
      await setNotifyEnabled(notifyBox.checked)
    } catch (e) {
      notifyBox.checked = false
      notifyError.textContent = '알림을 켜지 못했습니다 · ' + errorText(e)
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
      if (changed()) status.textContent = '저장하지 않은 선택을 이어서 보여 줍니다.'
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
    countError.textContent = ''
    try {
      const value = await Concurrency(path)
      if (request !== opened) return
      showCount(value)
      count.value = keptCounts.get(path) ?? count.value
      controls()
    } catch (e) {
      if (request === opened) countError.textContent = '동시 작업 수를 읽지 못했습니다 · ' + errorText(e)
    }
  }

  // 바꿨을 때만 저장한다. 실패하면 저장된 값으로 되돌린다.
  async function saveCount() {
    countError.textContent = ''
    if (saved === undefined || count.value === String(saved)) return
    const before = saved
    count.disabled = true
    try {
      showCount(await SetConcurrency(path, Number(count.value)))
    } catch (e) {
      showCount(await Concurrency(path).catch(() => before))
      countError.textContent = '동시 작업 수를 저장하지 못했습니다 · ' + errorText(e)
      countBox.scrollIntoView({ block: 'nearest' })
      throw new Error('저장하지 못했습니다. 동시 작업 수를 확인하세요.')
    }
  }

  const short = (s = '') => s.length > 90 ? s.slice(0, 88) + '…' : s

  function check(name: string, value: string, label: string, on: boolean, note?: string, title?: string) {
    const row = element('label')
    row.className = 'opt'
    const box = element('input')
    box.type = 'checkbox'
    box.name = name
    box.value = value
    box.checked = on
    const text = element('span', label)
    row.append(box, text)
    if (note) row.append(element('small', note))
    if (title) row.title = title
    return row
  }

  function group(title: string, hint: string, rows: HTMLElement[]) {
    const box = element('fieldset')
    const legend = element('legend', title)
    box.append(legend)
    if (hint) box.append(element('p', hint))
    if (!rows.length) box.append(element('p', '없음'))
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
    workers.replaceChildren(
      countBox,
      group('권한', '', [
        check('auto_mode', '1', 'auto mode', ws.auto_mode, '허락을 묻는 창을 Claude가 판단해 넘깁니다. 끄면 파일 편집과 미리 허용한 명령(검사·커밋·보고)만 묻지 않습니다.'),
      ]),
      group('항상 허용한 명령', '모든 프로젝트의 Claude 작업자에 적용됩니다. 지운 뒤 저장하세요.', (ws.allow ?? []).map(rule => {
        const row = element('div')
        row.dataset.rule = rule
        const remove = element('button', '지우기')
        remove.type = 'button'
        remove.onclick = () => { row.remove(); controls() }
        row.append(rule + ' ', remove)
        return row
      })),
      group('도구', '', [
        check('all_tools', '1', '모든 도구', ws.all_tools, '웹 검색, 하위 에이전트, 할 일 목록 등. 끄면 파일 읽기·편집·셸만 줍니다(약 7k 토큰 절약).'),
        check('bundled_skills', '1', 'Claude Code 기본 스킬', ws.bundled_skills, '코드 리뷰, 간소화 등 Claude Code에 들어 있는 스킬.'),
      ]),
    )
    skills.replaceChildren(
      group('내 스킬', '~/.claude/skills와 프로젝트 .claude/skills', mine.map(s => check('skills', s.name, s.name, has(ws.skills, s.name), short(s.description), s.description))),
      skillBox.box,
      group('claude.ai 스킬', 'claude.ai 계정에서 동기화된 스킬', synced.map(s => {
        const name = s.name.replace(/^anthropic-skills:/, '')
        return check('skills', s.name, name, has(ws.skills, s.name), short(s.description), s.description)
      })),
      group('플러그인', '플러그인 스킬은 플러그인 단위로만 켜고 끕니다.', (inv.plugins ?? []).map(p =>
        check('plugins', p.id, p.id, has(ws.plugins, p.id), (p.skills ?? []).length ? '스킬: ' + p.skills.join(', ') : '스킬 없음', p.enabled ? '' : '내 Claude 설정에서는 꺼져 있습니다'))),
      group('MCP 서버', view.connector_error ? 'claude.ai 커넥터 목록을 못 읽었습니다: ' + view.connector_error : '', mcp.map(m =>
        check('mcp', m.name, m.name, has(ws.mcp, m.name), m.connector ? 'claude.ai 커넥터' : m.source === 'project' ? '프로젝트 서버' : '내 서버'))),
    )
    status.textContent = '켤수록 작업자가 매번 읽는 기본 토큰이 늘어납니다. 모두 끄면 약 12k, 모두 켜면 약 30k.'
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
    status.textContent = fresh ? 'MCP 서버를 다시 확인하는 중… (몇 초 걸립니다)' : '불러오는 중…'
    try {
      const next = await WorkerSettings(path, fresh)
      if (request === opened) fill(next)
    } catch (e) {
      if (request === opened) status.textContent = errorText(e)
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
    path = project
    current = undefined
    workers.replaceChildren(countBox)
    skills.replaceChildren(skillBox.box)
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
      status.textContent = '설정을 읽지 못해 저장할 것이 없습니다.'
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
      status.textContent = chosen ? '저장했습니다. 다음에 띄우는 작업자부터 적용됩니다.'
        : '동시 작업 수만 저장했습니다. 작업자 설정은 읽지 못해 그대로 두었습니다.'
      // 그 사이 다른 구역을 보거나 다시 고쳤으면 닫지 않는다.
      if (chosen) window.setTimeout(() => { if (request === opened && pop.isOpen() && !busy && editing() && undo.hidden) pop.close() }, 700)
    } catch (e) {
      status.textContent = errorText(e)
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
