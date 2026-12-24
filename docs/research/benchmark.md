# 기존 오케스트레이터 조사

> 조사일 2026-12-23–24. 각 도구의 README·문서·패키지 페이지와 목록 사이트를 읽었다. 업체 블로그(Zuse, Cloudroom, Augment)는 자사에 유리하게 쓰였으므로 순위나 평가는 쓰지 않고 사실만 옮겼다. 스타 수와 버전은 조사 시점 값이다. "확인 불가"는 읽은 자료에 없다는 뜻이다.

## 1. 가장 가까운 도구 (자세히 조사)

### herdr-orchestra
- 저장소: https://github.com/arunnarangali/herdr-orchestra · MIT · 베타 · 스타 7 · pi.dev 기준 월 다운로드 약 1.6만, v6.63.x
- 하는 일: lead(LLM)가 계획 → coder 여러 개가 Herdr 패널에서 병렬 구현 → reviewer가 diff 검토 → PR 하나
- 지원: Claude Code, Codex, OpenCode, Amp, Hermes, Antigravity, Pi
- Herdr: `herdr` CLI 사용(`herdr pane list` 등). `hc`는 언급 없음
- 구조: 이벤트 관리자 `orch autopilot`은 "평범한 스크립트", Sentinel은 "AI 없음, 토큰 없음". lead는 LLM. 상태는 `.orchestrate/` 아래 파일(plan.md, task.json, result-N.json, review-N.json, events.jsonl)
- 토큰: lead가 쉬고 있을 때 이벤트를 모아 한 번에 깨움. `orch tokens`로 단계별 입력·캐시·출력 토큰(에이전트 로그에서 읽음). 작업 사이 `/compact`. 시간 예산, 최대 작업 수
- 한계: 공유 모드는 한 번에 하나만 안전, 재부팅 후 `orch resume` 필요, Herdr가 감지 못 하는 에이전트는 상태 보고가 빠짐
- 출처: https://pi.dev/packages/herdr-orchestra?name=lsp , https://herdr-orchestra.vercel.app/docs/quick-start/

### mu
- 저장소: https://github.com/mu-crew/mu · MIT · v7.4.0(2026-12-12) · 스타 2 · 주간 다운로드 약 865
- 하는 일: tmux 또는 Rex 패널의 에이전트 팀을 SQLite 작업 DAG로 조율. 에이전트마다 worktree
- 지원: pi, Claude Code, Codex, Grok, Muse Code
- Herdr: **6.0.0(2026-11-28)에서 herdr 백엔드 제거**
- 구조: README에 "채팅 버스가 아니다"라고 명시. 작업 노트, 점유(claim), 추가만 하는 변경 로그로 조율. 오케스트레이터는 LLM이 레시피를 읽고 `mu` 명령을 부르는 방식
- 대기: `mu wait`가 내 작업의 첫 이벤트(closed, settled, needs you, dead, stalled)까지 막고 JSON 하나를 출력
- 토큰 측정: 확인 불가
- 한계: 메이저 버전마다 DB 스키마 파괴적 변경, 일반 tmux 3.8에서는 상태가 unknown

### adnova muster
- 저장소: https://github.com/Adnova-Group/muster · Apache-2.0 · v0.7.1 · 커밋 1,974 · 스타 2
- 하는 일: 목표를 주면 프로젝트를 감지하고 역할별 팀을 꾸려 실행. Claude Code·Codex 플러그인
- 구조: 결정적 CLI("모델 호출 없음")가 라우팅·웨이브 계산·검증·병합·점수 계산. 계획·평가·실행은 LLM 세션. 상태는 `.muster/runs/<runId>/` 파일
- 토큰·대기: preflight가 여러 단계를 한 번에 처리(요약 2KB 미만), fast-path, 소규모 계획의 리뷰 게이트 묶기. 자체 주장: 첫 실행자까지 메인 턴 "약 14+2N → 약 5"
- 토큰 측정: 직접 재는 명령은 확인 안 됨
- Herdr: 언급 없음
- 출처: https://adnova-group.github.io/muster/reference/commands , https://adnova-group.github.io/muster/guides/install

