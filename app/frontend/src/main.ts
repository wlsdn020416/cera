import { startBridge } from './bridge'
import { paintIcons } from './pixel'
import { workspace } from './runs'
import { setupDialog } from './setup'
import { bee } from './sprites'
import './fonts.css'
import './style.css'
import './app.css'
import './hive.css'

paintIcons(document)
document.querySelectorAll<HTMLElement>('[data-bee]').forEach(node => {
  node.replaceChildren(bee(node.dataset.bee || ''))
})
startBridge(workspace())
setupDialog()
