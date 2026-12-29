import type { engine } from '../wailsjs/go/models'
import { worded } from './i18n'
import { element } from './ui'

export function diffView(data: engine.TaskDiff) {
  const root = element('div', undefined, 'diff')
  const files = data.files ?? []
  if (!files.length && !data.diff) return worded('p', m => m.diff.empty, 'hint')
  const nav = element('div', undefined, 'files')
  nav.append(worded('strong', m => m.diff.files(files.length)))
  const code = element('pre')
  const headers: HTMLElement[] = []
  let hunk = false
  for (const line of (data.diff || data.stat || '').split('\n')) {
    let style = ''
    const header = line.startsWith('diff --git ')
    if (header) hunk = false
    if (line.startsWith('@@')) {
      hunk = true
      style = 'chunk'
    } else if (header || (!hunk && /^(---|\+\+\+) /.test(line))) style = 'file-head'
    else if (line.startsWith('+')) style = 'add'
    else if (line.startsWith('-')) style = 'del'
    const row = element('span', line + '\n', style)
    if (header) headers.push(row)
    code.append(row)
  }
  files.forEach((file, index) => {
    const link = element('button', file)
    link.title = file
    // git의 --name-only와 통합 diff 모두 같은 파일 순서로 온다.
    const header = headers[index]
    link.disabled = !header
    link.addEventListener('click', () => {
      code.scrollTo(0, header.offsetTop)
      nav.querySelector('[aria-current]')?.removeAttribute('aria-current')
      link.setAttribute('aria-current', 'true')
    })
    nav.append(link)
  })
  if (data.truncated) nav.append(worded('em', m => m.diff.truncated))
  root.append(nav, code)
  return root
}
