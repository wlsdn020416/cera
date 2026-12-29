// Package quota는 Claude와 Codex의 사용 한도를 공식 데이터로 읽어 보관한다.
//
// Codex는 로컬 codex app-server에 묻고, Claude는 작업자의 statusLine이 보낸 값을 받는다.
// 보여 주기 위한 값이다. 작업 배정이나 한도 초과 처리에는 쓰지 않는다.
// 계정 정보와 외부 프로그램이 준 오류 문구는 보관하지 않는다.
package quota

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/wlsdn020416/cera/internal/meter"
)

// 상태(Agent.State).
const (
	StateOK          = "ok"
	StateStale       = "stale"       // 읽은 지 15분 지남
	StateUnknown     = "unknown"     // 값 없음
	StateLogin       = "login"       // 로그인 필요
	StateUnsupported = "unsupported" // 지원 안 됨
	StateError       = "error"       // 조회 실패
)

// 값의 출처(Agent.Source).
const (
	SourceAppServer  = "app-server"
	SourceStatusLine = "statusline"
	SourceLog        = "log"
)

const (
	staleAfter   = 15 * time.Minute
	refreshEvery = 5 * time.Minute
	maxBackoff   = time.Hour
	queryTimeout = 9 * time.Second // 정리 시간을 더해도 10초를 넘지 않는다
	maxBuckets   = 32
)

// Bucket은 한도 하나다. 모르는 값은 null이며 0으로 바꾸지 않는다.
type Bucket struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	WindowMin   *int64   `json:"window_min"`
	UsedPercent *float64 `json:"used_percent"`
	ResetsMs    *int64   `json:"resets_ms"`
}

// Agent는 에이전트 하나의 사용 한도다.
type Agent struct {
	Agent      string   `json:"agent"` // claude | codex
	State      string   `json:"state"`
	Source     string   `json:"source"`
	ObservedMs int64    `json:"observed_ms"` // 값을 읽은 시각(없으면 0)
	Allowed    *bool    `json:"allowed"`     // 모르면 null. 사용률이나 초기화 시각으로 짐작하지 않는다
	Error      string   `json:"error"`
	Buckets    []Bucket `json:"buckets"`
}

// saved는 파일에 남기는 내용이다. Agent.State에는 마지막 조회의 실패만 담고, 나머지는 보여 줄 때 정한다.
type saved struct {
	Claude      Agent `json:"claude"`
	Codex       Agent `json:"codex"`
	AttemptedMs int64 `json:"attempted_ms"` // 마지막 Codex 조회 시각
	Failures    int   `json:"failures"`     // 연속 실패 횟수
}

// Config는 Service 설정이다.
type Config struct {
	Dir     string               // quota.json을 둘 폴더. app-server도 여기서 띄운다
	Version string               // app-server에 알릴 Cera 버전
	Logger  *log.Logger          // 없으면 남기지 않는다
	Log     func() *meter.Limits // meter가 마지막으로 본 Codex 기록 값

	Command []string         // 기본: codex app-server
	Timeout time.Duration    // 조회 제한 시간(기본 queryTimeout)
	Now     func() time.Time // 시험용
}

// Service는 값을 보관하고 Codex 조회를 한 번으로 합친다.
type Service struct {
	cfg    Config
	ctx    context.Context
	cancel context.CancelFunc

	mu     sync.Mutex
	data   saved
	flight chan struct{} // 진행 중인 조회. 끝나면 닫힌다
	closed bool
	wg     sync.WaitGroup
}

