package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/wlsdn020416/cera/internal/api"
	"github.com/wlsdn020416/cera/internal/engine"
	"github.com/wlsdn020416/cera/internal/judge"
	"github.com/wlsdn020416/cera/internal/store"
)

// 목표 대화: 정찰벌에게 맡기기 전에 사용자의 말을 듣고 목표를 써 준다.
// 세션을 띄워 두지 않는다. 화면이 대화를 들고 있고, 말할 때마다 짧은 호출 한 번을 한다.
// 작업 배정, 검사, 병합에는 관여하지 않는다.

const (
	chatQuestions = 3    // 사용자가 이만큼 말하면 더 묻지 않고 목표를 쓴다
	chatMessages  = 24   // 대화 한 번의 말 수 상한
	chatText      = 6000 // 말 하나의 글자 수 상한
)

// ChatView는 대화 답변과 이번 호출에 쓴 토큰이다.
type ChatView struct {
	Message string `json:"message"`
	Goal    string `json:"goal"`
	Tokens  int64  `json:"tokens"`
}

func checkChat(id string, messages []judge.ChatMessage) error {
	if id == "" || len(id) > 64 {
		return api.Errorf("bad_params", "대화 ID가 필요합니다")
	}
	if len(messages) == 0 || messages[len(messages)-1].Role != "user" {
		return api.Errorf("bad_params", "보낼 말을 적어 주세요")
	}
	if len(messages) > chatMessages {
		return api.Errorf("chat_too_long", "대화가 길어졌습니다. 지금 목표를 정찰벌에게 보내거나 새 대화를 시작하세요")
	}
	for _, m := range messages {
		if (m.Role != "user" && m.Role != "assistant") || strings.TrimSpace(m.Text) == "" {
			return api.Errorf("bad_params", "대화 내용이 올바르지 않습니다")
		}
		if len([]rune(m.Text)) > chatText {
			return api.Errorf("bad_params", "한 번에 %d자까지 보낼 수 있습니다", chatText)
		}
	}
	return nil
}

func mustWrite(messages []judge.ChatMessage) bool {
	n := 0
	for _, m := range messages {
		if m.Role == "user" {
			n++
		}
	}
	return n >= chatQuestions
}

// recentRuns는 "아까 그 기능에 이어서" 같은 말을 알아듣도록 지난 실행 셋을 짧게 적는다.
func recentRuns(ctx context.Context, st *store.Store) (string, error) {
	runs, err := st.Runs(ctx)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	for i, r := range runs {
		if i == 3 {
			break
		}
		fmt.Fprintf(&b, "- 실행 %d (%s): %s\n", r.ID, r.State, short(r.Goal, 300))
		tasks, err := st.RunTasks(ctx, r.ID)
		if err != nil {
			return "", err
		}
		for _, t := range tasks {
			fmt.Fprintf(&b, "  - %s (%s) %s\n", short(t.Title, 80), t.State, short(strings.Join(t.Scope, ", "), 200))
		}
	}
	return b.String(), nil
}

func short(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

func (d *Daemon) chatRoutes(s *api.Server) {
	// goal.chat {project, chat, messages}: 되묻거나 정찰벌에게 줄 목표를 쓴다. 실행을 만들지 않는다.
	s.Handle("goal.chat", d.withEngine(func(ctx context.Context, e *engine.Engine, st *store.Store, p json.RawMessage) (any, error) {
		var in struct {
			Chat     string              `json:"chat"`
			Messages []judge.ChatMessage `json:"messages"`
		}
		if err := decode(p, &in); err != nil {
			return nil, err
		}
		if err := checkChat(in.Chat, in.Messages); err != nil {
			return nil, err
		}
		recent, err := recentRuns(ctx, st)
		if err != nil {
			return nil, err
		}
		summary, rules := e.Overview()
		r, u, err := judge.New(judge.Config{}, st).Chat(ctx, in.Chat, judge.ChatInput{
			RepoSummary: summary, Rules: rules, Recent: recent, Messages: in.Messages, MustWrite: mustWrite(in.Messages),
		})
		if err != nil {
			return nil, api.Errorf("chat_failed", "%v", err)
		}
		return ChatView{Message: r.Message, Goal: strings.TrimSpace(r.Goal), Tokens: u.Input + u.CacheWrite + u.CacheRead + u.Output}, nil
	}))
}
