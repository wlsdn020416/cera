// 화면 문구. 한국어와 영어를 이 파일에 모으고, 쓰는 쪽은 say로 노드에 묶는다.
// 언어를 바꾸면 묶인 글자만 다시 쓰므로 입력값, 초점, 열린 팝업은 그대로다.
// 데몬이 보낸 글, AI의 답, 사용자가 쓴 글은 여기를 거치지 않는다.

const koNumber = new Intl.NumberFormat('ko-KR')
const enNumber = new Intl.NumberFormat('en-US')
const koDate = new Intl.DateTimeFormat('ko-KR', { dateStyle: 'short', timeStyle: 'short' })
const enDate = new Intl.DateTimeFormat('en-US', { dateStyle: 'short', timeStyle: 'short' })

/** 영어 단수·복수: 1 task, 2 tasks */
const many = (n: number, one: string, more = one + 's') => enNumber.format(n) + ' ' + (n === 1 ? one : more)

const ko = {
  number: (n: number) => koNumber.format(n),
  dateTime: (ms: number) => koDate.format(ms),
  none: '없음',
  close: '닫기',
  saving: '저장하는 중…',
  checking: '확인 중…',
  openTerminal: '터미널 열기',
  needsYou: (n: number) => '확인 필요 ' + n,
  settings: {
    count: (n: number) => n + '개',
    max: '최대',
    parallel: '동시 작업 수',
    parallelHint: '이 프로젝트에만 적용됩니다(기본 2개). 줄여도 진행 중인 작업은 계속됩니다.',
    parallelUnread: (error: string) => '동시 작업 수를 읽지 못했습니다 · ' + error,
    parallelUnsaved: (error: string) => '동시 작업 수를 저장하지 못했습니다 · ' + error,
    parallelCheck: '저장하지 못했습니다. 동시 작업 수를 확인하세요.',
    notify: '알림',
    notifyOn: 'OS 알림 받기',
    notifyHint: '창을 보고 있지 않을 때 답변·확인이 필요하거나 작업이 실패하거나 실행이 끝나면 알립니다. 처음 켜면 운영체제에 Cera 알림을 등록합니다(Windows는 현재 사용자 레지스트리).',
    notifyFailed: (error: string) => '알림을 켜지 못했습니다 · ' + error,
    unsaved: '저장하지 않은 변경이 있습니다.',
    permission: '권한',
    autoHint: '권한 요청을 Claude가 판단합니다. 끄면 파일 편집과 미리 허용한 명령(검사·커밋·보고)만 묻지 않습니다.',
    allowed: '항상 허용한 명령',
    allowedHint: '모든 프로젝트의 Claude 작업자에 적용됩니다.',
    remove: '지우기',
    tools: '도구',
    allTools: '모든 도구',
    allToolsHint: '웹 검색, 하위 에이전트, 할 일 목록 등. 끄면 파일 읽기·편집·셸만 씁니다(약 7k 토큰 절약).',
    bundled: 'Claude Code 기본 스킬',
    bundledHint: '코드 리뷰, 간소화 등',
    mySkills: '내 스킬',
    mySkillsHint: '~/.claude/skills와 프로젝트 .claude/skills',
    claudeSkills: 'claude.ai 스킬',
    plugins: '플러그인',
    pluginSkills: (names: string) => '스킬: ' + names,
    noSkills: '스킬 없음',
    pluginOff: '내 Claude 설정에서는 꺼져 있습니다',
    mcp: 'MCP 서버',
    connectorsUnread: (error: string) => 'claude.ai 커넥터 목록을 못 읽었습니다: ' + error,
    connector: 'claude.ai 커넥터',
    projectServer: '프로젝트 서버',
    myServer: '내 서버',
    tokens: '작업마다 드는 기본 토큰: 모두 끄면 약 12k, 모두 켜면 약 30k',
    checkingMcp: 'MCP 서버 확인 중…',
    loading: '불러오는 중…',
    nothingToSave: '설정을 읽지 못해 저장할 것이 없습니다.',
    saved: '저장했습니다. 다음 작업부터 적용됩니다.',
    savedParallelOnly: '동시 작업 수만 저장했습니다. 작업자 설정은 읽지 못해 그대로 두었습니다.',
  },
  skills: {
    title: '스킬 공유',
    hint: 'claude.ai 계정 스킬은 제외됩니다.',
    review: '바뀔 내용 확인',
    apply: '이대로 동기화',
    cancel: '취소',
    skill: '스킬',
    empty: '설치된 스킬이 없습니다.',
    states: { shared: '공유', local: '직접', plugin: '플러그인' },
    actions: { add: '추가', update: '갱신', remove: '삭제', keep: '그대로 둠' },
    shareUnread: (error: string) => 'skillshare를 읽지 못했습니다 · ' + error,
    install: '동기화하려면 [앱 상태·알림]의 [환경 점검]에서 skillshare를 설정하세요.',
    init: '동기화하려면 [앱 상태·알림]의 [환경 점검]에서 skillshare를 초기화하세요.',
    noChanges: '바뀔 내용이 없습니다.',
    scope: '이 컴퓨터의 모든 프로젝트에 적용됩니다. 직접 둔 폴더는 덮어쓰지 않습니다.',
    changes: (n: number) => `동기화할 내용이 ${n}건 있습니다.`,
    synced: '모두 동기화되어 있습니다.',
    checking: '스킬을 확인하는 중…',
    unread: (error: string) => '스킬을 읽지 못했습니다 · ' + error,
    syncing: '동기화하는 중…',
    done: '동기화했습니다.',
    doneWith: (warnings: string) => '동기화했습니다. 확인할 내용: ' + warnings,
    failed: (error: string) => '동기화하지 못했습니다 · ' + error,
  },
  setup: {
    states: { ok: '✓ 준비됨', missing: '설치 필요', login: '로그인 필요', init: '초기화 필요' },
    later: '나중에',
    required: '필수',
    optional: '선택',
    guide: '설치 안내 열기',
    allReady: '모두 준비되었습니다.',
    needRequired: '필수 항목이 준비되어야 작업을 맡길 수 있습니다.',
    requiredReady: '필수 항목은 모두 준비되었습니다.',
    unknown: '확인하지 못했습니다',
    ready: '모두 준비됨',
    requiredLeft: (names: string) => '필수 준비 필요 · ' + names,
    optionalLeft: (names: string) => '선택 항목 준비 안 됨 · ' + names,
    alert: (names: string) => '필수 프로그램 준비 필요 · ' + names,
    alertUnknown: '환경 점검 실패 · 다시 확인',
    checking: '확인하는 중…',
    failed: (error: string) => '확인하지 못했습니다 · ' + error,
    fixing: (name: string) => `${name} 설정 중… `,
    installing: (name: string) => `${name} 설정 중… 설치에는 몇 분 걸릴 수 있습니다.`,
    waiting: '열린 창에서 마무리하고 돌아오면 다시 확인합니다.',
  },
  update: {
    phases: { downloading: '내려받는 중…', verifying: '검증 중…', installing: '설치 준비 중…', restarting: '다시 시작하는 중…' },
    alertPercent: (percent: number) => '업데이트 ' + percent + '%',
    alertActive: '업데이트 중',
    alertFailed: '업데이트 실패',
    found: (version: string) => '새 버전 ' + version,
    lastFailed: (error: string) => '지난 설치 실패 · ' + error,
    notInstallable: '앱에서 설치할 수 없습니다',
    install: '업데이트',
    dev: '개발 빌드는 확인하지 않습니다',
    never: '확인 전',
    latest: '최신 버전',
    lastCheck: (date: string) => '마지막 확인 ' + date,
    unsaved: (error: string) => '저장하지 못했습니다 · ' + error,
  },
  blocked: {
    kinds: { permission: '실행 승인을 기다립니다', question: '질문에 대한 답을 기다립니다', auth: '인증을 기다립니다', trust: '폴더 신뢰 여부를 묻고 있습니다' },
    other: '확인을 기다립니다',
    replies: { yes: '예를 보냈습니다', no: '아니오를 보냈습니다', always: '항상 허용하고 예를 보냈습니다' },
    ruleUnsaved: '규칙을 저장하지 못했습니다. Cera 데몬 버전을 확인하세요.',
    changed: '규칙은 저장했지만 질문이 이미 바뀌었습니다.',
    original: '질문 원문',
    yes: '예',
    no: '아니오',
    always: '항상 허용',
    alwaysHint: (rule: string) => '모든 프로젝트의 다음 Claude 작업자부터 허용 · ' + rule,
    sending: '보내는 중…',
    unreadable: (status: string) => status + ' · 원문은 터미널에서 확인하세요',
    notice: (label: string) => '답변 필요 · ' + label,
  },
  cost: {
    tasks: '작업',
    judgment: '판단',
    empty: '측정된 실행이 없습니다',
    unread: '측정값을 읽지 못함',
    run: (id: number) => `실행 #${id}`,
    limits: (hours: number, percent: number, weekly: number) => ` · Codex 한도: ${hours}시간 ${percent}%, 주간 ${weekly}%`,
    sessions: (n: number) => `세션 ${n}개`,
    calls: (n: number) => `호출 ${n}번`,
    total: (n: number) => `전체 ${koNumber.format(n)} 토큰`,
    inOut: (input: number, output: number) => `입력(캐시 제외) ${koNumber.format(input)}, 출력 ${koNumber.format(output)}`,
    cache: (read: number, write: number) => `캐시 읽기 ${koNumber.format(read)}, 캐시 쓰기 ${koNumber.format(write)}`,
  },
  goals: {
    runStates: { draft: '계획 확인 전', queued: '시작 전', running: '진행 중', paused: '멈춤', done: '작업 완료', cancelled: '취소' },
    stageStates: { done: '✓ 완료', landed: '합쳐짐 · 완료 확인 필요', going: '◆ 진행 중', ready: '○ 시작 가능', waiting: '⏳ 앞 단계 대기' },
    example: '예: 반품 사진을 올리면 손상 여부를 판별하고 관리자가 확인하는 서비스를 만들고 싶어',
    archive: '목록에서 빼기',
    archiveSure: '한 번 더 누르면 뺍니다',
    split: '단계 나누기',
    confirm: '이대로 확정',
    back: '뒤로',
    planning: '계획을 세우는 중입니다',
    progress: '단계 진행률',
    draft: (stages: number) => '초안 · ' + stages + '단계',
    done: (done: number, stages: number) => done + '/' + stages + ' 단계 완료',
    doneTokens: (done: number, stages: number, tokens: number) => done + '/' + stages + ' 단계 완료 · 누적 ' + koNumber.format(tokens) + ' 토큰',
    intro: '단계로 나누고, 단계마다 계획해 실행합니다.',
    doneWhen: (text: string) => '완료 기준: ' + text,
    merged: '합쳐짐',
    run: (id: number, state: string, merged: number, tasks: number) => '실행 #' + id + ' · ' + state + ' · 작업 ' + merged + '/' + tasks,
    undoDone: '완료 취소',
    planMore: '작업 더 계획하기',
    planStage: '이 단계 계획하기',
    stageTitle: (goal: string, seq: number, title: string) => goal + ' · ' + seq + '단계 ' + title,
    markDone: '완료로 표시',
    markDoneSure: '합친 실행이 없습니다. 그래도 완료',
    draftNote: '초안입니다. [단계 고치기]에서 확정하세요.',
    want: '이루고 싶은 큰 목표',
    addDocs: '📄 참고 문서 넣기',
    docsHint: '코드는 읽지 않습니다. 기획서나 설계 문서를 넣으면 더 정확하지만 토큰을 더 씁니다.',
    stageName: '단계 이름',
    stageGoal: '이 단계에서 만들 것',
    stageWhen: '완료 기준',
    stageNameOf: (n: number) => n + '단계 이름',
    stageGoalOf: (n: number) => n + '단계 목표',
    stageWhenOf: (n: number) => n + '단계 완료 기준',
    up: '앞으로',
    down: '뒤로',
    remove: '빼기',
    locked: '이미 시작했거나 끝난 단계입니다',
    depends: '먼저 끝낼 단계',
    discard: '고친 내용 버리기',
    addStage: '+ 단계 추가',
    name: '큰 목표 이름',
    splitting: '단계를 나누는 중… (1분 정도 소요)',
    unread: (error: string) => '큰 목표 조회 실패 · ' + error,
  },
  side: {
    tasks: '고른 실행의 작업',
    archived: (n: number) => '치운 실행 ' + n,
    restore: '되돌리기',
    restoreOf: (title: string) => title + ' 되돌리기',
    archive: '목록에서 치우기',
  },
  folder: {
    noCommit: (path: string) => `${path} 은(는) git 저장소지만 커밋이 하나도 없습니다. 빈 첫 커밋을 만들까요? (파일은 커밋하지 않습니다)`,
    noGit: (path: string) => `${path} 은(는) git 저장소가 아닙니다. git 저장소를 만들고 빈 첫 커밋을 만들까요? (파일은 커밋하지 않습니다)`,
    busy: '다른 처리가 끝난 뒤 다시 여세요.',
    failed: (error: string) => '폴더 열기 실패 · ' + error,
    remove: (path: string) => `${path} 을(를) Cera 프로젝트 목록에서 뺄까요?`,
  },
  terminal: {
    openFailed: (error: string) => '터미널 열기 실패 · ' + error,
    closeFailed: (error: string) => '터미널 닫기 실패 · ' + error,
    ended: (title: string) => '⌨ ' + title + ' 터미널이 끝났습니다',
  },
  workers: {
    task: (id: number) => '작업 #' + id,
  },
  bridge: {
    hcUnknown: 'hc 확인 불가',
    hcOn: 'hc 연결됨',
    hcOff: 'hc 끊김',
    lost: '데몬 연결 끊김 · 3초 후 다시 연결합니다.',
    connecting: '데몬에 연결하는 중…',
    noProject: '프로젝트 없음',
    preview: '브라우저 미리보기 · Cera 앱에서 열어야 연결됩니다.',
  },
  diff: {
    empty: '변경된 파일이 없습니다.',
    files: (n: number) => '변경 파일 ' + n,
    truncated: '일부 변경만 표시됩니다.',
  },
}

