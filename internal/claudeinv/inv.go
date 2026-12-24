// Package claudeinv는 이 PC의 Claude Code 스킬, 플러그인, MCP 서버 목록을 읽는다.
// 설정창에서 작업자에게 무엇을 켤지 고르게 할 때 쓴다(사용자 설정 파일은 바꾸지 않는다).
package claudeinv

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Skill은 스킬 하나다. Name은 skillOverrides에 쓰는 이름이다(동기화 스킬은 "anthropic-skills:<이름>").
type Skill struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Source      string `json:"source"` // user | project | synced
}

// Plugin은 설치된 플러그인이다. 플러그인 스킬은 플러그인 단위로만 켜고 끌 수 있다.
type Plugin struct {
	ID      string   `json:"id"`
	Enabled bool     `json:"enabled"` // 사용자 설정에서 켜져 있는지
	Skills  []string `json:"skills"`
}

// MCPServer는 MCP 서버 하나다. Connector면 claude.ai 계정의 원격 커넥터다.
type MCPServer struct {
	Name      string          `json:"name"`
	Source    string          `json:"source"` // user | project | claude.ai
	Connector bool            `json:"connector"`
	Config    json.RawMessage `json:"-"` // 로컬 서버 정의(--mcp-config에 넘김)
}

// Inventory는 읽은 목록 전체다.
type Inventory struct {
	Skills  []Skill     `json:"skills"`
	Plugins []Plugin    `json:"plugins"`
	MCP     []MCPServer `json:"mcp"`
}

// Home은 ~/.claude 다.
func Home() string {
	if v := os.Getenv("CLAUDE_CONFIG_DIR"); v != "" {
		return v
	}
	h, _ := os.UserHomeDir()
	return filepath.Join(h, ".claude")
}

// Load는 파일에서 바로 읽을 수 있는 부분을 읽는다(claude.ai 커넥터 제외).
func Load(home, project string) Inventory {
	var inv Inventory
	inv.Skills = append(inv.Skills, skillsIn(filepath.Join(home, "skills"), "user", "")...)
	if project != "" {
		inv.Skills = append(inv.Skills, skillsIn(filepath.Join(project, ".claude", "skills"), "project", "")...)
	}
	// 동기화 스킬: skills/synced/<id>/<이름>/SKILL.md, 이름 앞에 anthropic-skills:
	if ids, err := os.ReadDir(filepath.Join(home, "skills", "synced")); err == nil {
		for _, id := range ids {
			if id.IsDir() {
				inv.Skills = append(inv.Skills, skillsIn(filepath.Join(home, "skills", "synced", id.Name()), "synced", "anthropic-skills:")...)
			}
		}
	}
	inv.Plugins = plugins(home)
	inv.MCP = localMCP(home, project)
	return inv
}

var frontRe = regexp.MustCompile(`(?m)^(name|description):\s*(.*)$`)

