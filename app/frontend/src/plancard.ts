import { engine, type store } from '../wailsjs/go/models'
import { element } from './ui'

// 저장된 값(base)과 화면 값을 비교해 저장할 것이 남았는지 안다.
interface Field {
  key: 'title' | 'check' | 'spec' | 'size' | 'agent' | 'depends_on'
  base: string
  get(): string
  set(value: string): void
}

export interface PlanCard {
  id: number
  node: HTMLElement
  dirty(): boolean
  /** 저장할 것이 남은 칸만 담은 변경. settle로 결과를 알린다. */
  edit(): { edit: engine.PlanEdit, settle(): void }
  update(tasks: store.TaskRow[], force: boolean): void
  lock(locked: boolean): void
}

const lines = (text: string) => text.replace(/\r\n?/g, '\n')

function labeled(text: string, input: HTMLElement) {
  const label = element('label')
  label.append(element('span', text), input)
  return label
}

// 초안 작업 하나를 고치는 칸. changed는 저장할 것이 생겼을 때, 나머지는 단추를 눌렀을 때 부른다.
export function planCard(id: number, on: { changed(): void, remove(): void, merge(other: number): void }): PlanCard {
  const node = element('li')
  const heading = element('strong')
  const title = element('input')
  const spec = element('textarea')
  spec.rows = 5
  spec.spellcheck = title.spellcheck = false
  const size = element('select')
  size.append(new Option('작음', 'small'), new Option('보통', 'medium'), new Option('큼', 'large'))
  const agent = element('select')
  agent.append(new Option('claude', 'claude'), new Option('codex', 'codex'))
  const deps = element('fieldset')
  const depList = element('div')
  deps.append(element('legend', '먼저 끝나야 하는 작업'), depList)
  const check = element('textarea')
  check.rows = 1
  check.className = 'check-cmd'
  check.spellcheck = false
  check.placeholder = '검사 없음 · 자동 병합 대상에서 제외됩니다'
  const scope = element('small')
  const other = element('select')
  other.setAttribute('aria-label', '합칠 작업')
  const merge = element('button', '합치기')
  merge.title = '고른 작업을 이 작업에 합칩니다. 작업자와 크기는 이 작업의 것을 씁니다'
  const remove = element('button', '작업 빼기', 'remove')
  const row = element('div', undefined, 'plan-row')
  row.append(labeled('크기', size), labeled('작업자', agent))
  const tools = element('div', undefined, 'plan-row')
  tools.append(other, merge, remove)
  node.append(heading, labeled('제목', title), labeled('지시', spec), row, deps, scope, labeled("검사 명령 · 실행 전 내용을 확인하세요", check), tools)

  const boxes = () => Array.from(depList.querySelectorAll('input'))
  const input = (key: Field['key'], el: HTMLInputElement | HTMLTextAreaElement | HTMLSelectElement): Field =>
    ({ key, base: '', get: () => el.value, set: value => { el.value = value } })
  const depField: Field = {
    key: 'depends_on', base: '[]',
    get: () => JSON.stringify(boxes().filter(b => b.checked).map(b => Number(b.value)).sort((a, b) => a - b)),
    set(value) {
      const ids: number[] = JSON.parse(value)
      for (const box of boxes()) box.checked = ids.includes(Number(box.value))
    },
  }
  const fields = [input('title', title), input('spec', spec), input('check', check), input('size', size), input('agent', agent), depField]
  const dirty = (field: Field) => field.get() !== field.base

  let locked = false
  let depKey = ''
  let alone = false
  let sure = false

  function controls() {
    for (const el of [title, spec, check]) el.readOnly = locked
    size.disabled = agent.disabled = deps.disabled = locked
    tools.hidden = alone // 작업은 하나 이상 남아야 한다
    other.disabled = locked || alone
    merge.disabled = locked || !other.value
    remove.disabled = locked || alone
    remove.textContent = sure ? '정말 빼기' : '작업 빼기'
  }

  for (const el of [title, spec, check, size, agent, deps]) el.addEventListener('change', on.changed)
  other.onchange = controls
  merge.onclick = () => { if (other.value) on.merge(Number(other.value)) }
  // 되돌릴 수 없으므로 한 번 더 눌러야 뺀다.
  remove.onclick = () => {
    if (sure) on.remove()
    sure = !sure
    controls()
  }
  remove.onblur = () => { sure = false; controls() }

  return {
    id, node,
    dirty: () => fields.some(dirty),
    edit() {
      const sent = fields.filter(dirty).map(field => ({ field, value: field.get() }))
      const change: Record<string, unknown> = { op: 'update', task: id }
      for (const { field, value } of sent) change[field.key] = field === depField ? JSON.parse(value) : value
      return {
        edit: engine.PlanEdit.createFrom(change),
        // 보낸 뒤 더 고치지 않은 칸은 저장된 값을 따르게 한다(성공이면 새 값, 실패면 이전 값).
        settle() {
          for (const { field, value } of sent) if (field.get() === value) field.base = value
        },
      }
    },
    update(tasks, force) {
      const index = tasks.findIndex(t => t.id === id)
      const task = tasks[index]
      const others = tasks.filter(t => t.id !== id)
      // 선행 작업 목록을 다시 그리기 전에, 아직 저장하지 않아 남겨 둘 칸을 정한다.
      const kept = new Set(force ? [] : fields.filter(dirty))
      heading.textContent = '작업 ' + (index + 1)
      alone = !others.length
      deps.hidden = alone

      const names = others.map(t => [t.id, (tasks.indexOf(t) + 1) + '. ' + t.title] as const)
      const key = JSON.stringify(names)
      if (key !== depKey) {
        depKey = key
        const checked = depField.get()
        const focused = boxes().find(b => b === document.activeElement)?.value
        depList.replaceChildren(...names.map(([value, name]) => {
          const label = element('label')
          const box = element('input')
          box.type = 'checkbox'
          box.value = String(value)
          label.append(box, element('span', name))
          return label
        }))
        depField.set(checked)
        if (focused) boxes().find(b => b.value === focused)?.focus()
        const picked = other.value
        other.replaceChildren(new Option('합칠 작업 고르기', ''), ...names.map(([value, name]) => new Option(name, String(value))))
        other.value = others.some(t => String(t.id) === picked) ? picked : ''
      }

      const saved: Record<Field['key'], string> = {
        title: task.title, check: lines(task.check ?? ''), spec: lines(task.spec ?? ''), size: task.size, agent: task.agent,
        depends_on: JSON.stringify([...(task.depends_on ?? [])].sort((a, b) => a - b)),
      }
      for (const field of fields) {
        field.base = saved[field.key]
        if (kept.has(field)) continue
        if (dirty(field)) field.set(field.base)
        // 목록에 없는 값(직접 등록한 작업자 등)은 화면이 나타낼 수 있는 값을 기준으로 삼는다.
        field.base = field.get()
      }
      spec.placeholder = task.spec === undefined ? '저장된 지시를 여기에 보여 줄 수 없습니다. 적으면 새 지시로 바뀝니다.' : ''
      scope.textContent = task.scope?.length ? '바꿀 파일: ' + task.scope.join(', ') : '파일 범위 미지정 · 직접 승인 필요'
      controls()
    },
    lock(value) {
      locked = value
      if (value) sure = false
      controls()
    },
  }
}