/** 두 언어가 모두 갖춰야 하는 문구. 한쪽에 빠지거나 남으면 타입 검사에서 실패한다. */
export type Messages = typeof ko

const en: Messages = {
  number: n => enNumber.format(n),
  dateTime: ms => enDate.format(ms),
  none: 'None',
  close: 'Close',
  saving: 'Saving…',
  checking: 'Checking…',
  openTerminal: 'Open terminal',
  needsYou: n => 'Needs you: ' + n,
  settings: {
    count: n => String(n),
    max: 'Up to',
    parallel: 'Tasks at once',
    parallelHint: 'For this project only (default 2). Lowering it does not stop tasks in progress.',
    parallelUnread: error => 'Could not read tasks at once · ' + error,
    parallelUnsaved: error => 'Could not save tasks at once · ' + error,
    parallelCheck: 'Not saved. Check tasks at once.',
    notify: 'Notifications',
    notifyOn: 'Get OS notifications',
    notifyHint: 'Tells you when you are away and something needs you, a task fails, or a run ends. The first time, Cera is registered with your OS (on Windows, in the current user registry).',
    notifyFailed: error => 'Could not turn on notifications · ' + error,
    unsaved: 'You have unsaved changes.',
    permission: 'Permissions',
    autoHint: 'Claude decides on permission requests. When off, only file edits and pre-allowed commands (check, commit, report) skip asking.',
    allowed: 'Always allowed commands',
    allowedHint: 'For Claude workers in all projects.',
    remove: 'Remove',
    tools: 'Tools',
    allTools: 'All tools',
    allToolsHint: 'Web search, subagents, to-do list and more. When off, only file read, edit and shell (saves about 7k tokens).',
    bundled: 'Claude Code built-in skills',
    bundledHint: 'Code review, simplify and more',
    mySkills: 'My skills',
    mySkillsHint: '~/.claude/skills and the project .claude/skills',
    claudeSkills: 'claude.ai skills',
    plugins: 'Plugins',
    pluginSkills: names => 'Skills: ' + names,
    noSkills: 'No skills',
    pluginOff: 'Off in your Claude settings',
    mcp: 'MCP servers',
    connectorsUnread: error => 'Could not read claude.ai connectors: ' + error,
    connector: 'claude.ai connector',
    projectServer: 'Project server',
    myServer: 'My server',
    tokens: 'Base tokens per task: about 12k all off, 30k all on',
    checkingMcp: 'Checking MCP servers…',
    loading: 'Loading…',
    nothingToSave: 'Settings could not be read, so there is nothing to save.',
    saved: 'Saved. Applies from the next task.',
    savedParallelOnly: 'Saved tasks at once only. Worker settings could not be read, so they are unchanged.',
  },
  skills: {
    title: 'Skill sharing',
    hint: 'claude.ai account skills are not included.',
    review: 'Preview changes',
    apply: 'Sync these',
    cancel: 'Cancel',
    skill: 'Skill',
    empty: 'No skills installed.',
    states: { shared: 'Shared', local: 'Own', plugin: 'Plugin' },
    actions: { add: 'Add', update: 'Update', remove: 'Delete', keep: 'Keep' },
    shareUnread: error => 'Could not read skillshare · ' + error,
    install: 'To sync, set up skillshare in the setup check on the app status tab.',
    init: 'To sync, initialize skillshare in the setup check on the app status tab.',
    noChanges: 'Nothing to change.',
    scope: 'Applies to all projects on this computer. Your own folders are not overwritten.',
    changes: n => many(n, 'change') + ' to sync.',
    synced: 'Everything is in sync.',
    checking: 'Checking skills…',
    unread: error => 'Could not read skills · ' + error,
    syncing: 'Syncing…',
    done: 'Synced.',
    doneWith: warnings => 'Synced. Please check: ' + warnings,
    failed: error => 'Could not sync · ' + error,
  },
  setup: {
    states: { ok: '✓ Ready', missing: 'Not installed', login: 'Sign-in needed', init: 'Setup needed' },
    later: 'Later',
    required: 'Required',
    optional: 'Optional',
    guide: 'Open install guide',
    allReady: 'Everything is ready.',
    needRequired: 'Set up the required items to start tasks.',
    requiredReady: 'All required items are ready.',
    unknown: 'Could not check',
    ready: 'All ready',
    requiredLeft: names => 'Required, not ready · ' + names,
    optionalLeft: names => 'Optional, not ready · ' + names,
    alert: names => 'Required programs not ready · ' + names,
    alertUnknown: 'Setup check failed · Check again',
    checking: 'Checking…',
    failed: error => 'Could not check · ' + error,
    fixing: name => `Setting up ${name}…`,
    installing: name => `Setting up ${name}… This may take a few minutes.`,
    waiting: 'Finish in the open window. Cera checks again when you return.',
  },
  update: {
    phases: { downloading: 'Downloading…', verifying: 'Verifying…', installing: 'Preparing to install…', restarting: 'Restarting…' },
    alertPercent: percent => 'Update ' + percent + '%',
    alertActive: 'Updating',
    alertFailed: 'Update failed',
    found: version => 'New version ' + version,
    lastFailed: error => 'Last install failed · ' + error,
    notInstallable: 'Cannot be installed from the app',
    install: 'Update',
    dev: 'Development builds are not checked',
    never: 'Not checked yet',
    latest: 'Up to date',
    lastCheck: date => 'Last checked ' + date,
    unsaved: error => 'Could not save · ' + error,
  },
  blocked: {
    kinds: { permission: 'Waiting for your approval', question: 'Waiting for your answer', auth: 'Waiting for sign-in', trust: 'Asking if you trust this folder' },
    other: 'Waiting for you',
    replies: { yes: 'Sent yes', no: 'Sent no', always: 'Always allowed and sent yes' },
    ruleUnsaved: 'Could not save the rule. Check the Cera daemon version.',
    changed: 'The rule was saved, but the question has already changed.',
    original: 'Original question',
    yes: 'Yes',
    no: 'No',
    always: 'Always allow',
    alwaysHint: rule => 'Allow from the next Claude worker in all projects · ' + rule,
    sending: 'Sending…',
    unreadable: status => status + ' · See the terminal for details',
    notice: label => 'Answer needed · ' + label,
  },
  cost: {
    tasks: 'Tasks',
    judgment: 'Judgment',
    empty: 'No measured runs',
    unread: 'Could not read usage',
    run: id => `Run #${id}`,
    limits: (hours, percent, weekly) => ` · Codex limits: ${hours}h ${percent}%, weekly ${weekly}%`,
    sessions: n => many(n, 'session'),
    calls: n => many(n, 'call'),
    total: n => many(n, 'token') + ' total',
    inOut: (input, output) => `Input (no cache) ${enNumber.format(input)}, output ${enNumber.format(output)}`,
    cache: (read, write) => `Cache read ${enNumber.format(read)}, cache write ${enNumber.format(write)}`,
  },
  goals: {
    runStates: { draft: 'Plan not confirmed', queued: 'Not started', running: 'In progress', paused: 'Paused', done: 'Tasks done', cancelled: 'Cancelled' },
    stageStates: { done: '✓ Done', landed: 'Merged · Confirm done', going: '◆ In progress', ready: '○ Ready to start', waiting: '⏳ Waiting for earlier stage' },
    example: 'e.g. A service that detects damage in return photos and lets an admin confirm it',
    archive: 'Remove from list',
    archiveSure: 'Press again to remove',
    split: 'Split into stages',
    confirm: 'Confirm',
    back: 'Back',
    planning: 'A plan is being made',
    progress: 'Stage progress',
    draft: stages => 'Draft · ' + many(stages, 'stage'),
    done: (done, stages) => done + '/' + many(stages, 'stage') + ' done',
    doneTokens: (done, stages, tokens) => done + '/' + many(stages, 'stage') + ' done · ' + many(tokens, 'token') + ' so far',
    intro: 'Split it into stages, then plan and run each stage.',
    doneWhen: text => 'Done when: ' + text,
    merged: 'Merged',
    run: (id, state, merged, tasks) => 'Run #' + id + ' · ' + state + ' · ' + merged + '/' + many(tasks, 'task'),
    undoDone: 'Undo done',
    planMore: 'Plan more tasks',
    planStage: 'Plan this stage',
    stageTitle: (goal, seq, title) => goal + ' · Stage ' + seq + ' ' + title,
    markDone: 'Mark as done',
    markDoneSure: 'No merged run. Mark as done anyway',
    draftNote: 'This is a draft. Edit the stages to confirm it.',
    want: 'Your milestone',
    addDocs: '📄 Add documents',
    docsHint: 'Code is not read. Adding specs or design documents is more accurate but uses more tokens.',
    stageName: 'Stage name',
    stageGoal: 'What to build in this stage',
    stageWhen: 'Done when',
    stageNameOf: n => 'Stage ' + n + ' name',
    stageGoalOf: n => 'Stage ' + n + ' goal',
    stageWhenOf: n => 'Stage ' + n + ' done when',
    up: 'Move up',
    down: 'Move down',
    remove: 'Remove',
    locked: 'This stage has already started or is done',
    depends: 'Finish first',
    discard: 'Discard edits',
    addStage: '+ Add stage',
    name: 'Milestone name',
    splitting: 'Splitting into stages… (about 1 minute)',
    unread: error => 'Could not load milestones · ' + error,
  },
  side: {
    tasks: 'Tasks in the selected run',
    archived: n => 'Archived runs: ' + n,
    restore: 'Restore',
    restoreOf: title => 'Restore ' + title,
    archive: 'Archive',
  },
  folder: {
    noCommit: path => `${path} is a git repository with no commits. Create an empty first commit? (Your files are not committed.)`,
    noGit: path => `${path} is not a git repository. Create one with an empty first commit? (Your files are not committed.)`,
    busy: 'Try again when the current work is finished.',
    failed: error => 'Could not open folder · ' + error,
    remove: path => `Remove ${path} from the Cera project list?`,
  },
  terminal: {
    openFailed: error => 'Could not open terminal · ' + error,
    closeFailed: error => 'Could not close terminal · ' + error,
    ended: title => '⌨ ' + title + ' terminal ended',
  },
  workers: {
    task: id => 'Task #' + id,
  },
  bridge: {
    hcUnknown: 'hc unknown',
    hcOn: 'hc connected',
    hcOff: 'hc disconnected',
    lost: 'Daemon disconnected · Reconnecting in 3 seconds.',
    connecting: 'Connecting to the daemon…',
    noProject: 'No projects',
    preview: 'Browser preview · Open in the Cera app to connect.',
  },
  diff: {
    empty: 'No changed files.',
    files: n => many(n, 'changed file'),
    truncated: 'Only some changes are shown.',
  },
}

