# Cera

Cera는 Claude Code와 Codex에 코딩 작업을 나눠 맡기는 데스크톱 앱과 CLI입니다. 정찰벌이 목표를 작업으로 나누고, 일벌이 각자 분리된 Git worktree에서 코드를 수정합니다. 사용자는 작업별 변경 내용을 검토하고 승인한 결과를 시작 브랜치에 합칩니다.

## 설치와 빌드

Git, Go 1.26 이상, Node.js와 npm, Wails v2 CLI, herdr-core(`hc`)가 필요합니다. Herdr 앱은 선택 사항입니다. 계획과 작업에 사용할 Claude Code(`claude`)와 Codex(`codex`)를 설치하고 각 CLI에서 로그인하세요. 기본 충돌 해결 작업자는 Claude입니다.

저장소 루트에서 다음 명령을 한 줄씩 실행합니다. Wails가 이미 설치돼 있으면 첫 줄은 건너뜁니다.

```powershell
go install github.com/wailsapp/wails/v2/cmd/wails@latest
wails doctor
go build -o bin/cera.exe ./cmd/cera
./bin/cera.exe daemon status
cd app
wails dev
```

`wails doctor`에서 누락된 빌드 도구를 확인하고, 데몬 상태에서 hc 연결을 확인하세요. Wails가 프런트엔드 의존성을 설치합니다. 개발 모드 대신 앱을 빌드하려면 `app`에서 `wails build`를 실행하세요. 앱은 CLI 실행 파일을 환경 변수 `CERA_BIN`, 앱 옆, 개발 저장소의 `bin/`, PATH 순으로 찾습니다.

## 첫 프로젝트에서 변경 사항 합치기

1. **폴더 열기**로 커밋이 있는 Git 저장소를 등록합니다. 합칠 브랜치(예를 들어 main)를 먼저 체크아웃하고 작업 내용을 커밋해 두세요. Git 저장소가 없는 폴더에서는 터미널만 쓸 수 있습니다.
2. 하단 입력창에 “검색어가 비었을 때 안내 문구를 표시하고 회귀 테스트를 추가해 줘”처럼 목표를 적고 Enter를 누릅니다.
3. **정찰벌 계획**에서 작업별 지시, 담당 에이전트와 검사 명령을 확인하고 **이대로 실행**을 누릅니다. 편집 내용은 자동 저장되며 닫으면 초안으로 남습니다.
4. 작업자가 권한을 요청하면 명령을 읽고 **예** 또는 **아니오**로 답합니다. **터미널 열기**로 문맥을 확인하거나 **나중에**로 미룰 수 있습니다.
5. 작업 완료 후 승인 팝업에서 **검토하기**를 눌러 Diff와 보고를 확인합니다. 승인하면 해당 작업이 실행 브랜치에 합쳐집니다. 수정할 부분이 있으면 의견과 함께 반려하세요.
6. 실행이 끝나면 **main에 합치기**를 누르고 내용을 확인한 뒤 **합치기**를 누릅니다. 충돌이 있으면 **main 받아와 충돌 풀기**를 선택하세요. Claude가 실행 worktree에서 충돌을 해결하면 결과를 검토하고 다시 합칩니다.

## 작업자 설정과 Windows 알림

**⚙ 설정**에서 동시 작업 수와 Claude 작업자의 권한, 도구, 스킬, 플러그인, MCP 서버를 고릅니다. 작업자 옵션은 저장 후 새로 시작하는 작업자부터 적용됩니다.

일부 Claude 명령에는 **항상 허용**이 표시됩니다. 예를 들어 PowerShell에서 `npx tsc --noEmit -p .`를 항상 허용하면 이번 요청에 예로 답하고, 이후 **모든 프로젝트**에서 새 Claude 작업자가 `PowerShell(npx tsc:*)` 규칙을 받습니다. 뒤의 인수가 달라도 허용되므로 범위를 확인하세요. **설정 → 항상 허용한 명령 → 지우기 → 저장**으로 취소합니다. Windows 설정 파일은 `%AppData%\cera\worker.json`입니다.

**설정 → Windows 알림 받기**를 켜면 창을 보고 있지 않을 때 답변 대기, 확인 요청, 실행 완료를 알려 줍니다. 즉시 적용되며 처음 켤 때 현재 사용자 레지스트리에 Cera 알림을 등록합니다.

## worktree 준비

Git이 추적하지 않는 의존성이나 생성 파일이 필요하면 실행 전에 프로젝트의 `.cera/config.json`에 다음과 같이 설정하세요. 기존 파일이 있으면 `worktree` 항목만 추가합니다. 아래는 원본에 프런트엔드 의존성이 설치된 Wails 프로젝트의 예입니다.

```json
{
  "worktree": {
    "links": ["app/frontend/node_modules"],
    "run": ["cd app && wails generate module"]
  }
}
```

실행·작업·검사 worktree를 만들 때 원본의 상대 경로를 먼저 연결하고 준비 명령을 순서대로 실행합니다. 폴더는 원본과 공유하고 파일은 복사합니다. 원본에 경로가 없으면 준비가 실패합니다. 체크아웃마다 따로 설정하세요. Cera 자체의 빌드 결과 폴더 준비 예시는 [설계 문서](docs/02-설계.md)의 10B절에 있습니다.

## CLI 빠른 참조

아래는 `cera help`의 주요 명령입니다. PATH에 추가하지 않았다면 `cera` 대신 빌드한 실행 파일의 경로를 사용하세요. 프로젝트 명령은 해당 저장소에서 실행합니다.

| 명령 | 하는 일 |
| --- | --- |
| `daemon`, `daemon status`, `daemon stop` | 데몬을 앞에서 실행하거나 상태 확인, 종료. 보통은 자동 시작 |
| `init [폴더]`, `remove [폴더]` | 등록 또는 목록에서 제거. 제거해도 폴더와 기록은 유지 |
| `status [--all] [--json]`, `runs [--json]` | 작업자 상태와 실행 목록 조회 |
| `plan "목표" [--yes]` | 계획 수립 후 확인하고 실행 |
| `run [실행]`, `stop [실행]` | 시작·재개 또는 새 배정 중지. 기존 작업자는 계속 실행 |
| `task <작업> [diff]`, `send <작업> "글"` | 작업 상세·변경 조회 또는 지시 전달 |
| `approve <작업>`, `reject <작업> --comment "의견"`, `retry <작업>` | 승인, 반려, 실패한 작업 재배정 |
| `sync <실행> [--agent claude\|codex\|none] [--abort]` | 시작 브랜치 변경을 실행으로 가져오거나 취소 |
| `land [실행] [--yes] [--keep]` | 시작 브랜치에 합치기. --keep은 worktree와 브랜치 유지 |
| `cost [실행] [--json]` | 작업자와 판단 호출의 토큰 사용량 조회 |
| `report <작업> --status done\|blocked\|failed --summary "한 줄" [--file 보고.md]` | 작업자가 상태와 결과 보고 |
| `version` | 버전 확인 |

## macOS

macOS 동작은 아직 확인하지 못했습니다. CLI 빌드 경로는 `bin/cera`로 지정하세요. 터미널 열기를 쓰려면 macOS의 개인정보 보호 및 보안 설정에서 Cera가 터미널을 제어하도록 허용해야 합니다.

[기획서](docs/01-기획서.md) · [설계](docs/02-설계.md) · [조사 자료](docs/research/)
