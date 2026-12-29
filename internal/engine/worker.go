package engine

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/wlsdn020416/cera/internal/claudeinv"
)

// WorkerSettings는 Claude 작업자에게 무엇을 켤지다(설정창에서 고른다). 기본은 모두 꺼서 작업자를 가볍게 띄운다.
// 사용자의 Claude 설정 파일은 바꾸지 않고, 작업자를 띄울 때만 옵션으로 덮어쓴다.
type WorkerSettings struct {
	Allow         []string `json:"allow,omitempty"`
	AutoMode      bool     `json:"auto_mode"`      // 켜면 --permission-mode auto(묻는 창을 Claude가 판단), 끄면 acceptEdits
	Skills        []string `json:"skills"`         // 켤 스킬 이름(사용자·프로젝트·동기화 스킬)
	Plugins       []string `json:"plugins"`        // 켤 플러그인 id(플러그인 스킬은 플러그인 단위로만 켜고 끈다)
	MCP           []string `json:"mcp"`            // 켤 MCP 서버 이름(로컬 서버 이름, 커넥터는 "claude.ai 이름")
	BundledSkills bool     `json:"bundled_skills"` // Claude Code에 들어 있는 기본 스킬
	AllTools      bool     `json:"all_tools"`      // 끄면 파일·셸 도구만 준다(웹 검색, 하위 에이전트 등 제외)
	// KnownConnectors는 설정을 저장할 때 본 claude.ai 커넥터 이름이다(고르지 않은 커넥터를 막는 데 쓴다).
	KnownConnectors []string `json:"known_connectors,omitempty"`
}

// LoadWorkerSettings는 설정 파일을 읽는다(없으면 기본값: 모두 끔).
func LoadWorkerSettings(path string) (WorkerSettings, error) {
	var ws WorkerSettings
	if path == "" {
		return ws, nil
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return ws, nil
	}
	if err != nil {
		return ws, err
	}
	return ws, json.Unmarshal(b, &ws)
}

// SaveWorkerSettings는 설정 파일을 바꿔 쓴다(다음에 띄우는 작업자부터 적용).
func SaveWorkerSettings(path string, ws WorkerSettings) error {
	b, err := json.MarshalIndent(ws, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// leanTools는 AllTools가 꺼졌을 때 주는 기본 도구다.
var leanTools = []string{"Read", "Edit", "Write", "Bash", "PowerShell", "Glob", "Grep"}

// claudeWorkerArgs는 작업자 설정을 실행 옵션과 --settings JSON으로 바꾼다.
// 반환하는 옵션 중 값을 여러 개 받는 것(--mcp-config, --disallowedTools)은 뒤에 다른 옵션이 와야 한다.
func claudeWorkerArgs(ws WorkerSettings, inv claudeinv.Inventory, ceraExe string) (args []string, settings string) {
	set := map[string]any{"autoMemoryEnabled": false, "disableBundledSkills": !ws.BundledSkills}
	if len(ws.Allow) > 0 {
		set["permissions"] = map[string][]string{"allow": ws.Allow}
	}
	if ceraExe != "" {
		set["env"] = map[string]string{"PATH": filepath.Dir(ceraExe) + string(os.PathListSeparator) + os.Getenv("PATH")}
	}
	overrides := map[string]string{}
	for _, s := range inv.Skills {
		if !slices.Contains(ws.Skills, s.Name) {
			overrides[s.Name] = "off"
		}
	}
	if len(overrides) > 0 {
		set["skillOverrides"] = overrides
	}
	plugins := map[string]bool{}
	for _, p := range inv.Plugins {
		plugins[p.ID] = slices.Contains(ws.Plugins, p.ID)
	}
	if len(plugins) > 0 {
		set["enabledPlugins"] = plugins
	}
	// MCP: 고른 로컬 서버만 --mcp-config로 넘기고 나머지(사용자·프로젝트·플러그인 서버)는 --strict-mcp-config로 뺀다.
	local := map[string]json.RawMessage{}
	for _, m := range inv.MCP {
		if !m.Connector && slices.Contains(ws.MCP, m.Name) && len(m.Config) > 0 {
			local[m.Name] = m.Config
		}
	}
	cfg, _ := json.Marshal(map[string]any{"mcpServers": local})
	args = append(args, "--strict-mcp-config", "--mcp-config", string(cfg))
	// claude.ai 커넥터: 하나도 안 골랐으면 통째로 끄고, 일부만 골랐으면 나머지의 도구를 막는다.
	var picked, blocked []string
	for _, n := range ws.KnownConnectors {
		if slices.Contains(ws.MCP, n) {
			picked = append(picked, n)
		} else {
			blocked = append(blocked, claudeinv.ConnectorToolPrefix(n)+"*")
		}
	}
	set["disableClaudeAiConnectors"] = len(picked) == 0
	if len(picked) > 0 && len(blocked) > 0 {
		args = append(args, "--disallowedTools")
		args = append(args, blocked...)
	}
	if !ws.AllTools {
		tools := slices.Clone(leanTools)
		if len(ws.Skills) > 0 || len(ws.Plugins) > 0 || ws.BundledSkills {
			tools = append(tools, "Skill")
		}
		args = append(args, "--tools", strings.Join(tools, ","))
	}
	b, err := json.Marshal(set)
	if err != nil {
		return args, ""
	}
	return args, string(b)
}

// withStatusLine은 --settings JSON에 statusLine을 넣는다. 만들 수 없으면 사용자의 원래 설정이 그대로 쓰인다.
func withStatusLine(settings string, line map[string]any) string {
	var set map[string]any
	if line == nil || json.Unmarshal([]byte(settings), &set) != nil {
		return settings
	}
	set["statusLine"] = line
	b, err := json.Marshal(set)
	if err != nil {
		return settings
	}
	return string(b)
}

// withPermissionMode는 실행 명령의 --permission-mode 값을 바꾼다(없으면 붙인다).
func withPermissionMode(argv []string, mode string) []string {
	for i, a := range argv {
		if a == "--permission-mode" && i+1 < len(argv) {
			argv[i+1] = mode
			return argv
		}
		if strings.HasPrefix(a, "--permission-mode=") {
			argv[i] = "--permission-mode=" + mode
			return argv
		}
	}
	return append(argv, "--permission-mode", mode)
}
