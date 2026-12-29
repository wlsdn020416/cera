import MarkdownIt from 'markdown-it'

const md = new MarkdownIt({ html: false, breaks: true })
md.validateLink = href => {
  try {
    const url = new URL(href)
    return url.protocol === 'https:' || url.protocol === 'http:'
  } catch {
    return false
  }
}
// 이미지 주소를 DOM에 넣지 않고 대체 텍스트만 표시한다.
md.renderer.rules.image = (tokens, i) => md.utils.escapeHtml(tokens[i].content)

export function chatAnswer(text: string, openURL: (url: string) => void) {
  const row = document.createElement('div')
  row.innerHTML = md.render(text)
  row.querySelectorAll<HTMLAnchorElement>('a[href]').forEach(link => {
    const href = link.getAttribute('href')!
    // 웹뷰의 기본 탐색 경로(가운데 클릭, 컨텍스트 메뉴 등)를 없앤다.
    link.removeAttribute('href')
    if (!md.validateLink(href)) return
    const url = new URL(href).href
    link.setAttribute('role', 'link')
    link.setAttribute('tabindex', '0')
    link.setAttribute('title', url)
    function activate(event: MouseEvent) {
      event.preventDefault()
      if (event.button === 0 || event.button === 1) openURL(url)
    }
    link.addEventListener('click', activate)
    link.addEventListener('auxclick', activate)
    link.addEventListener('keydown', event => {
      if (event.key !== 'Enter') return
      event.preventDefault()
      openURL(url)
    })
  })
  return row
}
