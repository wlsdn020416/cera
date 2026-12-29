import type { daemon, store } from '../wailsjs/go/models'
import type { BlockedWorker } from './blocked'
import { canDecide, statusText } from './ui'

// 실행·작업 상태를 화면에 어떻게 보일지 정한다. DOM을 쓰지 않아 그대로 테스트한다.

const stopped = ['failed', 'send_failed', 'timed_out']

/** 사람이 봐야 하는 작업인지 */
export const needsUser = (t: store.TaskRow) => canDecide(t.state) || t.state === 'blocked' || t.state === 'interrupted' || stopped.includes(t.state)

/** 다시 배정할 수 있는 작업인지. 터미널에서 답을 기다리는 막힘은 답하면 이어진다. */
export const canRetry = (t: store.TaskRow) => stopped.includes(t.state) || t.state === 'interrupted' || !!t.reported_block

/** 시작했고 아직 합칠 브랜치에 합치지 않은 실행인지 */
export const isLive = (r: daemon.RunView) => ['queued', 'running', 'paused'].includes(r.state) || (r.state === 'done' && !r.landed_commit)

/** 목록에서 치울 수 있는 실행인지. 멈춘 실행은 도는 작업이 없을 때만, 모두 마친 실행은 합친 뒤에만 치운다. */
export const canArchive = (r: daemon.RunView) => ['draft', 'cancelled'].includes(r.state) || !!r.landed_commit
  || (r.state === 'paused' && !r.tasks.some(t => ['dispatched', 'working', 'testing', 'merging'].includes(t.state)))

/** 합치거나 취소해 더 할 일이 없는 실행인지. 초안과 멈춘 실행은 한꺼번에 치우지 않는다. */
export const isFinished = (r: daemon.RunView) => r.state === 'cancelled' || !!r.landed_commit

const runStates = new Map(Object.entries({
  draft: '초안', queued: '대기', paused: '멈춤', running: '실행 중', done: '완료', cancelled: '취소',
}))

/** 실행 상태를 한두 낱말로 */
export const runStatus = (r: daemon.RunView) => r.landed_commit ? '합침' : runStates.get(r.state) ?? r.state

const isActive = (r: daemon.RunView) => r.state === 'running' || r.state === 'paused'

/** 작업 패널에 보일 실행. 고른 실행이 끝났거나 초안이면 진행 중인 실행을 먼저 보인다. */
export function panelRun(runs: daemon.RunView[], selected?: daemon.RunView) {
  if (selected && isLive(selected)) return selected
  const live = runs.filter(isLive).sort((a, b) => b.id - a.id)
  return live.find(isActive) ?? live[0]
}

export interface Attention { run?: daemon.RunView, task?: store.TaskRow, question?: BlockedWorker }

/** 고른 실행과 상관없이 확인이 필요한 것 전부. 작업과 그 작업자의 질문은 하나로 센다. */
export function attention(runs: daemon.RunView[], questions: BlockedWorker[]): Attention[] {
  const left = new Set(questions)
  const list: Attention[] = []
  for (const run of runs) {
    for (const task of run.tasks) {
      const question = questions.find(q => q.task === task.id)
      if (question) left.delete(question)
      if (question || (isActive(run) && needsUser(task))) list.push({ run, task, question })
    }
  }
  return [...list, ...[...left].map(question => ({ question }))]
}

export type Place = 'fly' | 'land' | 'honey' | 'rest'

/** 벌이 있을 곳. 일하는 벌만 날고, 사람을 기다리면 자기 칸에 내려앉고, 병합된 칸은 꿀로 찬다. */
export function beePlace(t: store.TaskRow): Place {
  if (needsUser(t)) return 'land'
  if (t.state === 'merged') return 'honey'
  return ['dispatched', 'working', 'changes_requested', 'test_failed'].includes(t.state) ? 'fly' : 'rest'
}

/** 내려앉은 벌 위의 표시 */
export const beeMark = (t: store.TaskRow) => beePlace(t) !== 'land' ? '' : t.state === 'waiting_user' ? '✓' : t.state === 'interrupted' ? 'Ⅱ' : '!'

export type Action = 'detail' | 'run' | 'start' | 'review' | 'retry' | 'resume-all' | 'land'

export interface CardModel {
  key: string
  kind: 'run' | 'task' | 'resume'
  state: string
  title: string
  status: string
  actions: { name: Action, label: string, main?: boolean }[]
  run: daemon.RunView
  task?: store.TaskRow
}

const brief = (text: string) => text.trim().split('\n')[0]

/** 데몬이 목표에서 만든 제목. 예전 데몬에 붙으면 제목이 없으므로 번호로 보인다. */
export const runTitle = (run: daemon.RunView) => run.title || '실행 #' + run.id

