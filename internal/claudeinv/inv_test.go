package claudeinv

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestLoadAndPrefix(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, ".claude")
	w := func(p, s string) {
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(s), 0o644)
	}
	w(filepath.Join(home, "skills", "alpha", "SKILL.md"), "---\nname: alpha\ndescription: \"첫 스킬\"\n---\nbody")
	w(filepath.Join(home, "skills", "synced", "id1", "docx", "SKILL.md"), "---\nname: docx\n---\n")
	pl := filepath.Join(root, "plug")
	w(filepath.Join(pl, "skills", "cat", "beta", "SKILL.md"), "---\nname: beta\n---\n")
	ip, _ := json.Marshal(pl)
	w(filepath.Join(home, "plugins", "installed_plugins.json"), `{"plugins":{"p@m":[{"installPath":`+string(ip)+`}]}}`)
	w(filepath.Join(home, "settings.json"), `{"enabledPlugins":{"p@m":true}}`)
	w(filepath.Join(root, ".claude.json"), `{"mcpServers":{"fs":{"command":"x"}}}`)

	inv := Load(home, "")
	if len(inv.Skills) != 2 || inv.Skills[0].Name != "alpha" || inv.Skills[0].Description != "첫 스킬" || inv.Skills[1].Name != "anthropic-skills:docx" {
		t.Fatalf("skills = %+v", inv.Skills)
	}
	if len(inv.Plugins) != 1 || !inv.Plugins[0].Enabled || len(inv.Plugins[0].Skills) != 1 || inv.Plugins[0].Skills[0] != "beta" {
		t.Fatalf("plugins = %+v", inv.Plugins)
	}
	if len(inv.MCP) != 1 || inv.MCP[0].Name != "fs" || string(inv.MCP[0].Config) != `{"command":"x"}` {
		t.Fatalf("mcp = %+v", inv.MCP)
	}
	if p := ConnectorToolPrefix("claude.ai Claude Docs"); p != "mcp__claude_ai_Claude_Docs__" {
		t.Fatalf("prefix = %s", p)
	}
}
