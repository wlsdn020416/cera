// 앱을 다시 켜도 고른 것이 유지되도록 화면 선택을 localStorage에 남긴다(WebView 사용자 폴더에 저장된다).
// 저장소를 못 쓰거나 내용이 깨졌으면 기억이 없는 것으로 본다.

export interface Choice {
  run?: number
  task?: number
  address?: string // 작업 목록에 없는 터미널을 골랐을 때
}

const key = (name: string) => 'cera:' + name

function load(name: string): unknown {
  try { return JSON.parse(localStorage.getItem(key(name)) ?? 'null') } catch { return null }
}

function save(name: string, value: unknown) {
  try { localStorage.setItem(key(name), JSON.stringify(value)) } catch { /* 기억하지 못해도 동작은 같다 */ }
}

export const savedProject = () => {
  const value = load('project')
  return typeof value === 'string' ? value : ''
}
export const saveProject = (path: string) => save('project', path)

export const savedAll = () => load('all') === true
export const saveAll = (all: boolean) => save('all', all)

export function savedChoice(project: string): Choice {
  const value = load('choice:' + project)
  return value && typeof value === 'object' ? value as Choice : {}
}
export const saveChoice = (project: string, choice: Choice) => save('choice:' + project, choice)

// 마지막으로 저장한 언어. 원본은 데몬 쪽에 있고, 읽지 못했을 때만 쓴다.
export const rememberedLanguage = () => load('language')
export const rememberLanguage = (choice: string) => save('language', choice)

// 사이드바와 작업 패널을 펼쳐 두었는지
export function savedPanels() {
  const value = load('panels') as { side?: unknown, work?: unknown } | null
  return { side: value?.side === true, work: value?.work === true }
}
export const savePanels = (open: { side: boolean, work: boolean }) => save('panels', open)

// 환경 점검 창에서 [나중에]로 넘긴 항목("이름:상태"). 상태가 달라지면 다시 묻는다.
export const savedSetupSeen = (): string[] => {
  const value = load('setup-seen')
  return Array.isArray(value) ? value.filter(v => typeof v === 'string') : []
}
export const saveSetupSeen = (items: string[]) => save('setup-seen', items)

// 업데이트 창에서 이미 본 지난 설치 실패의 시각
export const savedUpdateSeen = () => {
  const value = load('update-seen')
  return typeof value === 'number' ? value : 0
}
export const saveUpdateSeen = (ms: number) => save('update-seen', ms)
