import { popupOpen } from './popup'
import { byId } from './ui'

// 메인 화면 단축키: 숫자는 그 작업을, 스페이스는 다음 확인할 작업을 열고, I는 입력창으로 간다.
// 승인·반려(A/R)는 검토 팝업(review.ts)이, 예·아니오(Y/N)는 질문 카드(blocked.ts)가 직접 받는다.
export function shortcuts(select: (index: number) => boolean, next: () => boolean) {
  document.addEventListener('keydown', event => {
    if (event.defaultPrevented || event.ctrlKey || event.altKey || event.metaKey || event.shiftKey ||
        event.isComposing || event.keyCode === 229 || event.repeat || popupOpen()) return
    const target = event.target
    if (target instanceof HTMLElement &&
        (target.isContentEditable || target.matches('input, textarea, select') || target.closest('.menu'))) return

    const key = event.key.toLowerCase()
    if (/^[1-9]$/.test(key)) {
      if (!select(Number(key) - 1)) return
    } else if (key === ' ') {
      // 버튼에 초점이 있으면 스페이스는 그 버튼을 누른다.
      if (target instanceof HTMLElement && target.closest('button, [tabindex]')) return
      if (!next()) return
    } else if (key === 'i') byId('prompt').focus()
    else return
    event.preventDefault()
  })
}
