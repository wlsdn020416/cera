package judge

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/wlsdn020416/cera/internal/agents"
	"github.com/wlsdn020416/cera/internal/store"
)

type Runner interface {
	Run(ctx context.Context, dir, name string, args []string, stdin []byte) (stdout, stderr []byte, err error)
}

type Config struct {
	AgentSettings func() agents.Settings
	Agent         string
	Model         string
	MaxBudgetUSD  float64
	Dir           string
	Runner        Runner
	Language      func() string
}

type Judge struct {
	cfg   Config
	store *store.Store
}

func New(cfg Config, s *store.Store) *Judge {
	if cfg.Agent == "" {
		cfg.Agent = "claude"
	}
	if cfg.Agent == "claude" && cfg.Model == "" {
		cfg.Model = "sonnet"
	}
	if cfg.Dir == "" {
		cfg.Dir = filepath.Join(s.Dir, "judgments")
	}
	if cfg.Runner == nil {
		cfg.Runner = execRunner{}
	}
	return &Judge{cfg: cfg, store: s}
}

type Usage struct {
	Model                                string
	Input, CacheWrite, CacheRead, Output int64
	CostUSD                              *float64
	Measured                             bool
}

type PlanInput struct{ Goal, RepoSummary, Rules string }
type PlannedTask struct {
	Title     string   `json:"title"`
	Spec      string   `json:"spec"`
	Scope     []string `json:"scope"`
	DependsOn []int    `json:"depends_on"`
	Agent     string   `json:"agent"`
	Check     string   `json:"check"`
	Size      string   `json:"size"`
}
type Plan struct {
	Summary string        `json:"summary"`
	Branch  string        `json:"branch"` // 새 브랜치 이름 제안. 비거나 쓸 수 없는 이름일 수 있다
	Tasks   []PlannedTask `json:"tasks"`
}

type ReviewItem struct {
	TaskID                                           int64
	Title, Spec, Report, DiffStat, Diff, CheckOutput string
}
type Finding struct {
	TaskID   int64  `json:"task_id"`
	File     string `json:"file"`
	Line     int    `json:"line"`
	Severity string `json:"severity"`
	Reason   string `json:"reason"`
}
type Review struct {
	Verdict  string    `json:"verdict"`
	Summary  string    `json:"summary"`
	Findings []Finding `json:"findings"`
}

var ErrBadOutput = errors.New("judge: invalid model output")

// 캐시 키 계산 전에 한 번 골라 재시도에도 같은 지시를 쓴다.
func (j *Judge) prompt(ko, en string) string {
	if j.cfg.Language != nil && j.cfg.Language() == "en" {
		return en
	}
	return ko
}

func (j *Judge) Plan(ctx context.Context, runID int64, in PlanInput) (Plan, Usage, error) {
	var p Plan
	u, err := j.evaluate(ctx, store.Judgment{RunID: runID, Kind: "plan"}, j.prompt(planPrompt, planPromptEN), planSchema, in, &p)
	if err != nil {
		return Plan{}, u, err
	}
	return p, u, nil
}

func (j *Judge) Review(ctx context.Context, runID int64, items []ReviewItem) (Review, Usage, error) {
	var r Review
	u, err := j.evaluate(ctx, store.Judgment{RunID: runID, Kind: "review"}, j.prompt(reviewPrompt, reviewPromptEN), reviewSchema, items, &r)
	if err != nil {
		return Review{}, u, err
	}
	return r, u, nil
}

// 같은 프로젝트의 다른 Judge 인스턴스도 진행 중인 호출을 기다린다.
var pending sync.Map

type call struct {
	done chan struct{}
	err  error
}

