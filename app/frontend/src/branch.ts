import { Branches } from '../wailsjs/go/main/App'
import { engine, type daemon } from '../wailsjs/go/models'
import { errorText } from './bridge'
import { targetBranch } from './state'
import { element } from './ui'

type Mode = 'current' | 'existing' | 'new'

// 초안 하나의 선택. 데몬이 준 목록(view)은 다시 읽어도 사람이 고른 값은 그대로 둔다.
interface Pick {
  mode: Mode
  name: string // 고른 기존 브랜치
  fresh?: string // 고친 새 브랜치 이름. 없으면 데몬의 제안을 따른다
  view?: engine.BranchView
  error: string
  stale: boolean
  request: number
}

/** 합칠 브랜치 한 줄. 초안이면 고르는 칸이고, 시작한 실행이면 이름만 보인다. */
export interface BranchField {
  node: HTMLElement
  draw(path: string, run: daemon.RunView, locked: boolean): void
}

// 초안마다 고른 합칠 브랜치. 대화의 카드와 계획 창이 같은 값을 쓰고, 프로젝트를 바꿨다 돌아와도 남는다.
// changed는 고른 값이나 목록이 바뀌었을 때 부른다. 화면은 받은 쪽이 다시 그린다.
export function branchPicks(changed: () => void) {
  const picks = new Map<string, Pick>()
  const keyOf = (path: string, run: number) => path + '|' + run

  function of(path: string, run: number) {
    const key = keyOf(path, run)
    let pick = picks.get(key)
    if (!pick) picks.set(key, pick = { mode: 'current', name: '', error: '', stale: true, request: 0 })
    return pick
  }

  const newName = (pick: Pick) => pick.fresh ?? pick.view?.suggested ?? ''

  async function load(path: string, run: number) {
    const pick = of(path, run)
    const request = ++pick.request
    pick.stale = false
    try {
      const view = await Branches(path, run)
      if (request !== pick.request) return
      pick.view = view
      pick.error = ''
    } catch (e) {
      if (request !== pick.request) return
      pick.error = errorText(e)
    }
    changed()
  }

  function options(pick: Pick): [string, string][] {
    const { view } = pick
    const now = view?.current ? '지금 브랜치 · ' + view.current
      : view?.detached ? '지금 브랜치 없음 · 분리된 HEAD ' + view.commit.slice(0, 8) : '지금 브랜치'
    const names = (view?.branches ?? []).map(b => b.name)
    const list: [string, string][] = [['current', now], ['new', '새 브랜치 만들기']]
    for (const name of names) if (name !== view?.current || name === pick.name) list.push(['=' + name, name])
    // 고른 뒤 없어진 브랜치도 말없이 다른 값으로 바꾸지 않는다.
    if (pick.name && !names.includes(pick.name)) list.push(['=' + pick.name, pick.name + ' · 없는 브랜치'])
    return list
  }

  function hint(pick: Pick) {
    const { view } = pick
    if (pick.error) return '브랜치 목록을 읽지 못했습니다 · ' + pick.error
    if (pick.mode === 'new' && view?.current) return '지금 브랜치 ' + view.current + '에서 만듭니다.'
    if (pick.mode === 'new' && view?.detached) return '지금 커밋 ' + view.commit.slice(0, 8) + '에서 만듭니다.'
    if (pick.mode === 'current' && view?.detached) return '합칠 때 체크아웃된 브랜치에 합칩니다.'
    return ''
  }

  function field(): BranchField {
    const node = element('div', undefined, 'branch')
    const label = element('label')
    const select = element('select')
    label.append(element('span', '합칠 브랜치'), select)
    const input = element('input')
    input.spellcheck = false
    input.autocomplete = 'off'
    input.setAttribute('autocapitalize', 'off')
    input.setAttribute('aria-label', '새 브랜치 이름')
    const note = element('small')
    const fixed = element('p')
    node.append(label, input, note, fixed)
    let pick: Pick | undefined
    let drawn = ''

    select.onchange = () => {
      if (!pick) return
      const { value } = select
      pick.mode = value === 'current' || value === 'new' ? value : 'existing'
      pick.name = pick.mode === 'existing' ? value.slice(1) : ''
      changed()
    }
    input.oninput = () => {
      if (!pick) return
      pick.fresh = input.value
      changed()
    }

    return {
      node,
      draw(path, run, locked) {
        const draft = run.state === 'draft'
        const target = targetBranch(run)
        label.hidden = !draft
        fixed.hidden = draft
        node.hidden = !draft && (!target || !!run.landed_commit || run.state === 'cancelled')
        if (!draft) {
          pick = undefined
          input.hidden = note.hidden = true
          fixed.textContent = fixed.title = '합칠 브랜치 · ' + target
          return
        }
        pick = of(path, run.id)
        const list = options(pick)
        // 바뀌지 않았으면 다시 만들지 않아 펼친 목록이 닫히지 않는다.
        const key = JSON.stringify(list)
        if (key !== drawn) {
          drawn = key
          select.replaceChildren(...list.map(([value, text]) => new Option(text, value)))
        }
        select.value = pick.mode === 'existing' ? '=' + pick.name : pick.mode
        select.title = select.selectedOptions[0]?.text ?? ''
        select.disabled = locked
        input.hidden = pick.mode !== 'new'
        input.readOnly = locked
        const name = newName(pick)
        if (input.value !== name) input.value = name // 같으면 건드리지 않아 커서가 남는다
        input.title = name
        note.textContent = note.title = hint(pick)
        note.hidden = !note.textContent
      },
    }
  }

  return {
    field,
    /** 화면에 보이는 선택. 지금 브랜치 이름도 보인 그대로 보낸다. */
    choice(path: string, run: number) {
      const pick = of(path, run)
      return engine.BranchChoice.createFrom({
        mode: pick.mode,
        name: pick.mode === 'new' ? newName(pick) : pick.name,
        current: pick.view?.current ?? '',
      })
    },
    /** 아직 읽지 않았거나 낡은 목록을 읽는다. */
    ensure(path: string, run: number) { if (of(path, run).stale) void load(path, run) },
    /** 브랜치가 바뀌었을 수 있다. 화면에 보일 때 다시 읽는다. */
    expire(path: string) {
      for (const [key, pick] of picks) if (key.startsWith(path + '|')) pick.stale = true
    },
  }
}

export type BranchPicks = ReturnType<typeof branchPicks>
