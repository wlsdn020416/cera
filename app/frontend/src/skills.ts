import { Skills, SyncSkills } from '../wailsjs/go/main/App'
import type { skillshare } from '../wailsjs/go/models'
import { errorText } from './bridge'
import { lookup, say, worded, type Words } from './i18n'
import { element } from './ui'

const tools = [['claude', 'Claude'], ['codex', 'Codex'], ['opencode', 'OpenCode']] as const

// 도구별 스킬 표와 skillshare 동기화. 바뀔 내용을 먼저 보여 주고, 확인하면 그 내용만 동기화한다.
export function skillsSection(synced: () => void) {
  const box = element('fieldset')
  box.className = 'skill-share'
  const hint = worded('p', m => m.skills.hint)
  const table = element('div')
  const plan = element('div')
  const message = element('p')
  message.setAttribute('role', 'status')
  const review = worded('button', m => m.skills.review)
  const apply = worded('button', m => m.skills.apply)
  const cancel = worded('button', m => m.skills.cancel)
  review.type = apply.type = cancel.type = 'button'
  apply.className = 'cyan'
  const buttons = element('div')
  buttons.className = 'skill-buttons'
  buttons.append(review, cancel, apply)
  box.append(worded('legend', m => m.skills.title), hint, table, plan, message, buttons)

  let view: skillshare.View | undefined
  let request = 0
  let syncing = false

  const toolName = (id: string) => tools.find(([key]) => key === id)?.[1] ?? id

  function showTable() {
    const skills = view?.skills ?? []
    if (!skills.length) {
      table.replaceChildren(worded('p', m => m.skills.empty))
      return
    }
    const grid = element('table')
    const head = element('tr')
    for (const text of [(m => m.skills.skill) as Words, ...tools.map(t => t[1])]) {
      const th = worded('th', text)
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
        const cell = worded('td', m => lookup(m.skills.states, state) ?? m.none)
        cell.dataset.state = state || 'none'
        row.append(cell)
      }
      grid.append(row)
    }
    table.replaceChildren(grid)
  }

  // reviewing이면 바뀔 내용과 [이대로 동기화]를 보여 준다.
  function show(reviewing: boolean, text?: Words) {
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
        const item = worded('li', m => `${lookup(m.skills.actions, g.action) ?? g.action} · ${g.name} → ${g.targets.join(', ')}`)
        item.dataset.action = g.action
        list.append(item)
      }
      if (changes.length) plan.append(list)
    }
    const now = view
    say(message, text ?? (!now ? '' : m => {
      if (now.error) return m.skills.shareUnread(now.error)
      if (!now.installed) return m.skills.install
      if (!now.configured) return m.skills.init
      if (reviewing) return real.length ? m.skills.scope : m.skills.noChanges
      return real.length ? m.skills.changes(real.length) : m.skills.synced
    }))
  }

  async function load(reviewing = false) {
    if (syncing) return
    const mine = ++request
    review.disabled = apply.disabled = true
    say(message, m => m.skills.checking)
    try {
      const next = await Skills()
      if (mine !== request) return
      view = next
      showTable()
      show(reviewing && next.configured && !next.error)
    } catch (e) {
      if (mine === request) show(false, m => m.skills.unread(errorText(e)))
    }
  }

  review.onclick = () => void load(true)
  cancel.onclick = () => show(false)
  apply.onclick = async () => {
    if (!view || syncing) return
    const mine = ++request
    syncing = true
    show(true, m => m.skills.syncing)
    try {
      const next = await SyncSkills(view.key)
      syncing = false
      if (mine !== request) return
      view = next
      showTable()
      show(false, m => next.warnings.length ? m.skills.doneWith(next.warnings.join(' / ')) : m.skills.done)
      synced()
    } catch (e) {
      syncing = false
      if (mine === request) show(false, m => m.skills.failed(errorText(e)))
    }
  }

  return { box, load: () => void load() }
}
