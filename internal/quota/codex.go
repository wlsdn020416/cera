package quota

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"
)

// failure는 화면에 보일 조회 실패다. 외부 프로그램의 문구에는 계정 정보가 섞일 수 있어 정해 둔 문구만 쓴다.
type failure struct{ state, text string }

func (f *failure) Error() string { return f.text }

var (
	errQuery       = &failure{StateError, "Codex 사용 한도를 조회하지 못했습니다"}
	errTimeout     = &failure{StateError, "Codex 사용 한도 조회 시간이 초과됐습니다"}
	errOutput      = &failure{StateError, "Codex 사용 한도 응답을 읽을 수 없습니다"}
	errLogin       = &failure{StateLogin, "Codex 로그인이 필요합니다"}
	errMissing     = &failure{StateUnsupported, "Codex가 설치되어 있지 않습니다"}
	errUnsupported = &failure{StateUnsupported, "이 Codex 버전이나 계정은 사용 한도 조회를 지원하지 않습니다"}
)

const (
	exitGrace    = 500 * time.Millisecond // 입력을 닫은 뒤 스스로 끝나기를 기다리는 시간
	maxReplyLine = 4 << 20
)

type rpcReply struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    struct {
			Reason string `json:"reason"`
		} `json:"data"`
	} `json:"error"`
}

// queryCodex는 app-server를 띄워 한도를 한 번 읽는다. 어떻게 끝나든 띄운 프로세스와 그 자식을 정리하고 돌아온다.
func queryCodex(ctx context.Context, command []string, dir, version string) (*bool, []Bucket, error) {
	if _, err := exec.LookPath(command[0]); err != nil {
		return nil, nil, errMissing
	}
	cmd := exec.Command(command[0], command[1:]...)
	cmd.Dir = dir // 프로젝트 설정의 영향을 받지 않게 한다
	stderr := &tail{}
	cmd.Stderr = stderr
	cmd.WaitDelay = exitGrace
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, nil, errQuery
	}
	stdout, childOut, err := os.Pipe()
	if err != nil {
		stdin.Close()
		return nil, nil, errQuery
	}
	defer stdout.Close()
	cmd.Stdout = childOut
	tree, err := startTree(cmd)
	childOut.Close()
	if err != nil {
		stdin.Close()
		return nil, nil, errQuery
	}
	exited := make(chan struct{})
	go func() {
		defer close(exited)
		_ = cmd.Wait()
		tree.kill() // 먼저 끝난 부모가 남긴 자식까지 정리한다. 자식이 쥔 출력도 닫혀 읽기가 끝난다
	}()
	stop := context.AfterFunc(ctx, func() {
		tree.kill()
		stdout.Close() // 정리하지 못한 자식이 출력을 쥐고 있어도 읽기를 끝낸다
	})
	raw, err := converse(stdin, stdout, version)
	stdin.Close()
	select {
	case <-exited:
	case <-time.After(exitGrace):
		tree.kill()
		<-exited
	}
	stop()
	tree.close()

	if err == nil {
		return parseLimits(raw)
	}
	if ctx.Err() != nil {
		return nil, nil, errTimeout
	}
	if errors.Is(err, io.EOF) && (cmd.ProcessState.ExitCode() == 2 || stderr.noAppServer()) {
		return nil, nil, errUnsupported
	}
	return nil, nil, err
}

// converse는 initialize, initialized, account/rateLimits/read를 순서대로 부르고 마지막 응답을 돌려준다.
func converse(w io.Writer, r io.Reader, version string) (json.RawMessage, error) {
	if version == "" {
		version = "dev"
	}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), maxReplyLine)
	enc := json.NewEncoder(w)
	// 쓰기 오류는 곧바로 판단하지 않는다. 프로세스가 끝났으면 읽기에서 EOF로 드러난다.
	_ = enc.Encode(map[string]any{"id": 1, "method": "initialize", "params": map[string]any{
		"clientInfo": map[string]string{"name": "cera", "title": "Cera", "version": version}}})
	if _, err := reply(sc, "1"); err != nil {
		return nil, err
	}
	_ = enc.Encode(map[string]any{"method": "initialized"})
	_ = enc.Encode(map[string]any{"id": 2, "method": "account/rateLimits/read"})
	return reply(sc, "2")
}

