package daemon

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/wlsdn020416/cera/internal/agents"
	"github.com/wlsdn020416/cera/internal/api"
)

func (d *Daemon) agentFile() string { return filepath.Join(d.cfg.Home, "agents.json") }

func (d *Daemon) agentSettings() agents.Settings {
	var s agents.Settings
	data, err := os.ReadFile(d.agentFile())
	if err != nil || json.Unmarshal(data, &s) != nil || !s.Valid() {
		return agents.Defaults()
	}
	return s
}

func (d *Daemon) agentRoutes(s *api.Server) {
	s.Handle("agents.get", func(ctx context.Context, c *api.Conn, p json.RawMessage) (any, error) {
		return d.agentSettings(), nil
	})
	s.Handle("agents.set", func(ctx context.Context, c *api.Conn, p json.RawMessage) (any, error) {
		var settings agents.Settings
		if err := decode(p, &settings); err != nil {
			return nil, err
		}
		if !settings.Valid() {
			return nil, api.Errorf("bad_params", "invalid agent settings")
		}
		return settings, saveJSON(d.agentFile(), settings)
	})
}