export const messages = { ko, en }
export type Language = keyof typeof messages

/** 보일 때마다 지금 언어로 만드는 글. 값은 함수 안에 담아 둔다. */
export type Words = (m: Messages) => string

let current: Language = 'ko'
const listeners = new Set<(language: Language) => void>()

export const language = () => current

/** 지금 언어의 문구. 화면에 남는 글은 이 값을 저장하지 말고 say로 묶는다. */
export const words = () => messages[current]

/** 상태 값에 맞는 문구. 모르는 값이면 undefined */
export const lookup = (table: Record<string, string>, key: string): string | undefined =>
  Object.hasOwn(table, key) ? table[key] : undefined

type Slot = 'text' | 'title' | 'aria-label' | 'placeholder'

// 화면에서 사라진 노드는 붙들지 않는다.
const bound = new WeakMap<Node, Map<Slot, Words>>()
const nodes = new Set<WeakRef<Node>>()
const gone = new FinalizationRegistry<WeakRef<Node>>(ref => { nodes.delete(ref) })

function put(node: Node, slot: Slot, text: string) {
  if (slot === 'text') node.textContent = text
  else (node as Element).setAttribute(slot, text)
}

const read = (node: Node, slot: Slot) => slot === 'text' ? node.textContent : (node as Element).getAttribute(slot)

