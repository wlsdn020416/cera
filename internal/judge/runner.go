package judge

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/wlsdn020416/cera/internal/agents"
)

type execRunner struct{}

func (execRunner) Run(ctx context.Context, dir, name string, args []string, stdin []byte) ([]byte, []byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	cmd.Stdin = bytes.NewReader(stdin)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	cmd.WaitDelay = 2 * time.Second
	err := cmd.Run()
	return stdout.Bytes(), stderr.Bytes(), err
}

type response struct {
	output, raw []byte
	usage       Usage
}

func (j *Judge) run(ctx context.Context, prompt string, schemaJSON, input []byte) (response, error) {
	cfg := j.cfg
	var args []string
	var outputPath string
	switch cfg.Agent {
	case "claude":
		args = []string{"-p", "--output-format", "json", "--no-session-persistence",
			"--tools", "", "--strict-mcp-config", "--disable-slash-commands", "--setting-sources", "",
			"--system-prompt", prompt, "--json-schema", string(schemaJSON), "--model", cfg.Model}
		if cfg.MaxBudgetUSD > 0 {
			args = append(args, "--max-budget-usd", strconv.FormatFloat(cfg.MaxBudgetUSD, 'f', -1, 64))
		}
	case "codex":
		dir, err := os.MkdirTemp("", "cera-judge-")
		if err != nil {
			return response{}, err
		}
		defer os.RemoveAll(dir)
		schemaPath := filepath.Join(dir, "schema.json")
		if err := os.WriteFile(schemaPath, schemaJSON, 0o600); err != nil {
			return response{}, err
		}
		outputPath = filepath.Join(dir, "last.json")
		args = []string{"exec", "--json", "--ephemeral", "--skip-git-repo-check", "-s", "read-only",
			"--output-schema", schemaPath, "-o", outputPath}
		if cfg.Model != "" {
			args = append(args, "--model", cfg.Model)
		}
		args = append(args, "-")
	default:
		return response{}, fmt.Errorf("judge: unknown agent %q", cfg.Agent)
	}

	stdout, stderr, err := cfg.Runner.Run(ctx, cfg.Dir, cfg.Agent, args, input)
	if ctx.Err() != nil {
		return response{}, ctx.Err()
	}
	if err != nil {
		if agents.IsLimit(string(stderr)) || limitResponse(stdout) {
			return response{}, fmt.Errorf("%s: %w", cfg.Agent, agents.ErrLimit)
		}
		return response{}, fmt.Errorf("judge: %s: %w: %s", cfg.Agent, err, bytes.TrimSpace(stderr))
	}
	if cfg.Agent == "claude" {
		return claudeResponse(stdout, cfg.Model)
	}
	output, err := os.ReadFile(outputPath)
	if err != nil && limitResponse(stdout) {
		return response{}, fmt.Errorf("codex: %w", agents.ErrLimit)
	}
	return response{output: output, raw: stdout, usage: codexUsage(stdout, cfg.Model)}, err
}

// Only inspect provider errors. Normal JSONL events can contain quoted code.
func limitResponse(raw []byte) bool {
	for line := range bytes.Lines(raw) {
		var event struct {
			Type    string `json:"type"`
			IsError bool   `json:"is_error"`
		}
		if json.Unmarshal(line, &event) != nil {
			if agents.LimitNotice(strings.TrimSpace(string(line))) {
				return true
			}
			continue
		}
		if (event.IsError || event.Type == "error" || event.Type == "turn.failed") && agents.IsLimit(string(line)) {
			return true
		}
	}
	return false
}

type modelUsage struct {
	Input      *int64   `json:"inputTokens"`
	CacheWrite int64    `json:"cacheCreationInputTokens"`
	CacheRead  int64    `json:"cacheReadInputTokens"`
	Output     int64    `json:"outputTokens"`
	CostUSD    *float64 `json:"costUSD"`
}

