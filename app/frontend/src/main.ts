import { installSelectors } from './selector'
import { startBridge } from './bridge'
import { sayPage } from './i18n'
import { startLanguage } from './language'
import { paintIcons } from './pixel'
import { workspace } from './runs'
import { setupDialog } from './setup'
import { bee } from './sprites'
import './fonts.css'
import './style.css'
import './app.css'
import './hive.css'

// 저장된 언어를 정한 뒤에 화면을 보인다. 그 전에 보이면 다른 언어가 잠깐 비친다.
async function start() {
  installSelectors()
  await startLanguage()
  sayPage(document)
  document.body.style.visibility = ''
  paintIcons(document)
  document.querySelectorAll<HTMLElement>('[data-bee]').forEach(node => {
    node.replaceChildren(bee(node.dataset.bee || ''))
  })
  startBridge(workspace())
  setupDialog()
}
void start()
