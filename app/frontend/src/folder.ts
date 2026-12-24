import { CheckFolder, GitInit, OpenProject, PickFolder, RemoveProject } from '../wailsjs/go/main/App'
import { errorText } from './bridge'
import { byId } from './ui'

// 폴더 열기: IDE처럼 폴더를 골라 cera 프로젝트로 등록한다.
// git 저장소가 아니면(또는 첫 커밋이 없으면) 만들지 물어본다. 계획·실행은 git worktree로 돌기 때문이다.
export function folderOpener() {
  const dialog = byId<HTMLDialogElement>('folder-dialog')
  const text = byId('folder-text')
  const error = byId('folder-error')
  const init = byId<HTMLButtonElement>('folder-git-init')
  const skip = byId<HTMLButtonElement>('folder-skip')
  byId<HTMLButtonElement>('folder-cancel').onclick = () => dialog.close()
  let path = ''
  let busy = false

  async function register() {
    const project = await OpenProject(path)
    window.dispatchEvent(new CustomEvent('cera:open-project', { detail: project }))
  }

  async function run(action: () => Promise<void>) {
    if (busy) return
    busy = true
    init.disabled = skip.disabled = true
    error.textContent = ''
    try {
      await action()
      dialog.close()
    } catch (e) {
      error.textContent = errorText(e)
    } finally {
      busy = false
      init.disabled = skip.disabled = false
    }
  }
  init.onclick = () => void run(async () => { await GitInit(path); await register() })
  skip.onclick = () => void run(register)
  dialog.oncancel = e => { if (busy) e.preventDefault() }

  async function open() {
    try {
      const picked = await PickFolder()
      if (!picked) return
      const info = await CheckFolder(picked)
      path = info.path
      if (info.git && info.commit) {
        await register()
        return
      }
      text.textContent = info.git
        ? `${path} 은(는) git 저장소지만 커밋이 하나도 없습니다. 빈 첫 커밋을 만들까요? (파일은 커밋하지 않습니다)`
        : `${path} 은(는) git 저장소가 아닙니다. git 저장소를 만들고 빈 첫 커밋을 만들까요? (파일은 커밋하지 않습니다)`
      error.textContent = ''
      dialog.showModal()
    } catch (e) {
      window.dispatchEvent(new CustomEvent('cera:notice', { detail: '폴더 열기 실패 · ' + errorText(e) }))
    }
  }
  for (const id of ['open-folder', 'welcome-open']) byId<HTMLButtonElement>(id).onclick = () => void open()
}

// 목록에서 빼기: 선택한 프로젝트를 cera 목록에서 뺀다(폴더와 .cera 기록은 남는다).
export function projectRemover() {
  const select = byId<HTMLSelectElement>('project')
  const button = byId<HTMLButtonElement>('remove-project')
  const dialog = byId<HTMLDialogElement>('remove-dialog')
  const text = byId('remove-text')
  const error = byId('remove-error')
  const confirm = byId<HTMLButtonElement>('remove-confirm')
  byId<HTMLButtonElement>('remove-cancel').onclick = () => dialog.close()
  let path = ''
  const sync = () => { button.disabled = !select.value }
  new MutationObserver(sync).observe(select, { childList: true })
  select.addEventListener('change', sync)
  button.onclick = () => {
    path = select.value
    if (!path) return
    text.textContent = `${path} 을(를) Cera 프로젝트 목록에서 뺄까요?`
    error.textContent = ''
    dialog.showModal()
  }
  confirm.onclick = async () => {
    confirm.disabled = true
    error.textContent = ''
    try {
      await RemoveProject(path)
      dialog.close()
      window.dispatchEvent(new CustomEvent('cera:open-project', { detail: '' }))
    } catch (e) {
      error.textContent = errorText(e)
    } finally {
      confirm.disabled = false
    }
  }
}
