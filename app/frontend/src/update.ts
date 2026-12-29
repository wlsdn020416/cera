import { CancelUpdate, CheckUpdate, InstallUpdate, OpenUpdatePage, SetAutoUpdateCheck, UpdateStatus } from '../wailsjs/go/main/App'
import type { update } from '../wailsjs/go/models'
import { BrowserOpenURL } from '../wailsjs/runtime/runtime'
import { errorText, onEvent } from './bridge'
import { chatAnswer } from './chatAnswer'
import { lookup, say, type Words } from './i18n'
import { popup } from './popup'
import { saveUpdateSeen, savedUpdateSeen } from './remember'
import { byId } from './ui'

const megabytes = (n: number) => (n / 1_000_000).toFixed(1)

// 업데이트: 새 버전과 설치 실패는 위쪽 줄에, 확인 실패는 설정에만 보인다.
// 상태는 데몬이 아니라 앱이 "cera:update"로 통째로 보낸다. 내려받기와 설치는 팝업의 [업데이트]를 눌러야만 시작한다.
export function updateDialog() {
  const dialog = byId<HTMLDialogElement>('update-dialog')
  const pop = popup(dialog)
  const alert = byId<HTMLButtonElement>('update-alert')
  const version = byId('update-version')
  const notes = byId('update-notes')
  const progress = byId('update-progress')
  const bar = byId<HTMLProgressElement>('update-bar')
  const size = byId('update-size')
  const phase = byId('update-phase')
  const error = byId('update-error')
  const warning = byId('update-warning')
  const page = byId<HTMLButtonElement>('update-page')
  const cancel = byId<HTMLButtonElement>('update-cancel')
  const close = byId<HTMLButtonElement>('update-close')
  const install = byId<HTMLButtonElement>('update-install')
  // 설정의 업데이트 칸
  const state = byId('update-state')
  const auto = byId<HTMLInputElement>('update-auto')
  const check = byId<HTMLButtonElement>('update-check')
  const show = byId<HTMLButtonElement>('update-show')
  const checkError = byId('update-check-error')

  let status: update.Status | undefined
  let heard = false // 이벤트를 받았으면 늦게 온 첫 조회로 덮지 않는다
  let checkedBefore = 0 // 화면을 띄웠을 때의 마지막 확인 시각
  let asking = false // 설치를 시작할 수 있는지 묻는 중
  let canceling = false
  let refused: Words | '' = '' // 설치를 시작하지 못한 이유
  let settingError: Words | '' = ''
  let drawnNotes: string | undefined
  let seenError = '' // 팝업에서 본 이번 설치 오류
  let seenLast = savedUpdateSeen() // 팝업에서 본 지난 설치 실패의 시각

  // 앱을 다시 켠 뒤 알게 된 실패. 그 뒤에 나온 더 새로운 버전과는 상관없다.
  function lastFailure() {
    const last = status?.last
    if (!last || last.ok || last.from !== status!.current) return
    if (status!.release && status!.release.version !== last.version) return
    return last
  }

  function render() {
    if (!status) return
    const { release, phase: step, current, dev, checking, checked_ms: checked } = status
    const active = !!status.phase
    const last = lastFailure()
    if (!active) canceling = false

    if (pop.isOpen() && !active) {
      seenError = status.error ?? ''
      if (last && last.at_ms !== seenLast) saveUpdateSeen(seenLast = last.at_ms)
    }
    const failed = !!status.error && status.error !== seenError || !status.error && !!last && last.at_ms !== seenLast
    const percent = release?.size ? Math.floor(status.received * 100 / release.size) : 0
    alert.hidden = !active && !failed && !release
    say(alert, m => active ? step === 'downloading' ? m.update.alertPercent(percent) : m.update.alertActive
      : failed ? m.update.alertFailed : release ? m.update.found(release.version) : '')
    alert.dataset.failed = String(failed && !active)

    version.textContent = status.current + (release ? ' → ' + release.version + (release.size ? ' · ' + megabytes(release.size) + 'MB' : '') : '')
    const text = release?.notes.trim() ?? ''
    if (text !== drawnNotes) {
      drawnNotes = text
      notes.replaceChildren(...(text ? [chatAnswer(text, BrowserOpenURL)] : []))
    }
    notes.hidden = !text
    progress.hidden = !active
    say(phase, m => lookup(m.update.phases, step) ?? '')
    const downloading = status.phase === 'downloading' && !!release?.size
    if (downloading) bar.value = percent
    else bar.removeAttribute('value')
    size.textContent = downloading ? megabytes(status.received) + '/' + megabytes(release!.size) + 'MB' : ''
    const problem: Words | string = active ? '' : refused || status.error || (last ? m => m.update.lastFailed(last.error ?? '') : '')
      || (release && !release.installable ? release.reason || (m => m.update.notInstallable) : '')
    say(error, problem)
    warning.hidden = !release?.installable
    page.hidden = active || (!!release?.installable && !problem)
    cancel.hidden = !active || status.phase === 'restarting'
    cancel.disabled = canceling
    install.hidden = active || !release?.installable
    install.disabled = asking
    say(install, asking ? m => m.checking : m => m.update.install)
    // 누른 버튼이 사라져도 초점이 팝업에 남게 한다.
    if (pop.isOpen() && document.activeElement?.closest('[hidden]')) close.focus()

    const fresh = checked !== checkedBefore
    say(state, m => current + ' · ' + (dev ? m.update.dev : lookup(m.update.phases, step)
      ?? (checking ? m.checking : release ? m.update.found(release.version)
        : !checked ? m.update.never : fresh ? m.update.latest : m.update.lastCheck(m.dateTime(checked)))))
    auto.checked = status.auto_check
    auto.disabled = status.dev
    check.disabled = status.dev || status.checking || active
    show.hidden = alert.hidden && !last
    say(checkError, settingError || status.check_error || '')
  }

  function receive(next: update.Status) {
    if (next.phase) refused = seenError = ''
    status = next
    render()
  }

  function open() {
    refused = ''
    if (pop.open()) render()
  }
  alert.onclick = show.onclick = open
  close.onclick = () => pop.close()
  page.onclick = () => void OpenUpdatePage()
  install.onclick = async () => {
    if (asking) return
    asking = true
    refused = ''
    render()
    try {
      await InstallUpdate()
    } catch (e) {
      refused = () => errorText(e)
    } finally {
      asking = false
      render()
    }
  }
  cancel.onclick = () => {
    canceling = true
    render()
    void CancelUpdate()
  }
  // 결과는 이벤트로 온다.
  check.onclick = () => {
    settingError = ''
    void CheckUpdate().catch(e => { settingError = () => errorText(e); render() })
  }
  auto.onchange = async () => {
    settingError = ''
    auto.disabled = true
    try {
      await SetAutoUpdateCheck(auto.checked)
    } catch (e) {
      settingError = m => m.update.unsaved(errorText(e))
    }
    render()
  }

  if (!('go' in window)) return
  onEvent('cera:update', (next: update.Status) => { heard = true; receive(next) })
  void UpdateStatus().then(first => {
    checkedBefore = first.checked_ms
    if (!heard) receive(first)
    else render()
  }).catch(e => { say(state, () => errorText(e)) })
}
