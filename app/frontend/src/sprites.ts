import { element } from './ui'

// 16×16, 위쪽 여섯 줄만 교체해 날개를 내린다.
const wings = [
  [
    '................',
    '...www..www.....',
    '..wpppwwpppw....',
    '..wpppwwpppw.y.y',
    '...wppwwppw..o.o',
    '....ooooooo.ooo.',
  ],
  [
    '................',
    '................',
    '................',
    '..wwww..www..y.y',
    '.wppppwwpppw.o.o',
    '..wpppooooowooo.',
  ],
]
const body = [
  '...oyykkyykkwyyo',
  '..oyyykkyykkyyyy',
  'ooyyyykkyykkyyky',
  '..oyyykkyykkyyky',
  '...oookkookkyyyo',
  '....ooooooooooo.',
  '.....k....k.....',
  '................',
  '................',
  '................',
]

export const restingBee = [...wings[0], ...body]

export function bee(agent: string) {
  const sprite = element('span', undefined, 'bee')
  sprite.setAttribute('aria-hidden', 'true')
  const style = getComputedStyle(document.documentElement)
  const color = (name: string) => style.getPropertyValue('--' + name).trim()
  const accent = ['codex', 'claude', 'opencode', 'scout'].find(name => agent.toLowerCase().startsWith(name))
  const palette: Record<string, string> = {
    k: color('base'), w: color('text'), o: '#AD6518',
    p: accent ? color(accent) : color('wax'),
    y: accent === 'scout' ? color('scout') : color('honey'),
  }
  for (const frame of wings) {
    const canvas = element('canvas')
    canvas.width = canvas.height = 16
    const ctx = canvas.getContext('2d')!
    frame.concat(body).forEach((line, y) => {
      for (let x = 0; x < 16; x++) {
        if (line[x] === '.') continue
        ctx.fillStyle = palette[line[x]]
        ctx.fillRect(x, y, 1, 1)
      }
    })
    sprite.append(canvas)
  }
  return sprite
}
