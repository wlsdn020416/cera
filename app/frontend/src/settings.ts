import { SaveWorkerSettings, WorkerSettings } from '../wailsjs/go/main/App'
import type { claudeinv, engine } from '../wailsjs/go/models'
import { errorText } from './bridge'
import { byId, element } from './ui'

// 작업자 설정창: auto mode, 도구, 스킬·플러그인·MCP를 체크박스로 켜고 끈다.
// 기본은 모두 꺼서 작업자를 가볍게 띄운다. 저장하면 다음에 띄우는 작업자부터 적용된다.
export function settingsDialog() {
  const dialog = byId<HTMLDialogElement>('settings-dialog')
  const open = byId<HTMLButtonElement>('settings')
  const body = byId('settings-body')
  const status = byId('settings-status')
  const save = byId<HTMLButtonElement>('save-settings')
  const refresh = byId<HTMLButtonElement>('refresh-settings')
  byId<HTMLButtonElement>('close-settings').onclick = () => dialog.close()
  let project = ''
  let current: engine.WorkerSettings | undefined
  let busy = false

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

  function render(view: { settings: engine.WorkerSettings, inventory: claudeinv.Inventory, connector_error?: string }) {
    const ws = view.settings
    const inv = view.inventory
    current = ws
    const has = (list: string[] | undefined, v: string) => (list ?? []).includes(v)
    const skills = inv.skills ?? []
    const mine = skills.filter(s => s.source !== 'synced')
    const synced = skills.filter(s => s.source === 'synced')
    const mcp = inv.mcp ?? []
    body.replaceChildren(
      group('권한', '', [
        check('auto_mode', '1', 'auto mode', ws.auto_mode, '허락을 묻는 창을 Claude가 판단해 넘깁니다. 끄면 파일 편집과 미리 허용한 명령(검사·커밋·보고)만 묻지 않습니다.'),
      ]),
      group('도구', '', [
        check('all_tools', '1', '모든 도구', ws.all_tools, '웹 검색, 하위 에이전트, 할 일 목록 등. 끄면 파일 읽기·편집·셸만 줍니다(약 7k 토큰 절약).'),
        check('bundled_skills', '1', 'Claude Code 기본 스킬', ws.bundled_skills, '코드 리뷰, 간소화 등 Claude Code에 들어 있는 스킬.'),
      ]),
      group('내 스킬', '~/.claude/skills와 프로젝트 .claude/skills', mine.map(s => check('skills', s.name, s.name, has(ws.skills, s.name), short(s.description), s.description))),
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
      known_connectors: current?.known_connectors,
    } as engine.WorkerSettings
  }

  async function load(fresh: boolean) {
    busy = true
    save.disabled = refresh.disabled = true
    status.textContent = fresh ? 'MCP 서버를 다시 확인하는 중… (몇 초 걸립니다)' : '불러오는 중…'
    try {
      render(await WorkerSettings(project, fresh))
    } catch (e) {
      status.textContent = errorText(e)
    } finally {
      busy = false
      save.disabled = refresh.disabled = false
    }
  }

  open.onclick = () => {
    body.replaceChildren()
    dialog.showModal()
    void load(false)
  }
  refresh.onclick = () => void load(true)
  dialog.oncancel = e => { if (busy) e.preventDefault() }
  save.onclick = async () => {
    if (busy) return
    busy = true
    save.disabled = true
    try {
      current = await SaveWorkerSettings(collect())
      status.textContent = '저장했습니다. 다음에 띄우는 작업자부터 적용됩니다.'
      window.setTimeout(() => { if (dialog.open && !busy) dialog.close() }, 700)
    } catch (e) {
      status.textContent = errorText(e)
    } finally {
      busy = false
      save.disabled = false
    }
  }

  return (value: string) => {
    project = value
    open.disabled = false
  }
}
