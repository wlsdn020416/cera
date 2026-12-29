package daemon

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/wlsdn020416/cera/internal/api"
)

type languageSettings struct {
	Choice   string `json:"choice"`
	Resolved string `json:"resolved"`
}

func (l languageSettings) valid() bool {
	return (l.Choice == "system" || l.Choice == "ko" || l.Choice == "en") &&
		(l.Resolved == "ko" || l.Resolved == "en")
}

func (d *Daemon) languageFile() string { return filepath.Join(d.cfg.Home, "language.json") }

func (d *Daemon) language() languageSettings {
	var l languageSettings
	b, err := os.ReadFile(d.languageFile())
	if err != nil || json.Unmarshal(b, &l) != nil || !l.valid() {
		return languageSettings{Choice: "system", Resolved: "ko"}
	}
	return l
}

// 프로젝트 엔진이 살아 있는 동안에도 호출마다 화면이 마지막으로 알린 언어를 쓴다.
func (d *Daemon) resolvedLanguage() string { return d.language().Resolved }

func (d *Daemon) languageRoutes(s *api.Server) {
	s.Handle("language.get", func(ctx context.Context, c *api.Conn, p json.RawMessage) (any, error) {
		return d.language().Choice, nil
	})
	s.Handle("language.set", func(ctx context.Context, c *api.Conn, p json.RawMessage) (any, error) {
		var l languageSettings
		if err := decode(p, &l); err != nil {
			return nil, err
		}
		if !l.valid() {
			return nil, api.Errorf("bad_params", "invalid language choice or resolved language")
		}
		return l.Choice, saveJSON(d.languageFile(), l)
	})
}
