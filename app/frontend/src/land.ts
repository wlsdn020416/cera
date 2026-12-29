import { AbortSync, Land, LandPreview, SyncRun } from '../wailsjs/go/main/App'
import type { daemon } from '../wailsjs/go/models'
import { errorText } from './bridge'
import { popup } from './popup'
import { into, targetBranch } from './state'
import { branchButton, byId, element } from './ui'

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
    title.textContent = into(target, '합치기')
    branchButton(sync, (target ? target + ' ' : '') + '받아와 충돌 풀기', target)
  }

  function pending(active: boolean) {
    close.disabled = cleanup.disabled = sync.disabled = abort.disabled = active
    confirm.disabled = active || !allowed
    if (!active) cleanup.disabled = !allowed
  }

  async function load(note = '') {
    summary.textContent = '미리보기 불러오는 중…'
    commits.replaceChildren()
    folder.textContent = files.textContent = stat.textContent = error.textContent = ''
    sync.hidden = abort.hidden = true
    allowed = false
    pending(true)
    try {
      const p = await LandPreview(project, run)
      const mode = p.already ? '이미 합쳐져 있습니다' : p.fast_forward ? '앞으로 감기' : '병합 커밋'
      if (p.target) name(p.target)
      summary.textContent = p.target + ' ← ' + p.branch + ' · ' + mode
      // 브랜치가 없어졌거나 실행이 덜 끝났으면 점검이 여기까지 오지 않아 폴더가 비어 있다.
      if (!p.checked_out_at && !p.already && (!p.blocked || p.conflict_files?.length)) folder.textContent = target + ' 브랜치는 체크아웃되어 있지 않습니다. 지금 폴더의 파일은 바뀌지 않습니다.'
      for (const c of p.commits ?? []) commits.append(element('li', c.subject))
      files.textContent = '바뀌는 파일 ' + (p.files?.length ?? 0) + '개'
      stat.textContent = p.stat
      allowed = !p.blocked && !p.already
      // 충돌: 합칠 브랜치의 최신 내용을 실행으로 받아오고 해결 작업자에게 맡길 수 있다. 푸는 중이면 취소할 수 있다.
      sync.hidden = p.resolving || !(p.conflict_files?.length) || (p.dirty?.length ?? 0) > 0
      abort.hidden = !p.resolving
      const lines = note ? [note] : []
      if (p.blocked) {
        lines.push(
          p.blocked,
          ...(p.resolving ? [] : (p.conflict_files ?? []).map(path => '충돌: ' + path)),
          ...(p.dirty ?? []).map(path => '커밋 안 된 파일: ' + path),
        )
        if (!sync.hidden) lines.push('[' + sync.textContent + ']는 Claude가 실행 worktree에서 풉니다. ' + target + ' 브랜치는 바뀌지 않습니다.')
        if (p.resolving) lines.push('진행 상황은 설정의 [터미널]에서 "충돌 해결 #' + run + '"을 열어 확인하세요.')
      }
      error.textContent = lines.join('\n')
    } catch (e) {
      summary.textContent = '미리보기 실패'
      error.textContent = errorText(e)
    } finally {
      pending(false)
    }
  }

  sync.onclick = async () => {
    pending(true)
    sync.textContent = '받아오는 중…'
    try {
      const r = await SyncRun(project, run, 'claude')
      void refresh()
      if (r.already) await load(r.target + ' 최신 내용이 이미 들어 있습니다.')
      else if (!r.conflicts?.length) await load(r.target + ' 최신 내용을 충돌 없이 받아왔습니다.')
      else await load('충돌 ' + r.conflicts.length + '개 푸는 중: ' + r.conflicts.join(', '))
    } catch (e) {
      error.textContent = errorText(e)
      pending(false)
    } finally {
      name(target)
    }
  }

  abort.onclick = async () => {
    pending(true)
    try {
      await AbortSync(project, run)
      await load('받아오던 병합을 취소했습니다. 충돌 해결 터미널은 직접 닫으세요.')
    } catch (e) {
      error.textContent = errorText(e)
      pending(false)
    }
  }

  confirm.onclick = async () => {
    pending(true)
    confirm.textContent = '합치는 중…'
    error.textContent = ''
    try {
      await Land(project, run, cleanup.checked, crypto.randomUUID())
      pop.close()
      void refresh()
    } catch (e) {
      error.textContent = errorText(e)
    } finally {
      pending(false)
      confirm.textContent = '합치기'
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
