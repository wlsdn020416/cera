import { Land, LandPreview } from '../wailsjs/go/main/App'
import { errorText } from './bridge'
import { byId, element } from './ui'

export function landDialog(refresh: () => Promise<void>) {
  const dialog = byId<HTMLDialogElement>('land-dialog')
  const summary = byId('land-summary')
  const commits = byId('land-commits')
  const files = byId('land-files')
  const stat = byId('land-stat')
  const error = byId('land-error')
  const cleanup = byId<HTMLInputElement>('land-cleanup')
  const close = byId<HTMLButtonElement>('close-land')
  const confirm = byId<HTMLButtonElement>('confirm-land')

  close.onclick = () => dialog.close()
  dialog.oncancel = e => { if (close.disabled) e.preventDefault() }

  function pending(active: boolean) {
    close.disabled = cleanup.disabled = active
    confirm.disabled = active
  }

  return async (project: string, run: number) => {
    summary.textContent = '미리보기 불러오는 중…'
    commits.replaceChildren()
    files.textContent = stat.textContent = error.textContent = ''
    cleanup.checked = true
    pending(true)
    dialog.showModal()
    let allowed = false
    try {
      const p = await LandPreview(project, run)
      const mode = p.already ? '이미 합쳐져 있습니다' : p.fast_forward ? '앞으로 감기' : '병합 커밋'
      summary.textContent = p.target + ' ← ' + p.branch + ' · ' + mode
      for (const c of p.commits ?? []) commits.append(element('li', c.subject))
      files.textContent = '바뀌는 파일 ' + (p.files?.length ?? 0) + '개'
      stat.textContent = p.stat
      allowed = !p.blocked && !p.already
      if (p.blocked) {
        error.textContent = [
          p.blocked,
          ...(p.conflict_files ?? []).map(path => '충돌: ' + path),
          ...(p.dirty ?? []).map(path => '커밋 안 된 파일: ' + path),
        ].join('\n')
      }
    } catch (e) {
      summary.textContent = '미리보기 실패'
      error.textContent = errorText(e)
    } finally {
      pending(false)
      cleanup.disabled = confirm.disabled = !allowed
    }

    confirm.onclick = async () => {
      pending(true)
      confirm.textContent = '합치는 중…'
      error.textContent = ''
      try {
        await Land(project, run, cleanup.checked, crypto.randomUUID())
        dialog.close()
        void refresh()
      } catch (e) {
        error.textContent = errorText(e)
      } finally {
        pending(false)
        confirm.textContent = '합치기'
      }
    }
  }
}