### Claude Octopus
- 저장소: https://github.com/nyldn/claude-octopus · MIT · v12.2.3
- 하는 일: 여러 모델(Claude, Codex, Antigravity, Copilot 등)에게 같은 일을 시켜 75% 합의를 보는 품질 지향 도구. 4단계(발견·정의·개발·전달)와 품질 게이트
- 구조: 실행은 셸 스크립트(`scripts/orchestrate.sh`), 다른 모델은 헤드리스 CLI로 호출(`codex exec`, `copilot -p` 등). 상태는 `~/.claude-octopus/`, 실행마다 `runs/<id>/run.json`
- 토큰: `/octo:usage` 지출 기록, `OCTOPUS_MAX_COST_USD` 예산 상한, 비용 모드, 기본 휴면 모드
- Cera와의 차이: 토큰을 더 써서 품질을 산다. Cera는 낭비를 줄여 비용과 대기를 산다
- 출처: https://raw.githubusercontent.com/nyldn/claude-octopus/main/README.md , .../docs/ARCHITECTURE.md

### schuettc/muster
- pkg.go.dev에 v0.24.0(2026-10)이 있으나 GitHub 저장소는 404, 라이선스 표시 없음. 비교에서 제외
- 출처: https://pkg.go.dev/github.com/schuettc/muster

## 2. 넓게 조사한 도구

| 도구 | 저장소 | 라이선스 | 형태 | 조율 주체 | 상태 저장 | 토큰·비용 기능 | 비고 |
|---|---|---|---|---|---|---|---|
| Orca | github.com/stablyai/orca | MIT | 데스크톱+모바일 | 확인 불가 | 확인 불가 | 없음 | 기능이 가장 많음 |
| T3 Code | github.com/pingdotgg/t3code | MIT | 데스크톱+웹+모바일 | 하위 작업에 부모 대화 복사 안 함 | — | 없음 | |
| Orchestrator.inc | github.com/OrchestratorInc/agent-orchestrator | Apache-2.0 | 데스크톱+모바일 | LLM 메인 에이전트 | — | 없음 | CI 실패를 담당 작업자에게 되돌림, 텔레메트리 기본 켜짐 |
| Zuse | github.com/opcodehq/zuse | AGPL-3.0 | 데스크톱 | LLM(MCP 도구로 분할) | — | 없음 | |
| Emdash | github.com/generalaction/emdash | Apache-2.0 | 데스크톱 | — | 로컬 SQLite | 없음 | 신규 개발은 비공개 2.0으로 이동했다는 말이 있음 |
| Paseo | github.com/getpaseo/paseo | Apache-2.0 | 데몬+클라이언트 | — | — | 없음 | |
| Parallel Code | github.com/johannesjo/parallel-code | MIT | Electron | — | KANBAN.md | 없음 | 작업별 포트 블록 |
| Claude Squad | github.com/smtg-ai/claude-squad | AGPL-3.0 | TUI(tmux) | 사람이 조작 | — | 없음 | Windows는 WSL |
| Agent Deck | github.com/asheshgoplani/agent-deck | MIT | TUI+웹 | — | — | 비용 대시보드 | Windows는 WSL |
| Caprock | github.com/dspv/caprock | Apache-2.0 | 데스크톱 | — | 로컬 | 세션·PR별 비용 추정(리스트 가격) | |
| cmux | github.com/manaflow-ai/cmux | GPL-3.0 / 서버 BUSL | 터미널 앱 | — | — | 없음 | "해결책이 아닌 부품" |
| herdr | github.com/herdrdev/herdr | Apache-2.0 | 멀티플렉서 | 런타임 | 서버가 세션 유지 | 없음 | working/blocked/idle 상태 |
| ccswarm | github.com/nwiizo/ccswarm | MIT | Rust 워크플로 | 코드(계획→승인→구현→리뷰) | — | 없음 | 단계마다 Herdr 탭 |
| Bernstein | (pypi: bernstein) | Apache-2.0 | 스케줄러 | 코드("조정 루프에 모델 없음") | 서명된 감사 로그 | 없음 | 베타 |
| Concord MCP | github.com/Get-Concord-AI/concord-mcp | MIT | MCP 서버 | 코드 | SQLite(파일 점유, 인계) | 없음 | |
| OpenHands | github.com/OpenHands/OpenHands | MIT | 자체 호스팅 | — | — | — | |
| Gas Town + Beads | (Steve Yegge) | MIT | CLI | 역할 계층(LLM) | git 기반 이슈 트래커 | 없음 | 비용이 매우 크다는 자체 보고 |
| oh-my-opencode | OpenCode 플러그인 | — | 플러그인 | LLM 서브에이전트 | — | 모델 등급 배분 | 커뮤니티 측정: 요청 약 3배 |
| AWS CLI Agent Orchestrator | github.com/awslabs/cli-agent-orchestrator | (확인 필요) | CLI | 감독 LLM | tmux, MCP | 확인 불가 | 큰 회사 프로젝트 |
| zag | docs.rs/zag-cli | (확인 필요) | CLI | 없음(셸 스크립트용 부품) | — | — | |
| beekeep | npm beekeep | (확인 필요) | CLI | 확인 불가 | — | — | "Claude Code와 Codex 팀을 터미널에서 이끈다" |