/** 결과를 합칠 브랜치. 초안과 분리된 HEAD에서 시작한 실행은 비어 있을 수 있다. */
export const targetBranch = (run: daemon.RunView) => run.target_branch || run.landed_into || run.base_branch || ''

/** "dev에 합치기"처럼 합칠 곳을 붙인 말. 모르면 말만 보인다. */
export const into = (target: string, text: string) => target ? target + '에 ' + text : text

/** 계획부터 합치기까지 실행 하나의 카드. 할 일이 없으면 버튼 없이 상태만 남는다. */
export function runCard(run: daemon.RunView, auto = false): CardModel {
  const target = targetBranch(run)
  const count = run.tasks.length
  const merged = run.tasks.filter(t => t.state === 'merged').length
  const card: CardModel = { key: 'run' + run.id, kind: 'run', state: run.state, title: runTitle(run), status: '', actions: [], run }
  if (run.landed_commit) {
    card.state = 'landed'
    card.status = '✓ ' + into(run.landed_into || target, '합침 · ') + run.landed_commit.slice(0, 8)
  } else if (run.state === 'draft') {
    card.status = '계획 · 작업 ' + count + '개' + (auto ? ' · 조건부 자동 병합' : '')
    card.actions = [{ name: 'detail', label: '자세히' }, { name: 'run', label: '실행', main: true }]
  } else if (run.state === 'queued' || run.state === 'paused') {
    card.status = (run.state === 'queued' ? '시작 전' : '멈춤') + ' · 합침 ' + merged + '/' + count
    card.actions = [{ name: 'start', label: run.state === 'queued' ? '실행' : '다시 시작', main: true }]
  } else if (run.state === 'done') {
    card.status = '모두 마침 · 작업 ' + count + '개'
    card.actions = [{ name: 'land', label: into(target, '합치기'), main: true }]
  } else card.status = run.state === 'running' ? '실행 중 · 합침 ' + merged + '/' + count : run.state === 'cancelled' ? '취소됨' : run.state
  return card
}

/** 작업 카드. 확인할 것이 없으면 버튼 없이 지금 상태만 담는다. */
export function taskCard(run: daemon.RunView, t: store.TaskRow): CardModel {
  const actions: CardModel['actions'] = []
  if (isActive(run) && needsUser(t)) {
    if (canRetry(t)) actions.push({ name: 'review', label: '검토하기' }, { name: 'retry', label: t.state === 'interrupted' ? '이어서 하기' : '다시 시도', main: true })
    else actions.push({ name: 'review', label: '검토하기', main: true })
  }
  const note = actions.length ? brief(t.note ?? '') : ''
  return {
    key: 'task' + t.id, kind: 'task', state: t.state, run, task: t, actions,
    title: '#' + t.id + ' ' + t.title, status: statusText(t.state, t.depends_on) + (note ? ' · ' + note : ''),
  }
}

/** 중단된 작업이 여럿이면 한 번에 이어서 하는 카드를 더한다. */
export function resumeCard(run: daemon.RunView): CardModel | undefined {
  const count = isActive(run) ? run.tasks.filter(t => t.state === 'interrupted').length : 0
  if (count < 2) return
  return { key: 'resume' + run.id, kind: 'resume', state: 'interrupted', run, title: '중단된 작업 ' + count + '개', status: runTitle(run), actions: [{ name: 'resume-all', label: '모두 이어서 하기', main: true }] }
}

/**
 * 대화에 보일 카드. 아직 합치지 않은 실행과 고른 실행을 보이고,
 * seen(이번에 버튼이 있었던 카드)은 처리가 끝나도 결과를 남긴다.
 * asked(질문 카드가 따로 있는 작업)는 막힘 카드를 겹쳐 보이지 않는다.
 */
export function cards(runs: daemon.RunView[], selected: number | undefined, seen: Set<string>, auto: (run: number) => boolean = () => false, asked = new Set<number>()): CardModel[] {
  const list: CardModel[] = []
  for (const run of [...runs].sort((a, b) => a.id - b.id)) {
    const main = runCard(run, auto(run.id))
    if (!isLive(run) && run.id !== selected && !seen.has(main.key)) continue
    const tasks = run.landed_commit ? [] : run.tasks.filter(t => t.state !== 'blocked' || !asked.has(t.id)).map(t => taskCard(run, t)).filter(c => c.actions.length || seen.has(c.key))
    const resume = resumeCard(run)
    if (resume) tasks.push(resume)
    list.push(...(run.state === 'done' ? [...tasks, main] : [main, ...tasks]))
  }
  return list
}
