import type { store } from '../wailsjs/go/models'
import { say, worded } from './i18n'
import { bee } from './sprites'
import { beeMark, beePlace } from './state'
import { byId, element, statusText } from './ui'

// 벌집 자리는 크기가 정해져 있다. 작업이 많으면 스크롤하지 않고 칸을 줄여 모두 보인다.
const room = { width: 216, height: 132 }
const pitch = { x: 54, y: 60 }

function shape(count: number) {
  const columns = Math.max(3, Math.min(count, Math.ceil(Math.sqrt(count * 1.4))))
  const rows = Math.ceil(count / columns)
  const width = columns * pitch.x + 10
  const height = rows * pitch.y + 26
  return { columns, fit: Math.min(1, room.width / width, room.height / height) }
}

function mark(task: store.TaskRow) {
  const text = beeMark(task)
  return text ? [element('span', text, 'bubble')] : []
}

const tip = <T extends HTMLElement>(node: T, task: store.TaskRow) => say(node, () => task.title + ' · ' + statusText(task.state, task.depends_on), 'title')

function cell(task: store.TaskRow | undefined, number: number) {
  const hex = element('div', undefined, 'cell')
  hex.append(element('span', undefined, 'tile'))
  if (!task) return hex
  hex.dataset.state = task.state
  hex.dataset.place = beePlace(task)
  tip(hex, task)
  // 나는 벌의 빈 칸에는 번호가 보인다. 움직임을 줄인 화면에서는 칸 안의 벌이 대신 보인다.
  hex.append(element('b', String(number)), bee(task.agent), ...mark(task))
  return hex
}

// 벌집 주위를 도는 벌. 겹치지 않게 출발점을 나눈다.
function flyer(task: store.TaskRow, number: number) {
  const outer = element('div', undefined, 'flyer')
  const inner = element('div')
  const body = element('span')
  inner.append(body)
  outer.append(inner)
  outer.dataset.task = String(task.id)
  tip(outer, task)
  outer.style.setProperty('--start', String(-((number * 0.382) % 1)))
  body.append(bee(task.agent), element('b', String(number)))
  return outer
}

export function hive(choose: (task: store.TaskRow) => void) {
  const comb = byId('comb')
  const sky = byId('sky')
  const list = byId('tasks')
  const scout = document.querySelector<HTMLElement>('#landscape .flight')!
  const meadow = byId('meadow')
  for (const x of [5, 12, 28, 41, 53, 68, 75, 90, 96]) {
    const flower = element('i')
    flower.style.left = x + '%'
    meadow.append(flower)
  }
  // 창이 가려지면 움직임을 멈춘다.
  const pause = () => document.documentElement.classList.toggle('away', document.hidden)
  document.addEventListener('visibilitychange', pause)
  pause()

  let previous: store.TaskRow[] = []

  return {
    render(tasks: store.TaskRow[]) {
      const { columns, fit } = shape(tasks.length || 8)
      comb.style.setProperty('--columns', String(columns))
      comb.style.setProperty('--fit', fit.toFixed(3))
      comb.classList.toggle('empty', !tasks.length)
      byId('count').textContent = String(tasks.length)
      const old = previous
      previous = tasks
      scout.hidden = !tasks.some(t => t.state === 'tested' || t.state === 'review') // 리뷰 중에만 보인다
      if (!tasks.length) {
        comb.replaceChildren(...Array.from({ length: 8 }, (_, i) => cell(undefined, i + 1)))
        list.replaceChildren()
        sky.replaceChildren()
        return
      }
      if (!old.length) comb.replaceChildren()
      tasks.forEach((t, i) => {
        const was = old[i]
        const now = JSON.stringify([t.id, t.title, t.agent, t.state, t.depends_on])
        if (was && JSON.stringify([was.id, was.title, was.agent, was.state, was.depends_on]) === now) return
        const pick = () => choose(previous[i])
        const hex = cell(t, i + 1)
        hex.onclick = pick
        if (comb.children[i]) comb.children[i].replaceWith(hex)
        else comb.append(hex)

        const flying = Array.from(sky.children).filter(node => [String(t.id), String(was?.id)].includes((node as HTMLElement).dataset.task!))
        if (beePlace(t) !== 'fly' || was?.id !== t.id || was.agent !== t.agent) flying.forEach(node => node.remove())
        if (beePlace(t) === 'fly') {
          // 이미 날던 벌은 가던 길을 이어 간다.
          const kept = flying.find(node => node.isConnected) as HTMLElement | undefined
          if (kept) tip(kept, t)
          else {
            const node = flyer(t, i + 1)
            node.onclick = pick
            sky.append(node)
          }
        }

        let row = list.children[i] as HTMLButtonElement | undefined
        if (!row) {
          row = element('button')
          row.onclick = pick
          list.append(row)
        }
        row.dataset.state = t.state
        tip(row, t)
        const title = element('span', t.title)
        title.append(element('small', t.agent))
        row.replaceChildren(element('b', String(i + 1)), title, worded('span', () => statusText(t.state, t.depends_on), 'badge'))
      })
      while (list.children.length > tasks.length) {
        list.lastElementChild!.remove()
        comb.lastElementChild!.remove()
      }
      const ids = new Set(tasks.map(t => String(t.id)))
      for (const node of Array.from(sky.children)) if (!ids.has((node as HTMLElement).dataset.task!)) node.remove()
    },
  }
}