목록 출처: https://github.com/andyrewlee/awesome-agent-orchestrators , https://openorchestrators.org/ , https://www.zuse.sh/blog/open-source-coding-agent-orchestrators , https://www.cloudroom.dev/blog/open-source-agent-orchestrators

## 3. 토큰 비용 참고 자료
- Anthropic: 자사 멀티에이전트 리서치 시스템이 채팅 대비 토큰 약 15배(Augment 글이 인용, 한 시스템의 측정값). https://www.augmentcode.com/guides/multi-agent-cost-compounding
- 경량 감독자 설계로 GAIA에서 토큰 평균 29.68% 절감(arXiv 2510.26585, Augment 재인용, 원문 미확인)
- oh-my-opencode: 일반 OpenCode 대비 요청 약 3배, 통과율 69% 대 73%(커뮤니티 측정, 방법 미확인)

## 4. 관찰
1. **조율 토큰을 따로 재는 도구가 없다.** 세션·PR 단위 비용 표시가 최대이고, 절감을 측정해 보고한 도구도 없다. → Cera의 가장 큰 차별점
2. **Herdr 연동은 드물다.** herdr-orchestra(`herdr` CLI), ccswarm, 파생 앱 몇 개. `hc`(herdr-core) 네이티브는 확인되지 않았다
3. **"코드가 흐름을 돌리고 LLM은 판단 지점에서만"을 명시한 도구도 드물다.** Bernstein, ccswarm, (부분적으로) herdr-orchestra의 autopilot
4. 격리는 대부분 git worktree. 포트·DB·프로세스는 분리하지 않는다
5. 상태 저장은 제각각(SQLite, git, 파일, 메일박스, MCP). 정답이 없다
6. 여러 도구가 독립적으로 "채팅을 버스로 쓰지 말 것"이라는 같은 결론에 도달했다(mu, herdr-orchestra, muster)

## 5. 도트 그래픽 에이전트 시각화 도구 (2026-12-24 추가)
대부분 Claude Code 훅 이벤트를 받아 캐릭터를 움직이는 구경용이다. 작업 배정이나 결과 승인 기능은 확인되지 않았다(README 미정독, 검색 결과 기준).

| 도구 | 저장소 | 형태 |
|---|---|---|
| Pixel Agents | github.com/pablodelucca/pixel-agents | 터미널 에이전트를 사무실 도트 캐릭터로. 독립 CLI도 있음 |
| Pixel Office | github.com/KalebKE/PixelOffice | 실시간 사무실 시뮬레이션 |
| Clawffice | github.com/ractive/clawffice | Phaser 3 + TypeScript |
| Claude Town | github.com/yazinsai/town | 서부 마을, 도움이 필요하면 알림 |
| Agentis | github.com/gpu-cli/agentis | 레트로 2D |
| Pixel Agent Desk | github.com/Mgpixelart/pixel-agent-desk | Electron 앱 |
| pixtuoid | github.com/IvanWng97/pixtuoid | 터미널(TUI)판 |
| Pixel Agents Codex | github.com/MichaelMa907/pixel-agents-codex | Codex판 |