func claudeResponse(raw []byte, model string) (response, error) {
	var envelope struct {
		IsError    bool            `json:"is_error"`
		Structured json.RawMessage `json:"structured_output"`
		Result     json.RawMessage `json:"result"`
		Usage      *struct {
			Input      int64 `json:"input_tokens"`
			CacheWrite int64 `json:"cache_creation_input_tokens"`
			CacheRead  int64 `json:"cache_read_input_tokens"`
			Output     int64 `json:"output_tokens"`
		} `json:"usage"`
		CostUSD *float64              `json:"total_cost_usd"`
		Models  map[string]modelUsage `json:"modelUsage"`
	}
	resp := response{raw: raw, usage: Usage{Model: model}}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		// 잘못된 외부 JSON도 출력 검사에서 한 번 재시도한다.
		return resp, nil
	}
	u := &resp.usage
	u.CostUSD = envelope.CostUSD
	if tokens := envelope.Usage; tokens != nil {
		u.Input, u.CacheWrite, u.CacheRead, u.Output = tokens.Input, tokens.CacheWrite, tokens.CacheRead, tokens.Output
		u.Measured = true
	}
	// 보조 모델까지 보고한 경우에는 요청한 모델 이름을 유지한다.
	for name, tokens := range envelope.Models {
		if len(envelope.Models) == 1 {
			u.Model = name
		}
		if envelope.Usage == nil && tokens.Input != nil {
			u.Input += *tokens.Input
			u.CacheWrite += tokens.CacheWrite
			u.CacheRead += tokens.CacheRead
			u.Output += tokens.Output
			u.Measured = true
		}
		if u.CostUSD == nil && len(envelope.Models) == 1 {
			u.CostUSD = tokens.CostUSD
		}
	}
	if envelope.IsError {
		if agents.IsLimit(string(envelope.Result)) {
			return resp, fmt.Errorf("claude: %w", agents.ErrLimit)
		}
		return resp, fmt.Errorf("judge: claude is_error: %s", envelope.Result)
	}
	resp.output = envelope.Structured
	if resp.output == nil {
		var result string
		if err := json.Unmarshal(envelope.Result, &result); err == nil {
			resp.output = []byte(result)
		}
	}
	return resp, nil
}

type tokenUsage struct {
	Input  int64 `json:"input_tokens"`
	Cached int64 `json:"cached_input_tokens"`
	Output int64 `json:"output_tokens"`
}

type tokenEvent struct {
	Usage *tokenUsage `json:"usage"`
	Type  string      `json:"type"`
	Info  struct {
		Total *tokenUsage `json:"total_token_usage"`
	} `json:"info"`
	Total   *tokenUsage `json:"total_token_usage"`
	Payload *tokenEvent `json:"payload"`
	Msg     *tokenEvent `json:"msg"`
}

// token_count는 누적값이다. event_msg로 감싼 이벤트도 같은 방식으로 읽는다.
func codexUsage(raw []byte, model string) Usage {
	u := Usage{Model: model}
	var fallback *tokenUsage
	for line := range bytes.Lines(raw) {
		var event tokenEvent
		if json.Unmarshal(line, &event) != nil {
			continue
		}
		if event.Payload != nil {
			event = *event.Payload
		} else if event.Msg != nil {
			event = *event.Msg
		}
		if event.Type == "turn.completed" && event.Usage != nil {
			fallback = event.Usage
		}
		if event.Type != "token_count" {
			continue
		}
		total := event.Info.Total
		if total == nil {
			total = event.Total
		}
		if total != nil {
			u.Input = total.Input - total.Cached
			u.CacheRead = total.Cached
			u.Output = total.Output
			u.Measured = true
		}
	}
	if !u.Measured && fallback != nil {
		u.Input = fallback.Input - fallback.Cached
		u.CacheRead = fallback.Cached
		u.Output = fallback.Output
		u.Measured = true
	}
	return u
}
