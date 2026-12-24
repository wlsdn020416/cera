// 한 칸이 한 픽셀이다. 같은 벌에 에이전트별로 다른 날개 색을 입힌다.
const bee = [
  '...www..www.....',
  '..wpppwwpppw....',
  '..wpppwwpppw.y.y',
  '...wppwwppw..o.o',
  '....ooooooo.ooo.',
  '...oyykkyykkwyyo',
  '..oyyykkyykkyyyy',
  'ooyyyykkyykkyyky',
  '..oyyykkyykkyyky',
  '...oookkookkyyyo',
  '....ooooooooooo.',
  '.....o....o.....',
]

const icons: Record<string, string[]> = {
  bee,
  folder: ['####......', '#...######', '#........#', '##########', '#........#', '#........#', '#........#', '##########'],
  down: ['##....##', '.##..##.', '..####..', '...##...'],
  terminal: ['##........', '.##.......', '..##......', '...##.....', '..##......', '.##.......', '##...#####'],
  hive: ['....###....', '...#...#...', '...#...#...', '....###....', '.###...###.', '#...#.#...#', '#...#.#...#', '.###...###.'],
  lock: ['..###..', '.#...#.', '.#...#.', '#######', '###.###', '###.###', '#######'],
  pin: ['..###..', '.#...#.', '#..#..#', '#..#..#', '.#...#.', '..#.#..', '...#...'],
  pencil: ['......##.', '.....#.##', '....#.#.#', '...#.#.#.', '..#...#..', '.#...#...', '#.#.#....', '#..#.....', '###......'],
  arrow: ['....##...', '.....##..', '......##.', '#########', '......##.', '.....##..', '....##...'],
}

const wax = ['..oooo..', '.oyyyyo.', 'oy....yo', 'oy....yo', 'oy....yo', '.oyyyyo.', '..oooo..']
const spark = ['.y.', 'yyy', '.y.']
const trail = ['...oo.........', '..o..o.....oo.', 'o.o..o..oo....', '...oo.........']

function sprite(name: string, wing = '#b7e2e6') {
  const palette: Record<string, string> = {
    y: '#ffc445', o: '#bd7626', k: '#130f0b', w: '#fff6d9', p: wing, '#': 'currentColor',
  }
  const svg = document.createElementNS('http://www.w3.org/2000/svg', 'svg')
  svg.setAttribute('aria-hidden', 'true')
  function draw(rows: string[], x: number, y: number) {
    rows.forEach((row, i) => [...row].forEach((key, j) => {
      if (key === '.') return
      const rect = document.createElementNS(svg.namespaceURI, 'rect')
      rect.setAttribute('x', String(x + j))
      rect.setAttribute('y', String(y + i))
      rect.setAttribute('width', '1')
      rect.setAttribute('height', '1')
      rect.setAttribute('fill', palette[key])
      svg.append(rect)
    }))
  }
  if (name === 'scene') {
    svg.setAttribute('viewBox', '0 0 56 24')
    draw(trail, 0, 13)
    draw(bee, 16, 4)
    draw(wax, 36, 8)
    draw(wax, 43, 4)
    draw(wax, 43, 12)
    draw(spark, 9, 4)
    draw(spark, 31, 19)
    draw(spark, 53, 10)
  } else {
    const rows = icons[name]
    svg.setAttribute('viewBox', `0 0 ${rows[0].length} ${rows.length}`)
    draw(rows, 0, 0)
  }
  return svg
}

export function paintIcons(root: ParentNode) {
  root.querySelectorAll<HTMLElement>('[data-pixel]').forEach(el => {
    el.replaceChildren(sprite(el.dataset.pixel!))
  })
}

export function workerBee(agent: string) {
  const wings = ['#b7e2e6', '#eca780', '#b8c5ff', '#abe1ab', '#efaeca']
  let hash = 0
  for (const c of agent) hash = (hash * 31 + c.charCodeAt(0)) % wings.length
  return sprite('bee', wings[hash])
}
