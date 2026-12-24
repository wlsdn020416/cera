import type { engine } from '../wailsjs/go/models'
import { element } from './ui'

export function diffView(data: engine.TaskDiff) {
  const root = element('div', undefined, 'diff')
  const files = data.files ?? []
  if (!files.length && !data.diff) return element('p', '변경된 파일이 없습니다.', 'hint')
  const nav = element('div', undefined, 'files')
  nav.append(element('strong', '변경 파일 ' + files.length))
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
  if (data.truncated) nav.append(element('em', '일부 변경만 표시됩니다.'))
  root.append(nav, code)
  return root
}