func reply(sc *bufio.Scanner, id string) (json.RawMessage, error) {
	for sc.Scan() {
		if len(strings.TrimSpace(sc.Text())) == 0 {
			continue
		}
		var m rpcReply
		if json.Unmarshal(sc.Bytes(), &m) != nil {
			return nil, errOutput
		}
		if m.Method != "" || string(m.ID) != id { // 알림이나 서버가 보낸 요청
			continue
		}
		if m.Error == nil {
			return slices.Clone(m.Result), nil
		}
		text := strings.ToLower(m.Error.Message)
		has := func(words ...string) bool {
			return slices.ContainsFunc(words, func(w string) bool { return strings.Contains(text, w) })
		}
		switch {
		case m.Error.Code == -32601, m.Error.Data.Reason == "usageUnavailable", has("unknown variant", "method not found"):
			return nil, errUnsupported
		case has("authentication required", "unauthorized", "not logged in", "login required"):
			return nil, errLogin
		}
		return nil, errQuery
	}
	if errors.Is(sc.Err(), bufio.ErrTooLong) {
		return nil, errOutput
	}
	return nil, io.EOF
}

type limitWindow struct {
	Used   json.RawMessage `json:"usedPercent"`
	Window json.RawMessage `json:"windowDurationMins"`
	Resets json.RawMessage `json:"resetsAt"`
}

// parseLimits는 읽을 수 있는 한도를 모두 옮긴다. 일부가 빠지거나 형식이 달라도 나머지는 쓴다.
func parseLimits(raw json.RawMessage) (*bool, []Bucket, error) {
	var res struct {
		Allowed json.RawMessage `json:"ordinaryUsageAllowed"`
		Single  json.RawMessage `json:"rateLimits"`
		ByID    json.RawMessage `json:"rateLimitsByLimitId"`
	}
	if len(raw) == 0 || string(raw) == "null" || json.Unmarshal(raw, &res) != nil {
		return nil, nil, errOutput
	}
	var allowed *bool
	if json.Unmarshal(res.Allowed, &allowed) != nil {
		allowed = nil
	}
	var byID map[string]json.RawMessage
	_ = json.Unmarshal(res.ByID, &byID)
	var out []Bucket
	if len(byID) == 0 {
		out = snapshot("", res.Single)
	} else {
		ids := make([]string, 0, len(byID))
		for id := range byID {
			ids = append(ids, id)
		}
		slices.SortFunc(ids, func(a, b string) int { // 기본 한도(codex)를 맨 앞에 둔다
			if (a == "codex") != (b == "codex") {
				if a == "codex" {
					return -1
				}
				return 1
			}
			return strings.Compare(a, b)
		})
		for _, id := range ids {
			out = append(out, snapshot(id, byID[id])...)
		}
	}
	return allowed, out[:min(len(out), maxBuckets)], nil
}

func snapshot(id string, raw json.RawMessage) []Bucket {
	var s struct {
		ID        json.RawMessage `json:"limitId"`
		Name      json.RawMessage `json:"limitName"`
		Primary   json.RawMessage `json:"primary"`
		Secondary json.RawMessage `json:"secondary"`
	}
	if json.Unmarshal(raw, &s) != nil {
		return nil
	}
	if id == "" {
		_ = json.Unmarshal(s.ID, &id)
	}
	if id == "" {
		id = "codex"
	}
	var name string
	_ = json.Unmarshal(s.Name, &name)
	if name == "" && id != "codex" {
		name = id
	}
	var out []Bucket
	for _, w := range []struct {
		key string
		raw json.RawMessage
	}{{"primary", s.Primary}, {"secondary", s.Secondary}} {
		var v *limitWindow
		if json.Unmarshal(w.raw, &v) != nil || v == nil {
			continue
		}
		b := Bucket{ID: id + ":" + w.key, Name: name, UsedPercent: percent(v.Used)}
		b.WindowMin = positive(whole(v.Window))
		b.ResetsMs = millis(whole(v.Resets))
		if b.WindowMin != nil || b.UsedPercent != nil || b.ResetsMs != nil {
			out = append(out, b)
		}
	}
	return out
}

// tail은 app-server가 없는 버전인지 가리는 데만 쓰는 stderr 끝부분이다. 어디에도 남기지 않는다.
type tail struct {
	mu sync.Mutex
	b  []byte
}

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.b = append(t.b, p...)
	if over := len(t.b) - 8<<10; over > 0 {
		t.b = slices.Clone(t.b[over:])
	}
	return len(p), nil
}

// noAppServer는 하위 명령을 모르거나, app-server를 첫 지시로 받아 화면을 띄우려다 실패한 이전 버전인지다.
func (t *tail) noAppServer() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	s := strings.ToLower(string(t.b))
	return strings.Contains(s, "unrecognized subcommand") || strings.Contains(s, "stdin is not a terminal")
}
