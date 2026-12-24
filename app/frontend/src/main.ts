import { startBridge } from './bridge'
import { paintIcons } from './pixel'
import { promptBox } from './prompt'
import { terminalView } from './terminal'
import { workerList } from './workers'
import './style.css'
import './app.css'

paintIcons(document)
const prompt = promptBox()
const terminal = terminalView()
const workers = workerList(worker => {
  terminal.select(worker)
  prompt.select(worker)
})

startBridge({ ...workers, resize: terminal.resize, ready: prompt.ready })
