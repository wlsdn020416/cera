# Cera

지휘자 없이 움직이는 AI 코딩 에이전트 팀과, 그 팀에게 지시하고 결과를 바로 보고 판단하는 벌집 작업실.

- 기획서: [docs/01-기획서.md](docs/01-기획서.md)
- 설계: [docs/02-설계.md](docs/02-설계.md)
- 조사: [docs/research/](docs/research/)

상태: 설계 단계, 뼈대만 있음.

## 구조
- `cmd/cera`: 데몬 + CLI 단일 실행 파일
- `internal/`: hc 클라이언트, 저장소, 엔진, 판단 호출, 측정, 작업자, git, 데몬 API
- `app/`: Wails 데스크톱 앱(웹 화면)
- `proto/`: hc 연결 시제품(Node)

## 빌드
```sh
go build -o bin/cera.exe ./cmd/cera
cd app && wails build
```
필요: Go 1.26 이상, Node, Wails v2 CLI, herdr-core(hc).
