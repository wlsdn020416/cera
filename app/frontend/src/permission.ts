import type { BlockedWorker } from './blocked'

// 뒤의 인수가 바뀌어도 허용할 수 있는 두 단어 조합만 제안한다.
const prefixes = new Set([
  'npx tsc', 'npx eslint', 'npm test', 'pnpm test', 'yarn test',
  'go test', 'go vet', 'go build', 'cargo check', 'cargo test',
  'git status', 'git diff', 'git log', 'git show', 'git ls-files',
])

export function permissionRule(w: BlockedWorker): string | undefined {
  if (!w.task || w.kind !== 'permission' || !/^claude(?: code)?$/i.test(w.agent ?? '')) return
  const match = /^approve (PowerShell|Bash): +([a-z-]+) +([a-z-]+)(?: [a-zA-Z0-9_./ =,-]*)?$/.exec(w.msg)
  if (!match) return
  const [, tool, command, sub] = match
  const prefix = command + ' ' + sub
  if (prefixes.has(prefix)) return tool + '(' + prefix + ':*)'
  return undefined
}
