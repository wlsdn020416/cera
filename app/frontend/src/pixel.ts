import { restingBee } from './sprites'

const icons: Record<string, string[]> = {
  card: ['#########','#.......#','#.#####.#','#.......#','#.###...#','#.......#','#########'],
  spark: ['....#....','....#....','...###...','..#####..','#########','..#####..','...###...','....#....','....#....'],
  folder: ['####......', '#...######', '#........#', '##########', '#........#', '#........#', '#........#', '##########'],
  terminal: ['##........', '.##.......', '..##......', '...##.....', '..##......', '.##.......', '##...#####'],
  hive: ['....###....', '...#...#...', '...#...#...', '....###....', '.###...###.', '#...#.#...#', '#...#.#...#', '.###...###.'],
  lock: ['..###..', '.#...#.', '.#...#.', '#######', '###.###', '###.###', '#######'],
  side: ['##########', '#..#.....#', '#..#.....#', '#..#.....#', '#..#.....#', '#..#.....#', '##########'],
  more: ['.........', '.........', '.........', '#...#...#', '.........', '.........', '.........'],
  plus: ['...#...', '...#...', '...#...', '#######', '...#...', '...#...', '...#...'],
  gear: ['...###...', '.#.###.#.', '.#######.', '###...###', '###...###', '###...###', '.#######.', '.#.###.#.', '...###...'],
  arrow: ['....##...', '.....##..', '......##.', '#########', '......##.', '.....##..', '....##...'],
}

const wax = ['..oooo..', '.oyyyyo.', 'oy....yo', 'oy....yo', 'oy....yo', '.oyyyyo.', '..oooo..']
const spark = ['.y.', 'yyy', '.y.']
const trail = ['...oo.........', '..o..o.....oo.', 'o.o..o..oo....', '...oo.........']

function sprite(name: string) {
  const palette: Record<string, string> = {
    y: 'var(--honey)', o: '#bd7626', k: 'var(--base)', w: 'var(--text)', p: 'var(--wax)', '#': 'currentColor',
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
    draw(restingBee, 16, 3)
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