/**
 * 노드에 글을 쓴다. 함수로 주면 언어가 바뀔 때 그 자리만 다시 쓰고, 문자열로 주면 번역하지 않는 글로 보고 묶음을 푼다.
 * 한 번 say로 쓴 자리는 늘 say로 써야 지난 문구가 되살아나지 않는다.
 */
export function say<T extends Node>(node: T, text: Words | string, slot: Slot = 'text'): T {
  const slots = bound.get(node)
  if (typeof text === 'string') {
    slots?.delete(slot)
    put(node, slot, text)
    return node
  }
  if (slots) slots.set(slot, text)
  else {
    bound.set(node, new Map([[slot, text]]))
    const ref = new WeakRef<Node>(node)
    nodes.add(ref)
    gone.register(node, ref)
  }
  put(node, slot, text(words()))
  return node
}

/** 글을 묶은 새 요소 */
export function worded<K extends keyof HTMLElementTagNameMap>(tag: K, text: Words | string, style?: string) {
  const node = document.createElement(tag)
  if (style) node.className = style
  return say(node, text)
}

/** 화면에 보일 이유를 담은 오류. message는 읽을 때의 언어로 나온다. */
export class WordsError extends Error {
  readonly words: Words
  constructor(text: Words) {
    super()
    this.words = text
    Object.defineProperty(this, 'message', { get: () => text(words()) })
  }
}

/** 언어가 바뀐 뒤에 부른다. 돌려준 함수를 부르면 그만 알린다. */
export function onLanguage(listener: (language: Language) => void) {
  listeners.add(listener)
  return () => { listeners.delete(listener) }
}

export function setLanguage(next: Language) {
  if (next === current) return
  current = next
  document.documentElement.lang = next
  for (const ref of nodes) {
    const node = ref.deref()
    for (const [slot, text] of (node && bound.get(node)) ?? []) {
      const value = text(words())
      if (read(node!, slot) !== value) put(node!, slot, value)
    }
  }
  for (const listener of [...listeners]) listener(next)
}
