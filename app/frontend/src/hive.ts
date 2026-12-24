import type { store } from '../wailsjs/go/models'
import { bee } from './sprites'
import { byId, element, statusText } from './ui'

function cell(task?: store.TaskRow) {
  const hex = element('div', undefined, 'cell')
  hex.append(element('span', undefined, 'tile'))
  if (!task) return hex
  hex.dataset.state = task.state
  hex.title = task.title + ' · ' + statusText(task.state, task.depends_on)
  hex.append(bee(task.agent), element('span', undefined, 'ring'))
  if (['blocked', 'conflict', 'waiting_user'].includes(task.state)) {
    const review = task.state === 'waiting_user'
    hex.append(element('span', review ? '✓' : '!', 'bubble'))
  }
  return hex
}

export function hive(choose: (index: number) => void) {
  const comb = byId('comb')
  const list = byId('tasks')
  const flight = document.querySelector<HTMLElement>('#landscape .flight')!
  const meadow = byId('meadow')
  for (const x of [5, 12, 28, 41, 53, 68, 75, 90, 96]) {
    const flower = element('i')
    flower.style.left = x + '%'
    meadow.append(flower)
  }

  let previous: store.TaskRow[] = []
  let selected = -1
  let planning = false

  function reveal() {
    if (selected < 0) return
    for (const parent of [list, comb]) {
      parent.children[selected]?.scrollIntoView({ block: 'nearest' })
    }
  }
  const observer = new ResizeObserver(reveal)
  observer.observe(comb)
  observer.observe(list)

  function scouts() {
    flight.hidden = !planning && !previous.some(t => t.state === 'tested' || t.state === 'review')
  }

  function render(tasks: store.TaskRow[], index: number) {
    byId('count').textContent = String(tasks.length)
    byId('no-tasks').hidden = !!tasks.length
    comb.classList.toggle('empty', !tasks.length)
    if (!tasks.length) {
      comb.replaceChildren(...Array.from({length: 8}, () => cell()))
      list.replaceChildren()
    } else {
      if (!previous.length) comb.replaceChildren()
      tasks.forEach((t, i) => {
        const old = previous[i]
        if (old?.id === t.id && old.title === t.title && old.agent === t.agent && old.state === t.state) return
        const hex = cell(t)
        hex.addEventListener('click', () => choose(i))
        if (comb.children[i]) comb.children[i].replaceWith(hex)
        else comb.append(hex)
        let row = list.children[i] as HTMLButtonElement | undefined
        if (!row) {
          row = element('button')
          row.addEventListener('click', () => choose(i))
          list.append(row)
        }
        row.dataset.state = t.state
        row.title = hex.title
        const title = element('span', t.title)
        title.append(element('small', t.agent))
        row.replaceChildren(element('kbd', String(i + 1)), title, element('span', statusText(t.state, t.depends_on), 'badge'))
      })
      while (list.children.length > tasks.length) {
        list.lastElementChild!.remove()
        comb.lastElementChild!.remove()
      }
    }
    tasks.forEach((_, i) => {
      list.children[i].setAttribute('aria-pressed', String(index === i))
      comb.children[i].classList.toggle('selected', index === i)
    })
    const moved = selected !== index || tasks[index]?.id !== previous[index]?.id
    previous = tasks
    selected = index
    if (moved) reveal()
    scouts()
  }
  return {
    render,
    planning(active: boolean) {
      planning = active
      scouts()
    },
  }
}
