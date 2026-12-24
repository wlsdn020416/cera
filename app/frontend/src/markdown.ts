import { element } from './ui'

function inline(parent: HTMLElement, text: string) {
  let start = 0
  for (const match of text.matchAll(/`([^`]+)`|\*\*([^*]+)\*\*/g)) {
    parent.append(text.slice(start, match.index), match[1]
      ? element('code', match[1]) : element('strong', match[2]))
    start = match.index! + match[0].length
  }
  parent.append(text.slice(start))
}

// HTML, 링크, 이미지 등은 일반 텍스트로만 표시한다.
export function markdown(source: string) {
  const article = element('article')
  let code: HTMLElement | undefined
  let list: HTMLElement | undefined
  for (const line of source.split(/\r?\n/)) {
    if (/^\s*```/.test(line)) {
      list = undefined
      if (code) code = undefined
      else {
        code = element('pre')
        article.append(code)
      }
      continue
    }
    if (code) {
      code.append(line + '\n')
      continue
    }
    const item = line.match(/^\s*([-*+]|\d+\.)\s+(.*)/)
    if (item) {
      const tag = item[1].endsWith('.') ? 'ol' : 'ul'
      if (list?.localName !== tag) {
        list = element(tag)
        article.append(list)
      }
      const li = element('li')
      inline(li, item[2])
      list.append(li)
      continue
    }
    list = undefined
    if (!line.trim()) continue
    const heading = line.match(/^(#{1,6})\s+(.*)/)
    const node = heading ? element(('h' + heading[1].length) as 'h1') : element('p')
    inline(node, heading ? heading[2] : line)
    article.append(node)
  }
  return article
}
