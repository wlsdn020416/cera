import { Skills, SyncSkills } from '../wailsjs/go/main/App'
import type { skillshare } from '../wailsjs/go/models'
import { errorText } from './bridge'
import { element } from './ui'

const tools = [['claude', 'Claude'], ['codex', 'Codex'], ['opencode', 'OpenCode']] as const
const states = new Map([['shared', '공유'], ['local', '직접'], ['plugin', '플러그인']])
const actions = new Map([['add', '추가'], ['update', '갱신'], ['remove', '삭제'], ['keep', '그대로 둠']])

// 도구별 스킬 표와 skillshare 동기화. 바뀔 내용을 먼저 보여 주고, 확인하면 그 내용만 동기화한다.
export function skillsSection(synced: () => void) {
  const box = element('fieldset')
  box.className = 'skill-share'
  const hint = element('p', '스킬이 어느 AI 도구에 있는지 보여 줍니다. claude.ai 계정 스킬은 제외합니다.')
  const table = element('div')
  const plan = element('div')
  const message = element('p')
  message.setAttribute('role', 'status')
  const review = element('button', '바뀔 내용 확인')
  const apply = element('button', '이대로 동기화')
  const cancel = element('button', '취소')
  review.type = apply.type = cancel.type = 'button'
  apply.className = 'cyan'
  const buttons = element('div')
  buttons.className = 'skill-buttons'
  buttons.append(review, cancel, apply)
  box.append(element('legend', '스킬 공유'), hint, table, plan, message, buttons)

  let view: skillshare.View | undefined
  let request = 0
  let syncing = false

  const toolName = (id: string) => tools.find(([key]) => key === id)?.[1] ?? id

  function showTable() {
    const skills = view?.skills ?? []
    if (!skills.length) {
      table.replaceChildren(element('p', '설치된 스킬이 없습니다.'))
      return
    }
    const grid = element('table')
    const head = element('tr')
    for (const text of ['스킬', ...tools.map(t => t[1])]) {
      const th = element('th', text)
      th.scope = 'col'
      head.append(th)
    }
    grid.append(head)
    for (const skill of skills) {
      const row = element('tr')
      const name = element('th', skill.name)
      name.scope = 'row'
      row.append(name)
      for (const [id] of tools) {
        const state = skill.in[id]
        const cell = element('td', states.get(state) ?? '없음')
        cell.dataset.state = state || 'none'
        row.append(cell)
      }
      grid.append(row)
    }
    table.replaceChildren(grid)
  }

  // reviewing이면 바뀔 내용과 [이대로 동기화]를 보여 준다.
  function show(reviewing: boolean, text = '') {
    plan.replaceChildren()
    const changes = view?.changes ?? []
    const real = changes.filter(c => c.action !== 'keep')
    review.hidden = !view?.configured || reviewing
    review.disabled = apply.disabled = cancel.disabled = syncing
    cancel.hidden = !reviewing
    apply.hidden = !reviewing || !real.length
    if (reviewing) {
      const list = element('ul')
      // 스킬별로 묶고, 놓치면 안 되는 삭제를 맨 위에 둔다.
      const groups = new Map<string, { action: string, name: string, targets: string[] }>()
      for (const c of changes) {
        const key = c.action + '/' + c.name
        const group = groups.get(key) ?? { action: c.action, name: c.name, targets: [] }
        group.targets.push(toolName(c.target))
        groups.set(key, group)
      }
      const order = ['remove', 'update', 'add', 'keep']
      for (const g of [...groups.values()].sort((a, b) => order.indexOf(a.action) - order.indexOf(b.action))) {
        const item = element('li', `${actions.get(g.action) ?? g.action} · ${g.name} → ${g.targets.join(', ')}`)
        item.dataset.action = g.action
        list.append(item)
      }
      if (changes.length) plan.append(list)
    }
    if (text) message.textContent = text
    else if (!view) message.textContent = ''
    else if (view.error) message.textContent = 'skillshare를 읽지 못했습니다 · ' + view.error
    else if (!view.installed) message.textContent = '동기화하려면 [앱 상태·알림]의 [환경 점검]에서 skillshare를 설정하세요.'
    else if (!view.configured) message.textContent = '[앱 상태·알림]의 [환경 점검]에서 skillshare를 초기화하면 여기서 동기화할 수 있습니다.'
    else if (reviewing && !real.length) message.textContent = '바뀔 내용이 없습니다.'
    else if (reviewing) message.textContent = '이 컴퓨터의 모든 프로젝트에 적용됩니다. 직접 둔 폴더는 덮어쓰지 않습니다.'
    else message.textContent = real.length ? `동기화할 내용이 ${real.length}건 있습니다.` : '모두 동기화되어 있습니다.'
  }

  async function load(reviewing = false) {
    if (syncing) return
    const mine = ++request
    review.disabled = apply.disabled = true
    message.textContent = '스킬을 확인하는 중…'
    try {
      const next = await Skills()
      if (mine !== request) return
      view = next
      showTable()
      show(reviewing && next.configured && !next.error)
    } catch (e) {
      if (mine === request) show(false, '스킬을 읽지 못했습니다 · ' + errorText(e))
    }
  }

  review.onclick = () => void load(true)
  cancel.onclick = () => show(false)
  apply.onclick = async () => {
    if (!view || syncing) return
    const mine = ++request
    syncing = true
    show(true, '동기화하는 중…')
    try {
      const next = await SyncSkills(view.key)
      syncing = false
      if (mine !== request) return
      view = next
      showTable()
      show(false, next.warnings.length ? '동기화했습니다. 확인할 내용: ' + next.warnings.join(' / ') : '동기화했습니다.')
      synced()
    } catch (e) {
      syncing = false
      if (mine === request) show(false, '동기화하지 못했습니다 · ' + errorText(e))
    }
  }

  return { box, load: () => void load() }
}
