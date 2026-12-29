import { AbortSync, Land, LandPreview, SyncRun } from '../wailsjs/go/main/App'
import type { daemon } from '../wailsjs/go/models'
import { errorText } from './bridge'
import { say, type Messages, type Words } from './i18n'
import { popup } from './popup'
import { landLabel, targetBranch } from './state'
import { branchButton, byId, element } from './ui'

const syncLabel = (m: Messages, target: string) => target ? m.land.syncFrom(target) : m.land.sync

export function landDialog(refresh: () => Promise<void>) {
  const pop = popup(byId<HTMLDialogElement>('land-dialog'), { busy: () => close.disabled })
  const title = byId('land-title')
  const summary = byId('land-summary')
  const folder = byId('land-folder')
  const commits = byId('land-commits')
  const files = byId('land-files')
  const stat = byId('land-stat')
  const error = byId('land-error')
  const cleanup = byId<HTMLInputElement>('land-cleanup')
  const close = byId<HTMLButtonElement>('close-land')
  const confirm = byId<HTMLButtonElement>('confirm-land')
  const sync = byId<HTMLButtonElement>('sync-land')
  const abort = byId<HTMLButtonElement>('abort-sync')

  close.onclick = () => pop.close()

  let project = ''
  let run = 0
  let allowed = false
  let target = ''

  // 합칠 브랜치의 실제 이름을 제목과 버튼에 쓴다.
  function name(value: string) {
    target = value
    say(title, m => landLabel(m, value))
    branchButton(sync, syncLabel, value)
  }

  function pending(active: boolean) {
    close.disabled = cleanup.disabled = sync.disabled = abort.disabled = active
    confirm.disabled = active || !allowed
    if (!active) cleanup.disabled = !allowed
  }

  async function load(note?: Words) {
    say(summary, m => m.land.loading)
    commits.replaceChildren()
    for (const node of [folder, files, error]) say(node, '')
    stat.textContent = ''
    sync.hidden = abort.hidden = true
    allowed = false
    pending(true)
    try {
      const p = await LandPreview(project, run)
      if (p.target) name(p.target)
      const into = target
      const id = run
      say(summary, m => p.target + ' ← ' + p.branch + ' · ' + (p.already ? m.land.already : p.fast_forward ? m.land.fastForward : m.land.mergeCommit))
      // 브랜치가 없어졌거나 실행이 덜 끝났으면 점검이 여기까지 오지 않아 폴더가 비어 있다.
      if (!p.checked_out_at && !p.already && (!p.blocked || p.conflict_files?.length)) say(folder, m => m.land.notCheckedOut(into))
      for (const c of p.commits ?? []) commits.append(element('li', c.subject))
      say(files, m => m.land.files(p.files?.length ?? 0))
      stat.textContent = p.stat
      allowed = !p.blocked && !p.already
      // 충돌: 합칠 브랜치의 최신 내용을 실행으로 받아오고 해결 작업자에게 맡길 수 있다. 푸는 중이면 취소할 수 있다.
      sync.hidden = p.resolving || !(p.conflict_files?.length) || (p.dirty?.length ?? 0) > 0
      abort.hidden = !p.resolving
      const lines: Words[] = note ? [note] : []
      if (p.blocked) {
        lines.push(
          () => p.blocked!,
          ...(p.resolving ? [] : (p.conflict_files ?? []).map((path): Words => m => m.land.conflict(path))),
          ...(p.dirty ?? []).map((path): Words => m => m.land.uncommitted(path)),
        )
        if (!sync.hidden) lines.push(m => m.land.howSync(syncLabel(m, into), into))
        if (p.resolving) lines.push(m => m.land.watch(id))
      }
      say(error, m => lines.map(line => line(m)).join('\n'))
    } catch (e) {
      say(summary, m => m.land.failed)
      say(error, () => errorText(e))
    } finally {
      pending(false)
    }
  }

  sync.onclick = async () => {
    pending(true)
    say(sync, m => m.land.pulling)
    try {
      const r = await SyncRun(project, run, 'claude')
      void refresh()
      const conflicts = r.conflicts ?? []
      await load(m => r.already ? m.land.upToDate(r.target)
        : !conflicts.length ? m.land.pulled(r.target) : m.land.resolving(conflicts.length, conflicts.join(', ')))
    } catch (e) {
      say(error, () => errorText(e))
      pending(false)
    } finally {
      name(target)
    }
  }

  abort.onclick = async () => {
    pending(true)
    try {
      await AbortSync(project, run)
      await load(m => m.land.aborted)
    } catch (e) {
      say(error, () => errorText(e))
      pending(false)
    }
  }

  confirm.onclick = async () => {
    pending(true)
    say(confirm, m => m.land.merging)
    say(error, '')
    try {
      await Land(project, run, cleanup.checked, crypto.randomUUID())
      pop.close()
      void refresh()
    } catch (e) {
      say(error, () => errorText(e))
    } finally {
      pending(false)
      say(confirm, m => m.land.merge)
    }
  }

  return async (p: string, r: daemon.RunView) => {
    if (!pop.open()) return
    project = p
    run = r.id
    name(targetBranch(r))
    cleanup.checked = true
    await load()
  }
}