// skillsIn은 dir/<이름>/SKILL.md 들을 읽는다("synced" 폴더는 따로 다룬다).
func skillsIn(dir, source, prefix string) []Skill {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []Skill
	for _, e := range ents {
		if !isDir(filepath.Join(dir, e.Name()), e) || (source == "user" && e.Name() == "synced") {
			continue
		}
		name, desc := readSkill(filepath.Join(dir, e.Name(), "SKILL.md"))
		if name == "" {
			continue
		}
		out = append(out, Skill{Name: prefix + name, Description: desc, Source: source})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// isDir는 폴더 링크(심볼릭 링크·정션)도 폴더로 본다.
func isDir(path string, e os.DirEntry) bool {
	if e.IsDir() {
		return true
	}
	fi, err := os.Stat(path)
	return err == nil && fi.IsDir()
}

func readSkill(path string) (name, desc string) {
	f, err := os.Open(path)
	if err != nil {
		return "", ""
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	inFront := false
	for n := 0; sc.Scan() && n < 60; n++ {
		l := strings.TrimRight(sc.Text(), "\r")
		if l == "---" {
			if inFront {
				break
			}
			inFront = true
			continue
		}
		if m := frontRe.FindStringSubmatch(l); inFront && m != nil {
			v := strings.Trim(strings.TrimSpace(m[2]), `"'`)
			if m[1] == "name" {
				name = v
			} else {
				desc = v
			}
		}
	}
	if name == "" {
		name = filepath.Base(filepath.Dir(path))
	}
	return name, desc
}

func plugins(home string) []Plugin {
	var installed struct {
		Plugins map[string][]struct {
			InstallPath string `json:"installPath"`
		} `json:"plugins"`
	}
	b, err := os.ReadFile(filepath.Join(home, "plugins", "installed_plugins.json"))
	if err != nil || json.Unmarshal(b, &installed) != nil {
		return nil
	}
	var settings struct {
		EnabledPlugins map[string]bool `json:"enabledPlugins"`
	}
	if b, err := os.ReadFile(filepath.Join(home, "settings.json")); err == nil {
		_ = json.Unmarshal(b, &settings)
	}
	var out []Plugin
	for id, list := range installed.Plugins {
		p := Plugin{ID: id, Enabled: settings.EnabledPlugins[id], Skills: []string{}}
		if len(list) > 0 {
			_ = filepath.WalkDir(filepath.Join(list[len(list)-1].InstallPath, "skills"), func(path string, d os.DirEntry, err error) error {
				if err == nil && !d.IsDir() && d.Name() == "SKILL.md" {
					if n, _ := readSkill(path); n != "" {
						p.Skills = append(p.Skills, n)
					}
				}
				return nil
			})
		}
		sort.Strings(p.Skills)
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// localMCP는 ~/.claude.json(사용자, 프로젝트별)과 <project>/.mcp.json 의 서버다.
func localMCP(home, project string) []MCPServer {
	var out []MCPServer
	add := func(m map[string]json.RawMessage, source string) {
		names := make([]string, 0, len(m))
		for n := range m {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, n := range names {
			out = append(out, MCPServer{Name: n, Source: source, Config: m[n]})
		}
	}
	var cj struct {
		MCPServers map[string]json.RawMessage `json:"mcpServers"`
		Projects   map[string]struct {
			MCPServers map[string]json.RawMessage `json:"mcpServers"`
		} `json:"projects"`
	}
	if b, err := os.ReadFile(filepath.Join(filepath.Dir(home), ".claude.json")); err == nil && json.Unmarshal(b, &cj) == nil {
		add(cj.MCPServers, "user")
		for p, v := range cj.Projects {
			if project != "" && samePath(p, project) {
				add(v.MCPServers, "project")
			}
		}
	}
	if project != "" {
		var pj struct {
			MCPServers map[string]json.RawMessage `json:"mcpServers"`
		}
		if b, err := os.ReadFile(filepath.Join(project, ".mcp.json")); err == nil && json.Unmarshal(b, &pj) == nil {
			add(pj.MCPServers, "project")
		}
	}
	return out
}

func samePath(a, b string) bool {
	a, b = filepath.Clean(filepath.FromSlash(a)), filepath.Clean(filepath.FromSlash(b))
	if os.PathSeparator == '\\' {
		return strings.EqualFold(a, b)
	}
	return a == b
}

var connectorRe = regexp.MustCompile(`(?m)^claude\.ai ([^:]+):`)

// Connectors는 `claude mcp list` 출력에서 claude.ai 커넥터 이름을 읽는다(연결 확인 때문에 몇 초 걸린다).
func Connectors(ctx context.Context) ([]MCPServer, error) {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "claude", "mcp", "list")
	hide(cmd)
	b, err := cmd.Output()
	if err != nil && len(b) == 0 {
		return nil, err
	}
	var out []MCPServer
	for _, m := range connectorRe.FindAllStringSubmatch(string(b), -1) {
		out = append(out, MCPServer{Name: "claude.ai " + strings.TrimSpace(m[1]), Source: "claude.ai", Connector: true})
	}
	return out, nil
}

var nonAlnum = regexp.MustCompile(`[^A-Za-z0-9]+`)

// ConnectorToolPrefix는 커넥터 도구 이름 앞부분이다. 예: "claude.ai Claude Docs" → "mcp__claude_ai_Claude_Docs__".
func ConnectorToolPrefix(name string) string {
	return "mcp__" + strings.Trim(nonAlnum.ReplaceAllString(name, "_"), "_") + "__"
}
