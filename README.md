<div align="center">

# <img src="docs/banner.gif" alt="Cera" width="960">

**Claude Code와 Codex에 코딩 작업을 나눠 맡기고, 결과를 검토해 합치는 데스크톱 앱과 CLI입니다.**

![macOS 13+](https://img.shields.io/badge/macOS-13%2B-f5a623)
![Windows 10+](https://img.shields.io/badge/Windows-10%2B-ad6518)
![Go 1.26+](https://img.shields.io/badge/Go-1.26%2B-4a3314)
[![License: MIT](https://img.shields.io/badge/license-MIT-22c55e)](LICENSE)

[설치](#설치) · [빠른 시작](#빠른-시작) · [CLI](#cera-cli) · [사용 설명서](docs/manual.md)

</div>

- **계획** 단계에서 목표를 작업으로 나누고, 담당 에이전트와 검사 명령을 정합니다.
- **작업**은 각자 분리된 Git 브랜치와 worktree에서 동시에 진행합니다.
- 작업이 끝나면 검사하고 리뷰합니다. 합칠지는 사용자가 정합니다.
- 조율은 데몬이 맡고, AI는 계획·리뷰처럼 판단이 필요할 때만 짧게 부릅니다.

## 설치

**macOS 13 이상** — [Cera.dmg 내려받기](https://github.com/wlsdn020416/cera/releases/download/v0.4.2/Cera.dmg) (v0.4.2)

**Windows 10 이상** — [Cera-amd64-installer.exe 내려받기](https://github.com/wlsdn020416/cera/releases/download/v0.4.2/Cera-amd64-installer.exe) (v0.4.2)

macOS에서는 `Cera.dmg`를 열어 Cera를 Applications로 옮긴 뒤 Applications에서 켭니다. Windows에서는 설치파일을 실행합니다. Go, Node.js, Wails는 필요 없습니다. 직접 만들려면 [설치파일 만들기](docs/manual.md#설치파일-만들기)를 보세요.

| | 필요한 것 |
|---|---|
| 필수 | Git, [Herdr](https://herdr.dev/)(`hc`), 로그인한 Claude Code |
| 선택 | Codex, [skillshare](https://github.com/runkids/skillshare) |

앱을 처음 켜면 **환경 점검**이 빠진 프로그램과 로그인을 알려 줍니다. macOS에 Homebrew가 있으면 고른 항목을 대신 설치합니다.

인증서로 서명하지 않은 앱이라 처음 열 때 보안 경고가 나옵니다. [경고를 넘기는 방법](docs/manual.md#설치파일로-설치)을 확인하세요.

> Apple Silicon Mac과 Windows PC에서 설치와 실행을 확인했습니다. Intel Mac에서는 아직 확인하지 못했습니다.

### 업데이트

앱을 켤 때와 24시간마다 새 버전을 확인합니다. 위쪽 줄의 **새 버전** 버튼을 누르고 **업데이트**를 누르면 설치한 뒤 앱이 다시 켜집니다. 설치에 실패하면 기존 버전이 유지됩니다. v0.1.0에는 이 기능이 없으므로 최신 버전을 설치파일로 직접 설치하세요. [자세히](docs/manual.md#업데이트)

## 빠른 시작

1. **폴더 열기**로 커밋이 있는 Git 저장소를 엽니다. 커밋하지 않은 변경은 먼저 커밋해 두세요.
2. 아래 입력창에 목표를 적고 **바로 계획**을 누릅니다. 막연하면 Enter로 보내 대화하며 다듬습니다.

   ```text
   검색어가 비었을 때 안내 문구를 표시하고 회귀 테스트를 추가해 줘
   ```

3. 계획 카드의 **자세히**에서 작업과 검사 명령을 확인합니다. **합칠 브랜치**에서 현재 브랜치, 다른 기존 브랜치, 새 브랜치 중 하나를 고르고 **이대로 실행**을 누릅니다.
4. 대화에 나온 카드의 **검토하기**에서 변경 내용을 보고 승인하거나 반려합니다.
5. 모두 끝나면 **main에 합치기**(main 자리에 선택한 브랜치 이름이 보입니다)로 결과를 합칩니다.

진행 상황은 오른쪽 작업 패널, 큰 목표와 지난 실행은 왼쪽 사이드바에서 봅니다. 터미널, 환경 점검, 토큰 사용량은 **설정**에 있습니다. 위쪽의 **Cera** 로고를 누르면 메인 대화로 돌아옵니다.

## 주요 기능

| 기능 | 하는 일 |
|---|---|
| AI 에이전트 | 대화·계획·리뷰·작업자별 Claude 또는 Codex 선택, 사용 한도 초과 시 작업 이어받기와 선택적 자동 전환 |
| 언어 설정 | **설정 → 앱 상태·알림 → 언어**에서 화면과 AI 답변 언어 선택(시스템 설정, 한국어, English) |
| 대화로 다듬기 | 메인 대화에서 막연한 목표를 짧게 구체화 |
| 큰 목표 | 한 번에 끝나지 않는 일을 단계로 나눠 추적 |
| 검사와 리뷰 | 작업마다 검사 명령을 실행하고, 실패하면 정해진 횟수까지 수정 요청 |
| 조건부 자동 병합 | 검사와 리뷰를 통과한 작업만 실행 브랜치에 자동으로 합치기. 기본값은 꺼짐 |
| 충돌 풀기 | 시작 브랜치의 변경을 받아와 Claude가 충돌 해결 |
| 이어서 하기 | 재부팅으로 중단된 작업을 같은 폴더와 커밋에서 재개 |
| 토큰 측정 | 작업과 판단의 사용량을 나눠 표시 |
| 업데이트 | 새 버전 확인, 앱에서 설치 |

자세한 사용법은 [사용 설명서](docs/manual.md)에 있습니다.

## 토큰을 얼마나 쓰나요?

상주 오케스트레이터를 쓰는 전작 [herchestra](https://github.com/wlsdn020416/herchestra)와 작은 과제 하나를 한 번씩 돌려 비교했습니다.

| | Cera | herchestra |
|---|---|---|
| 조율 토큰 | 8천 | 56만 4천 |
| 작업자 토큰 | 28만 8천 | 74만 5천 |
| 걸린 시간 | 1분 40초 | 1분 50초 |
| 사람 개입 | 5번 | 1번 |

표본이 하나이고 모델, 권한 설정, 나눈 작업 수가 서로 달라 일반적인 절감률로 볼 수는 없습니다. 조건과 한계는 [측정 기록](docs/bench/2026-12-24-herchestra.md)에 있습니다.

## cera CLI

앱에서 하는 일은 대부분 터미널에서도 할 수 있습니다. 작업할 Git 저장소에서 실행하세요.

| 명령 | 하는 일 |
|---|---|
| `cera init` | 현재 저장소 등록 |
| `cera plan "<목표>"` | 계획을 세우고 확인 후 실행 |
| `cera status` | 작업과 작업자 상태 확인 |
| `cera task <작업> diff` | 작업의 변경 내용 확인 |
| `cera approve <작업>` | 승인하고 실행 브랜치에 합치기 |
| `cera reject <작업> --comment "<의견>"` | 의견과 함께 돌려보내기 |
| `cera retry <작업>` | 실패한 작업을 다시 배정 |
| `cera land <실행>` | 결과를 선택한 브랜치에 합치기 |
| `cera cost` | 토큰 사용량 확인 |

CLI는 앱 안에 들어 있지만 PATH에는 추가되지 않습니다. 설치 위치와 [전체 명령](docs/manual.md#cli-빠른-참조)은 설명서를 참고하세요.

## 안전장치

- 작업자는 별도 worktree에서 일합니다. 승인한 작업만 실행 브랜치에 들어가고, 선택한 브랜치에 합치기는 따로 확인합니다.
- 작업자가 권한을 요청하면 명령을 읽고 직접 답하세요. **항상 허용**은 모든 프로젝트의 새 Claude 작업자에게 적용됩니다.
- 지정한 범위 밖의 파일을 고친 작업은 자동으로 합치지 않습니다.
- 실행 기록은 프로젝트의 `.cera/`에 저장되고 Git에는 올라가지 않습니다. 작업 내용은 사용하는 AI 서비스로 전송됩니다.

## 개발

Go 1.26 이상, Node.js와 npm, [Wails v2 CLI](https://wails.io/)가 필요합니다.

```sh
go build -o bin/cera ./cmd/cera
go test ./internal/... ./cmd/...
cd app && wails dev
```

[개발 환경](docs/manual.md#개발-환경) · [기획서](docs/01-기획서.md) · [설계](docs/02-설계.md) · [조사 자료](docs/research/)

## 고지

> 개인이 만든 **비공식** 프로젝트입니다. Herdr, Anthropic(Claude Code), OpenAI(Codex)의 공식 프로젝트가 아니며, 이들과 제휴하거나 보증받은 관계가 없습니다. 각 이름과 상표는 해당 소유자에게 있습니다.

<div align="center">

[MIT License](LICENSE) · Made with Claude Code & Codex

</div>
