# 5단계 계약: engine ↔ judge ↔ gitx

엔진(`internal/engine`)이 소비자다. judge와 gitx는 아래 시그니처를 **그대로** 구현한다(필드·메서드 추가는 가능, 이름·의미 변경 금지).
공통: 모든 외부 명령은 `context.Context`로 취소·시간 제한을 받는다. Windows가 주 대상(경로는 filepath, 줄바꿈 CRLF 허용). 외부 명령에 사용자 입력을 셸 문자열로 넘기지 않는다(exec 인자 배열만).

## gitx (`internal/gitx`)

```go
type Repo struct{ Root string } // 저장소 최상위(주 작업 폴더)

func Open(ctx context.Context, dir string) (*Repo, error)              // dir 안의 git 저장소 최상위를 찾는다. git이 아니면 ErrNotRepo
func (r *Repo) Head(ctx context.Context, ref string) (string, error)   // ref의 커밋 SHA ("HEAD", 브랜치 이름 등)
func (r *Repo) EnsureBranch(ctx context.Context, name, from string) error
    // 멱등: 이미 있으면 아무것도 안 함(from과 달라도 옮기지 않음). 없으면 from에서 만든다.
func (r *Repo) EnsureWorktree(ctx context.Context, path, branch string) error
    // 멱등: path에 이미 branch로 된 worktree가 있으면 OK. 다른 브랜치면 ErrWorktreeMismatch. 없으면 git worktree add.
func (r *Repo) RemoveWorktree(ctx context.Context, path string, force bool) error
    // 변경이 남아 있으면 force 없이는 ErrDirty. 이미 없으면 nil(멱등).
func (r *Repo) Dirty(ctx context.Context, path string) ([]string, error) // path(worktree)의 커밋 안 된 파일 목록
func (r *Repo) Commits(ctx context.Context, base, branch string) ([]Commit, error) // base..branch, 오래된 것부터
type Commit struct{ SHA, Subject string }
func (r *Repo) ChangedFiles(ctx context.Context, base, branch string) ([]string, error) // merge-base(base,branch)..branch, 슬래시 경로
func (r *Repo) DiffStat(ctx context.Context, base, branch string) (string, error)
func (r *Repo) Diff(ctx context.Context, base, branch string, maxBytes int) (diff string, truncated bool, err error)
func OutOfScope(files, globs []string) []string
    // globs: "src/login/**", "*.md", "app/frontend/src/*.ts". ** 는 여러 폴더. globs가 비면 nil(제한 없음).
func (r *Repo) Merge(ctx context.Context, worktree, branch, message string) (MergeResult, error)
    // worktree(병합 대상 브랜치가 체크아웃된 폴더, 예: 실행 브랜치 worktree)에서 `git merge --no-ff -m message branch`.
    // 충돌이면 merge --abort 후 MergeResult{Conflict: true, Files: 충돌 파일}과 nil 오류. 이미 병합돼 있으면 AlreadyMerged.
    // 사용자의 주 작업 폴더(Root)에서는 절대 merge/checkout/reset 하지 않는다.
type MergeResult struct{ Commit string; Conflict, AlreadyMerged bool; Files []string }
var ErrNotRepo, ErrDirty, ErrWorktreeMismatch error
```

## judge (`internal/judge`)

```go
type Runner interface { // 외부 명령 실행(시험에서 가짜로 바꾼다)
    Run(ctx context.Context, dir, name string, args []string, stdin []byte) (stdout, stderr []byte, err error)
}
type Config struct {
    Agent        string  // "claude"(기본) | "codex"
    Model        string  // 비면 에이전트 기본값. claude 기본 "haiku"? → 기본값은 "sonnet"으로(계획 품질)
    MaxBudgetUSD float64 // claude --max-budget-usd, 0이면 생략
    Dir          string  // 판단 기록 폴더(<프로젝트>/.cera/judgments)
    Runner       Runner  // nil이면 os/exec
}
func New(cfg Config, s *store.Store) *Judge

type Usage struct {
    Model string; Input, CacheWrite, CacheRead, Output int64
    CostUSD *float64 // 모르면 nil(0으로 적지 않는다)
    Measured bool
}

type PlanInput struct{ Goal, RepoSummary, Rules string }
type PlannedTask struct {
    Title     string   `json:"title"`
    Spec      string   `json:"spec"`       // 마크다운: 목표, 완료 조건, 주의점
    Scope     []string `json:"scope"`      // 바꿔도 되는 파일 glob
    DependsOn []int    `json:"depends_on"` // 같은 계획 안의 작업 번호(1부터)
    Agent     string   `json:"agent"`      // "claude" | "codex"
    Check     string   `json:"check"`      // 검사 명령 한 줄(없으면 "")
}
type Plan struct{ Summary string `json:"summary"`; Tasks []PlannedTask `json:"tasks"` }
func (j *Judge) Plan(ctx context.Context, runID int64, in PlanInput) (Plan, Usage, error)

type ReviewItem struct{ TaskID int64; Title, Spec, Report, DiffStat, Diff, CheckOutput string }
type Finding struct {
    TaskID int64 `json:"task_id"`; File string `json:"file"`; Line int `json:"line"`
    Severity string `json:"severity"` // high|medium|low
    Reason string `json:"reason"`
}
type Review struct{ Verdict string `json:"verdict"` /* pass|concerns */; Summary string `json:"summary"`; Findings []Finding `json:"findings"` }
func (j *Judge) Review(ctx context.Context, runID int64, items []ReviewItem) (Review, Usage, error)
```

규칙(설계 7장):
- Claude 호출은 반드시 최소 구성: `claude -p --output-format json --no-session-persistence --tools "" --strict-mcp-config --disable-slash-commands --setting-sources "" --system-prompt <고정 앞부분> --json-schema <스키마> [--model] [--max-budget-usd]`, 입력 묶음은 stdin으로.
- Codex 호출: `codex exec --json --ephemeral --skip-git-repo-check -s read-only --output-schema <스키마 파일> -o <마지막 메시지 파일> -` (stdin 입력). 사용량은 JSONL의 마지막 token_count(total_token_usage)에서.
- 고정 앞부분(역할·규칙·출력 형식)은 코드 상수로 두고 바꾸지 않는다(프롬프트 캐시).
- 출력은 JSON 스키마 검사. 틀리면 한 번만 다시 묻고 그래도 틀리면 `ErrBadOutput`.
- 멱등성: 입력 해시(kind + 모델 + 고정 앞부분 버전 + 입력 묶음)로 judgments 표(UNIQUE(kind,input_hash))를 먼저 본다. 있으면 저장된 출력을 다시 쓰고 모델을 부르지 않는다(Usage.Measured=false, 0 토큰).
- 입력·출력 원문은 `Dir/<judgment id>/input.txt`, `output.json`, `raw.txt`에 남긴다.
- usage 표에 한 줄(role "judge.plan"/"judge.review", source "judgment:<id>" UNIQUE).
- judge가 쓰는 store 메서드는 `internal/store/judge.go`에 추가한다(스키마 변경이 필요하면 엔진 쪽에 요청: 마이그레이션은 엔진만 추가).

## 엔진이 쓰는 것(참고)
- 작업 worktree: `<프로젝트>/.cera/worktrees/t<task id>`, 브랜치 `cera/t<task id>`(실행 브랜치에서 분기)
- 실행 브랜치: `cera/run-<run id>`, worktree `<프로젝트>/.cera/worktrees/run-<run id>`(병합은 여기서)
- 작업 지시 파일: `<프로젝트>/.cera/tasks/<task id>.md`
