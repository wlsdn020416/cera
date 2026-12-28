import { Retry } from '../wailsjs/go/main/App'
import type { daemon, store } from '../wailsjs/go/models'
import { errorText } from './bridge'
import { notify } from './notify'
import { byId, element } from './ui'

// 재부팅이나 터미널 종료로 중단된 작업이 있으면 이어서 할지 한 번에 묻는다.
// 토큰이 드는 일이라 저절로 시작하지 않는다. "나중에"를 눌러도 작업마다 [이어서 하기]로 시작할 수 있다.
export function resumePopup(changed: () => void) {
  const dialog = byId<HTMLDialogElement>('resume-dialog')
  const list = byId('resume-list')
  const error = byId('resume-error')
  const later = byId<HTMLButtonElement>('resume-later')
  const go = byId<HTMLButtonElement>('resume-go')
  const asked = new Set<string>() // 앱을 다시 켜면 다시 묻는다
  let project = ''
  let tasks: store.TaskRow[] = []
  let busy = false

  function render() {
    list.replaceChildren(...tasks.map(t => element('li', '#' + t.id + ' ' + t.title + ' · ' + t.agent)))
    later.disabled = go.disabled = busy
    go.textContent = busy ? '시작하는 중…' : '이어서 하기'
  }

  async function start() {
    if (busy) return
    busy = true
    error.textContent = ''
    render()
    const failed: store.TaskRow[] = []
    const reasons: string[] = []
    for (const t of tasks) {
      try {
        await Retry(project, t.id, crypto.randomUUID())
      } catch (e) {
        failed.push(t)
        reasons.push('#' + t.id + ' ' + errorText(e))
      }
    }
    busy = false
    tasks = failed
    error.textContent = reasons.join('\n')
    render()
    if (!failed.length) dialog.close()
    changed()
  }

  go.onclick = () => void start()
  later.onclick = () => dialog.close()
  dialog.oncancel = e => { if (busy) e.preventDefault() }

  return {
    check(path: string, runs: daemon.RunView[]) {
      // 다른 창이 떠 있으면 다음에 목록을 읽을 때 다시 본다.
      if (busy || document.querySelector('dialog[open]')) return
      const key = (t: store.TaskRow) => path + '|' + t.id + '|' + t.attempt
      const found = runs.filter(r => r.state === 'running' || r.state === 'paused')
        .flatMap(r => r.tasks.filter(t => t.state === 'interrupted'))
      if (!found.some(t => !asked.has(key(t)))) return
      found.forEach(t => asked.add(key(t)))
      project = path
      tasks = found
      error.textContent = ''
      render()
      dialog.showModal()
      go.focus()
      notify('resume:' + key(found[0]), '중단된 작업이 있습니다', found.length + '개를 이어서 할 수 있습니다.')
    },
  }
}