// New는 보관한 값을 읽는다. 파일이 없거나 깨졌으면 "unknown"으로 시작한다. 다 쓰면 Close를 부른다.
func New(cfg Config) *Service {
	if cfg.Logger == nil {
		cfg.Logger = log.New(discard{}, "", 0)
	}
	if len(cfg.Command) == 0 {
		cfg.Command = []string{"codex", "app-server"}
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = queryTimeout
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	s := &Service{cfg: cfg}
	s.ctx, s.cancel = context.WithCancel(context.Background())
	s.data = s.load()
	return s
}

type discard struct{}

func (discard) Write(b []byte) (int, error) { return len(b), nil }

// Close는 진행 중인 조회를 취소하고, 띄운 프로세스가 끝날 때까지 기다린다.
func (s *Service) Close() {
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
	s.cancel()
	s.wg.Wait()
}

// Get은 보관한 값을 claude, codex 순서로 돌려준다. 새로 조회하지 않는다.
func (s *Service) Get() []Agent {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.adoptLogLocked() {
		s.saveLocked()
	}
	now := s.cfg.Now()
	return []Agent{view(s.data.Claude, now), view(s.data.Codex, now)}
}

func view(a Agent, now time.Time) Agent {
	a.Buckets = append([]Bucket{}, a.Buckets...)
	switch {
	case failed(a.State):
	case len(a.Buckets) == 0:
		a.State = StateUnknown
	case now.Sub(time.UnixMilli(a.ObservedMs)) > staleAfter:
		a.State = StateStale
	default:
		a.State = StateOK
	}
	return a
}

func failed(state string) bool {
	return state == StateLogin || state == StateUnsupported || state == StateError
}

// SetClaude는 작업자의 statusLine이 보낸 값을 보관한다. 가장 최근에 온 것이 앞의 값을 대신한다.
func (s *Service) SetClaude(in []Usage) {
	var buckets []Bucket
	for _, u := range in {
		if b, ok := u.bucket(); ok && len(buckets) < maxBuckets {
			buckets = append(buckets, b)
		}
	}
	if len(buckets) == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data.Claude = Agent{Agent: "claude", Source: SourceStatusLine, ObservedMs: s.cfg.Now().UnixMilli(), Buckets: buckets}
	s.saveLocked()
}

// Refresh는 Codex를 조회하고 전체 값을 돌려준다. 실패는 Agent.State에 담긴다.
// force가 아니면 마지막 조회 뒤 5분(연속 실패하면 최대 1시간) 동안 보관한 값을 쓴다.
// 부른 쪽이 취소해도 다른 호출이 기다릴 수 있어 조회는 제한 시간까지 이어진다.
func (s *Service) Refresh(ctx context.Context, force bool) ([]Agent, error) {
	if done := s.start(force); done != nil {
		select {
		case <-done:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return s.Get(), nil
}

// Auto는 필요하면 뒤에서 조회한다. 기다리지 않는다.
func (s *Service) Auto() { s.start(false) }

// start는 진행 중인 조회에 합류하거나 새로 시작한다. 조회할 때가 아니면 nil이다.
func (s *Service) start(force bool) <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.flight != nil {
		return s.flight
	}
	if s.closed || !force && !s.dueLocked() {
		return nil
	}
	done := make(chan struct{})
	s.flight = done
	s.wg.Go(func() {
		s.lookup()
		s.mu.Lock()
		s.flight = nil
		s.mu.Unlock()
		close(done)
	})
	return done
}

func (s *Service) dueLocked() bool {
	wait := refreshEvery
	for i := 1; i < s.data.Failures && wait < maxBackoff; i++ {
		wait *= 2
	}
	since := s.cfg.Now().Sub(time.UnixMilli(s.data.AttemptedMs))
	return since < 0 || since >= min(wait, maxBackoff) // 시계가 뒤로 갔으면 다시 조회한다
}

func (s *Service) lookup() {
	ctx, cancel := context.WithTimeout(s.ctx, s.cfg.Timeout)
	defer cancel()
	allowed, buckets, err := queryCodex(ctx, s.cfg.Command, s.cfg.Dir, s.cfg.Version)
	if s.ctx.Err() != nil {
		return // 데몬이 꺼지는 중이다. 실패로 세지 않는다
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.cfg.Now().UnixMilli()
	s.data.AttemptedMs = now
	if err == nil {
		s.data.Failures = 0
		s.data.Codex = Agent{Agent: "codex", Source: SourceAppServer, ObservedMs: now, Allowed: allowed, Buckets: buckets}
	} else {
		s.data.Failures++
		var f *failure
		if !errors.As(err, &f) {
			f = errQuery
		}
		s.data.Codex.State, s.data.Codex.Error = f.state, f.text
		s.adoptLogLocked()
		s.cfg.Logger.Printf("quota: codex: %s", f.text)
	}
	s.saveLocked()
}

// adoptLogLocked는 조회에 실패한 동안 보관한 값보다 새로운 Codex 기록 값을 쓴다. 바뀌었으면 true.
func (s *Service) adoptLogLocked() bool {
	if s.cfg.Log == nil || !failed(s.data.Codex.State) {
		return false
	}
	l := s.cfg.Log()
	if l == nil || l.SeenMs <= s.data.Codex.ObservedMs {
		return false
	}
	buckets := logBuckets(l)
	if len(buckets) == 0 {
		return false // 읽을 값이 없는 기록으로 지난 값을 지우지 않는다
	}
	c := &s.data.Codex
	c.Source, c.ObservedMs, c.Allowed, c.Buckets = SourceLog, l.SeenMs, nil, buckets
	return true
}

// logBuckets는 meter의 기록 값을 옮긴다. meter는 빠진 값을 0으로 두므로 기간과 초기화 시각의 0은 모르는 값이고,
// 세 값이 모두 0이면 그 한도가 없는 것이다.
func logBuckets(l *meter.Limits) []Bucket {
	var out []Bucket
	if l.PrimaryPercent != 0 || l.PrimaryWindowMin != 0 || l.PrimaryResets != 0 {
		out = append(out, Bucket{ID: "codex:primary", WindowMin: positive(int64(l.PrimaryWindowMin)), UsedPercent: &l.PrimaryPercent, ResetsMs: millis(l.PrimaryResets)})
	}
	if l.WeeklyPercent != 0 || l.WeeklyResets != 0 {
		out = append(out, Bucket{ID: "codex:secondary", Name: "weekly", UsedPercent: &l.WeeklyPercent, ResetsMs: millis(l.WeeklyResets)})
	}
	return out
}

func positive(n int64) *int64 {
	if n <= 0 {
		return nil
	}
	return &n
}

// millis는 초 단위 시각을 밀리초로 바꾼다. 시각이 아니면 nil이다.
func millis(sec int64) *int64 {
	if sec <= 0 || sec > math.MaxInt64/1000 {
		return nil
	}
	ms := sec * 1000
	return &ms
}

// ---- 보관 ----

func (s *Service) file() string { return filepath.Join(s.cfg.Dir, "quota.json") }

func (s *Service) load() saved {
	empty := saved{Claude: Agent{Agent: "claude"}, Codex: Agent{Agent: "codex"}}
	b, err := os.ReadFile(s.file())
	if err != nil {
		return empty
	}
	var d saved
	if json.Unmarshal(b, &d) != nil || d.Claude.Agent != "claude" || d.Codex.Agent != "codex" {
		s.cfg.Logger.Printf("quota: 보관 파일을 읽을 수 없어 새로 시작합니다")
		return empty
	}
	return d
}

func (s *Service) saveLocked() {
	if err := writeFile(s.file(), s.data); err != nil {
		s.cfg.Logger.Printf("quota: 저장 실패: %v", err)
	}
}

func writeFile(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+"-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(b)
	if err := errors.Join(err, f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

// ---- Claude 값 ----

// Usage는 statusLine 명령이 데몬에 보내는 전부다: 기간 이름, 사용률, 초기화 시각.
type Usage struct {
	ID          string   `json:"id"`
	UsedPercent *float64 `json:"used_percent"`
	ResetsMs    *int64   `json:"resets_ms"`
}

var usageID = regexp.MustCompile(`^[a-z][a-z0-9_]{0,39}$`)

func (u Usage) bucket() (Bucket, bool) {
	if !usageID.MatchString(u.ID) || u.UsedPercent == nil && u.ResetsMs == nil {
		return Bucket{}, false
	}
	b := Bucket{ID: u.ID, UsedPercent: u.UsedPercent, ResetsMs: u.ResetsMs}
	window := func(prefix string, minutes int64) {
		if u.ID == prefix || strings.HasPrefix(u.ID, prefix+"_") {
			b.WindowMin = &minutes
			b.Name = strings.TrimPrefix(strings.TrimPrefix(u.ID, prefix), "_")
		}
	}
	b.Name = u.ID // 문서에 없는 기간은 받은 이름을 보인다
	window("five_hour", 5*60)
	window("seven_day", 7*24*60)
	return b, true
}

// ParseStatusLine은 statusLine 입력에서 rate_limits의 기간별 값만 꺼낸다. 읽을 수 없는 항목은 건너뛴다.
func ParseStatusLine(input []byte) []Usage {
	var in struct {
		RateLimits map[string]json.RawMessage `json:"rate_limits"`
	}
	if json.Unmarshal(input, &in) != nil {
		return nil
	}
	var out []Usage
	for id, raw := range in.RateLimits {
		var w struct {
			Used   json.RawMessage `json:"used_percentage"`
			Resets json.RawMessage `json:"resets_at"`
		}
		if json.Unmarshal(raw, &w) != nil {
			continue
		}
		u := Usage{ID: id, UsedPercent: percent(w.Used), ResetsMs: millis(whole(w.Resets))}
		if _, ok := u.bucket(); ok {
			out = append(out, u)
		}
	}
	slices.SortFunc(out, func(a, b Usage) int { return strings.Compare(a.ID, b.ID) })
	return out[:min(len(out), maxBuckets)]
}

func number(raw json.RawMessage) *float64 {
	var n *float64
	if json.Unmarshal(raw, &n) != nil {
		return nil
	}
	return n
}

// whole은 양의 정수로 읽는다. 읽을 수 없으면 0이다.
func whole(raw json.RawMessage) int64 {
	n := number(raw)
	if n == nil || *n <= 0 || *n > math.MaxInt64/1000 {
		return 0
	}
	return int64(*n)
}

func percent(raw json.RawMessage) *float64 {
	n := number(raw)
	if n == nil || *n < 0 {
		return nil
	}
	return n
}
