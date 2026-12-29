import type { BranchPicks } from './branch'
import { errorText } from './bridge'
import { say, type Words } from './i18n'
import { isFinished, landLabel, targetBranch, type Action, type CardModel } from './state'
import { arrange, branchButton, element } from './ui'

/** 대화에 놓는 카드. live면 아직 할 일이 있고, done이면 끝난 실행의 결과만 남은 카드다. */
export interface Placed { id: string, node: HTMLElement, live: boolean, done?: boolean }

interface View { node: HTMLElement, model: CardModel, busy: boolean, error: Words | '', draw(): void }

// 실행과 작업 카드: 제목 한 줄, 상태 한 줄, 버튼. 버튼이 하는 일은 act가 정하고 실패는 카드에 보인다.
// 실행 카드에는 합칠 브랜치도 보이고, 초안이면 그 자리에서 고른다.
export function cardViews(act: (card: CardModel, action: Action) => Promise<void> | void, branches: BranchPicks) {
  const views = new Map<string, View>()
  let ready = false
  let project = ''

  function create(first: CardModel): View {
    const node = element('section', undefined, 'card')
    node.tabIndex = -1
    node.dataset.card = first.key
    const title = element('h3')
    const status = element('p', undefined, 'card-status')
    const alert = element('p', undefined, 'card-error')
    alert.setAttribute('role', 'alert')
    const actions = element('div', undefined, 'card-actions')
    const branch = first.kind === 'run' ? branches.field() : undefined
    node.append(title, status, ...(branch ? [branch.node] : []), alert, actions)
    const buttons = new Map<Action, HTMLButtonElement>()
    const view: View = { node, model: first, busy: false, error: '', draw }

    async function press(action: Action) {
      if (view.busy || !ready) return
      view.busy = true
      view.error = ''
      try {
        const work = act(view.model, action)
        if (work) draw() // 팝업만 여는 버튼은 끄지 않아야 닫은 뒤 초점이 돌아온다
        await work
      } catch (e) {
        view.error = () => errorText(e)
      } finally {
        view.busy = false
        draw()
      }
    }

    function draw() {
      const { model } = view
      const active = node.contains(document.activeElement)
      node.dataset.state = model.state
      for (const slot of ['text', 'title'] as const) {
        say(title, () => model.title, slot)
        say(status, () => model.status, slot)
      }
      branch?.draw(project, model.run, view.busy)
      say(alert, view.error)
      actions.hidden = !model.actions.length
      // 버튼을 새로 만들지 않아 다시 그려도 초점이 남는다.
      arrange(actions, model.actions.map(action => {
        const { name, main } = action
        let button = buttons.get(name)
        if (!button) {
          buttons.set(name, button = element('button'))
          button.dataset.action = name
          button.onclick = () => void press(name)
        }
        if (name === 'land') branchButton(button, landLabel, targetBranch(model.run))
        else say(button, () => action.label)
        button.classList.toggle('cyan', !!main)
        button.disabled = view.busy || !ready
        return button
      }))
      const now = document.activeElement
      if (active && (!node.contains(now) || now?.matches(':disabled') || now?.closest('[hidden]'))) node.focus()
    }
    return view
  }

  return {
    render(models: CardModel[], path: string): Placed[] {
      project = path
      const keys = new Set(models.map(m => m.key))
      for (const key of views.keys()) if (!keys.has(key)) views.delete(key)
      return models.map(model => {
        let view = views.get(model.key)
        if (!view) views.set(model.key, view = create(model))
        // 상태가 바뀌었으면 지난 오류는 더 맞지 않는다. 다만 고른 브랜치가 없어져 초안으로 돌아왔으면 그 이유를 남긴다.
        const returned = view.model.state === 'queued' && model.state === 'draft'
        if (view.model.state !== model.state && !returned) view.error = ''
        view.model = model
        view.draw()
        return { id: model.key, node: view.node, live: model.actions.length > 0, done: isFinished(model.run) }
      })
    },
    ready(value: boolean) {
      if (ready === value) return
      ready = value
      views.forEach(view => view.draw())
    },
  }
}
