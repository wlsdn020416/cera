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
  close: ['#.....#', '.#...#.', '..#.#..', '...#...', '..#.#..', '.#...#.', '#.....#'],
  gear:['...###...', '.#.###.#.', '.#######.', '###...###', '###...###', '###...###', '.#######.', '.#.###.#.', '...###...'],
  arrow: ['....##...', '.....##..', '......##.', '#########', '......##.', '.....##..', '....##...'],
}

function sprite(name: string) {
  const svg = document.createElementNS('http://www.w3.org/2000/svg', 'svg')
  svg.setAttribute('aria-hidden', 'true')
  const rows = icons[name]
  svg.setAttribute('viewBox', `0 0 ${rows[0].length} ${rows.length}`)
  rows.forEach((row, y) => [...row].forEach((key, x) => {
    if (key === '.') return
    const rect = document.createElementNS(svg.namespaceURI, 'rect')
    rect.setAttribute('x', String(x))
    rect.setAttribute('y', String(y))
    rect.setAttribute('width', '1')
    rect.setAttribute('height', '1')
    rect.setAttribute('fill', 'currentColor')
    svg.append(rect)
  }))
  return svg
}

export function paintIcons(root: ParentNode) {
  root.querySelectorAll<HTMLElement>('[data-pixel]').forEach(el => {
    el.replaceChildren(sprite(el.dataset.pixel!))
  })
}