func (j *Judge) evaluate(ctx context.Context, record store.Judgment, prompt string, format schema, in, out any) (usage Usage, err error) {
	if j.cfg.AgentSettings == nil {
		return j.evaluateOnce(ctx, record, prompt, format, in, out)
	}
	settings := j.cfg.AgentSettings()
	provider := settings.For(record.Kind)
	call := func(name string) (Usage, error) {
		cfg := j.cfg
		cfg.Agent, cfg.Model = name, ""
		return New(cfg, j.store).evaluateOnce(ctx, record, prompt, format, in, out)
	}
	usage, err = call(provider)
	if !settings.AutoSwitch || !errors.Is(err, agents.ErrLimit) || ctx.Err() != nil {
		return usage, err
	}
	other := agents.Other(provider)
	data, _ := json.Marshal(map[string]string{"kind": record.Kind, "from": provider, "to": other})
	event := store.Event{Source: "judge", Type: "judge.switched", Data: data}
	if record.RunID != 0 {
		event.RunID = &record.RunID
	}
	if _, logErr := j.store.AppendEvent(ctx, event); logErr != nil {
		return usage, logErr
	}
	next, err := call(other)
	if !usage.Measured {
		return next, err
	}
	usage.add(next)
	return usage, err
}

func (j *Judge) evaluateOnce(ctx context.Context, record store.Judgment, prompt string, format schema, in, out any) (usage Usage, err error) {
	input, err := json.Marshal(in)
	if err != nil {
		return Usage{}, err
	}
	schemaJSON, err := json.Marshal(format)
	if err != nil {
		return Usage{}, err
	}
	// 고정 앞부분과 스키마 자체를 버전으로 삼는다. runID는 포함하지 않는다.
	h := sha256.New()
	fmt.Fprintf(h, "%s\x00%s\x00%s\x00%s\x00%s\x00%s", record.Kind, j.cfg.Agent, j.cfg.Model, prompt, schemaJSON, input)
	hash := fmt.Sprintf("%x", h.Sum(nil))
	key := [2]string{j.store.Dir, hash}
	c := &call{done: make(chan struct{})}
	if value, loaded := pending.LoadOrStore(key, c); loaded {
		other := value.(*call)
		select {
		case <-ctx.Done():
			return Usage{}, ctx.Err()
		case <-other.done:
			if other.err != nil {
				return Usage{}, other.err
			}
		}
	} else {
		defer func() {
			c.err = err
			close(c.done)
			pending.Delete(key)
		}()
	}

	path, model, found, err := j.store.JudgmentOutput(ctx, record.Kind, hash)
	if err != nil {
		return Usage{}, err
	}
	if found {
		data, err := os.ReadFile(path)
		if err != nil {
			return Usage{}, err
		}
		return Usage{Model: model}, format.decode(data, out, in)
	}

	if err := os.MkdirAll(j.cfg.Dir, 0o700); err != nil {
		return Usage{}, err
	}
	if j.cfg.Agent == "codex" {
		input = append([]byte(prompt+"\n\n"), input...)
	}
	start := time.Now()
	var raw []byte
	for attempt := 0; attempt < 2; attempt++ {
		if err := ctx.Err(); err != nil {
			return usage, err
		}
		resp, err := j.run(ctx, prompt, schemaJSON, input)
		if attempt == 0 {
			usage = resp.usage
		} else {
			usage.add(resp.usage)
			raw = append(raw, '\n')
		}
		raw = append(raw, resp.raw...)
		if err != nil {
			return usage, err
		}
		if err := format.decode(resp.output, out, in); err != nil {
			continue
		}
		record.InputHash, record.DurationMS = hash, time.Since(start).Milliseconds()
		record.Model, record.CostUSD, record.Measured = usage.Model, usage.CostUSD, usage.Measured
		record.Input, record.CacheWrite, record.CacheRead, record.Output = usage.Input, usage.CacheWrite, usage.CacheRead, usage.Output
		if review, ok := out.(*Review); ok {
			record.Verdict = review.Verdict
		}
		return usage, j.store.SaveJudgment(ctx, j.cfg.Dir, record, input, resp.output, raw)
	}
	return usage, ErrBadOutput
}

func (u *Usage) add(next Usage) {
	u.Input += next.Input
	u.CacheWrite += next.CacheWrite
	u.CacheRead += next.CacheRead
	u.Output += next.Output
	u.Measured = u.Measured && next.Measured
	if u.CostUSD != nil && next.CostUSD != nil {
		*u.CostUSD += *next.CostUSD
	} else {
		u.CostUSD = nil
	}
	if next.Model != "" {
		u.Model = next.Model
	}
}
