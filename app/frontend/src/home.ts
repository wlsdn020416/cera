import { sayPage } from './i18n'
import { dismissPopup } from './popup'
import { bee } from './sprites'
import { byId } from './ui'

// 로고: 팝업을 닫고 메인 대화로 돌아간다.
// 팝업이 뜨면 위쪽 줄은 누를 수 없으므로, 팝업마다 같은 자리에 같은 버튼을 둔다.
export function homeButton(go: () => void) {
  const home = byId<HTMLButtonElement>('home')
  const press = () => { if (dismissPopup()) go() }
  home.onclick = press
  for (const dialog of Array.from(document.querySelectorAll('dialog'))) {
    const copy = home.cloneNode(true) as HTMLButtonElement
    copy.removeAttribute('id')
    sayPage(copy) // 묶은 글은 복제되지 않는다
    copy.querySelector('[data-bee]')!.replaceChildren(bee('')) // canvas 그림은 복제되지 않는다
    copy.onclick = press
    dialog.append(copy)
  }
}