## 6. herdr-core(hc) API (2026-12-24 조사)
- 라이선스: herdr-core, herdr-app, Herdr TUI 모두 Apache-2.0 (https://github.com/herdrdev/herdr-core , https://herdr.dev)
- 연결: Windows named pipe, Unix 소켓(기본 경로는 docs/security.md, 미조회). `hc connect`가 stdin/stdout으로 같은 프로토콜을 중계 → `ssh box hc connect`로 원격
- 형식: JSON-RPC 2.0, 한 줄에 메시지 하나. `hello`에 `{"framed": true}`를 보내면 프레임 모드. 프레임 `[channel u32 LE][kind u8][len u32 LE][payload]`, kind 0 DATA, 1 CREDIT, 2 CLOSE, 3 RESIZE, 4 FOCUS, 5 FACTS, 6 AUTOMATIC_INPUT, 7 SIZE_CONTROL. `terminal.attach`와 업로드는 프레임 모드 필요
- 메서드(로컬 hc 0.1.23 `hc schema`): hello, server.status/stop/restart, terminal.run/list/get/kill/rm/keep/label/read/attach/send/wait/keys/interrupt/put(+begin/chunk/finish/abort), templates.list, machine.exec/add/list/connect/rename/rm, file.read/write/edit, doc.get/set, events.subscribe, rpc.discover
- terminal.attach: 첫 화면(현재 화면, 선택적 history, 상태와 제목, win32-input-mode 설정) 후 원본 출력. 입력은 DATA 프레임("core는 키를 인코딩하지 않음"), 크기는 RESIZE(u16 cols, u16 rows), 흐름 제어는 256 KiB 크레딧, 4 MiB 이상 뒤처지면 전체 다시 그리기
- events.subscribe: 스냅샷(seq) 후 알림. type: created, lost, restarted, keep, finished, removed, status, turn, title, labels, size, foreground, doc. 15초 heartbeat, 뒤처지면 missed + 새 스냅샷. seq는 core 재시작마다 다시 시작
- 호환: "Status: preview (protocol generation 1, version 0.x)", "The API only grows". released.openrpc.json 비교 테스트로 깨짐 방지
- SDK: 공식 언어별 SDK 확인 안 됨. 서드파티 hc 클라이언트 사례 확인 안 됨(herdr.dev/core에 "휴대폰 앱, 편집기 패널, Stream Deck"을 가능한 예로 언급)
- 출처: https://github.com/herdrdev/herdr-core/blob/master/schema/README.md , https://herdr.dev/core

## 7. skillshare와 herdr-app mod (2026-12-24 조사)
### skillshare
- https://github.com/runkids/skillshare · MIT · Go · 스타 3.8k · v0.38.9. 스킬·에이전트·MCP·훅을 여러 AI CLI에 동기화
- 화면: Go 단일 실행 파일 CLI → `skillshare ui` 웹 대시보드 → Tauri 데스크톱 앱(https://github.com/runkids/skillshare-app, MIT, 같은 대시보드 재사용) → Herdr 패널(herdr-app mod, `skillshare plugin add .../herdr/skillshare-mod --target herdr-app`)
- hc(herdr-core)는 언급 없음. Herdr 연동은 mod 방식
- 패널 UX: 보일 때만 20초마다 새로고침, 숨기면 정지. 행 클릭 → 미리보기·Diff. 충돌 파일은 좌우 비교. 설치 전 보안 감사 기본
- 출처: https://skillshare.runkids.cc/docs/learn/with-herdr , https://skillshare.runkids.cc/docs/getting-started/desktop-app

### herdr-app mod (로컬 herdr-app 0.1.21의 ~/.config/herdr-app/AGENTS.md, herdr.d.ts, gpui-kit.d.ts)
- 언어: JavaScript로 GPUI 요소 기술(gpui-kit). HTML·CSS·웹뷰·Node API·setTimeout 없음
- 할 수 있음: 레이아웃 변경, 패널·대화상자·팝업·떠 있는 블록, 블록 안 살아 있는 터미널, 앱 명령 실행, `exec`(원격 `on`), `hc(args)`, 파일 읽기·쓰기·폴더 감시, URL 요청, mod별·공유 상태, 네이티브 애니메이션
- 데이터: `agents()`(상태 working/blocked/done/idle), `terminals()`, `panes()`, `spaces()`, `focused()`
- 코드 보기: `EditorState` + `Editor`(문법 강조, 줄 번호, 접기, 읽기 전용/편집). `pane.split {mod, props: {file}}`로 뷰어를 패널로 열기
- 기본 제공 mod: `files`(폴더 탐색 + 읽기 전용 미리보기), `changes`(git 변경 파일과 diff), `worktree`, `peek`, `agents` 등
- 구조: `mods/<이름>/main.js`, `mod.json`(`place`, `size`, `focusable`, `palette`). 저장하면 다시 불러옴. 확인은 `herdr-app check`
- 공유: 공개 GitHub 저장소 + `RECIPE.md` + `preview.png` + 토픽 `herdr-mod` → herdr.dev/mods
