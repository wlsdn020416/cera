package skillshare

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func skill(t *testing.T, parts ...string) {
	t.Helper()
	dir := filepath.Join(parts...)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("---\nname: "+filepath.Base(dir)+"\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func client(t *testing.T) *Client {
	h := t.TempDir()
	return &Client{home: h, claude: filepath.Join(h, ".claude"), codex: filepath.Join(h, ".codex")}
}

func TestTableWithoutCLI(t *testing.T) {
	c := client(t)
	skill(t, c.claude, "skills", "review")
	skill(t, c.claude, "skills", "synced", "id", "docx")
	skill(t, c.codex, "skills", "review")
	skill(t, c.codex, "skills", ".system", "hidden")
	skill(t, c.home, ".agents", "skills", "copied")
	if err := os.WriteFile(filepath.Join(c.home, ".agents", "skills", ".skillshare-manifest.json"), []byte(`{"managed":{"copied":"abc"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	c.run = func(context.Context, ...string) ([]byte, error) { return nil, errMissing }
	v := c.Load(context.Background())
	if v.Installed || v.Configured || v.Error != "" {
		t.Fatalf("view = %+v", v)
	}
	if len(v.Skills) != 2 || v.Skills[0].Name != "copied" || v.Skills[0].In["codex"] != Shared ||
		v.Skills[1].In["claude"] != Local || v.Skills[1].In["codex"] != Local || v.Skills[1].In["opencode"] != "" {
		t.Fatalf("skills = %+v", v.Skills)
	}
	c.run = func(context.Context, ...string) ([]byte, error) {
		return nil, errors.New("config not found: run 'skillshare init' first")
	}
	if v = c.Load(context.Background()); !v.Installed || v.Configured || v.Error != "" {
		t.Fatalf("not configured = %+v", v)
	}
}

func TestSyncOnlyWhatWasPreviewed(t *testing.T) {
	c := client(t)
	items := `{"action":"add","name":"b","reason":"source only","is_sync":true},{"action":"modify","name":"a","reason":"local copy (sync --force to replace)","is_sync":true},{"action":"modify","name":"c","reason":"content changed","is_sync":true}`
	var synced [][]string
	c.run = func(_ context.Context, args ...string) ([]byte, error) {
		switch args[0] {
		case "status":
			return json.Marshal(map[string]any{"version": "1", "source": map[string]any{"path": filepath.Join(c.home, "src")}})
		case "diff":
			return []byte(`{"targets":[{"name":"claude","items":[` + items + `]}]}`), nil
		}
		synced = append(synced, args)
		items = ""
		return []byte(`{"details":[{"name":"claude","warnings":["claude: kept local: a","slow disk"]}]}`), nil
	}
	v := c.Load(context.Background())
	want := []Change{{"claude", "a", "keep"}, {"claude", "b", "add"}, {"claude", "c", "update"}}
	if !v.Configured || !slices.Equal(v.Changes, want) {
		t.Fatalf("changes = %+v", v.Changes)
	}
	for _, key := range []string{"", "old"} {
		if _, err := c.Sync(context.Background(), key); !errors.Is(err, ErrChanged) {
			t.Fatalf("key %q: %v", key, err)
		}
	}
	before := items
	items += `,{"action":"remove","name":"z","reason":"orphan","is_sync":true}`
	if _, err := c.Sync(context.Background(), v.Key); !errors.Is(err, ErrChanged) || len(synced) != 0 {
		t.Fatalf("stale preview: %v %v", err, synced)
	}
	items = before
	after, err := c.Sync(context.Background(), v.Key)
	if err != nil || len(after.Changes) != 0 || !slices.Equal(after.Warnings, []string{"slow disk"}) {
		t.Fatalf("sync = %+v %v", after, err)
	}
	if len(synced) != 1 || slices.Contains(synced[0], "--force") {
		t.Fatalf("args = %v", synced)
	}
}

func TestLinkedSkillIsShared(t *testing.T) {
	c := client(t)
	src := filepath.Join(c.home, "src")
	skill(t, src, "review")
	dir := filepath.Join(c.claude, "skills")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(src, "review"), filepath.Join(dir, "review")); err != nil {
		t.Skip(err)
	}
	got := c.table(map[string][]string{"claude": {dir}}, src)
	if len(got) != 1 || got[0].In["claude"] != Shared {
		t.Fatalf("skills = %+v", got)
	}
}

func TestFailureMessage(t *testing.T) {
	exit := errors.New("exit status 1")
	for _, tc := range []struct{ out, errOut, want string }{
		{`{"error":"broken"}`, "", "broken"},
		{"\n✗ config not found: run 'skillshare init' first\n", "", "config not found: run 'skillshare init' first"},
		{"", "✗ denied\n", "denied"},
		{"", "", "exit status 1"},
	} {
		if got := failure(exit, []byte(tc.out), []byte(tc.errOut)); got.Error() != tc.want {
			t.Errorf("failure(%q, %q) = %q", tc.out, tc.errOut, got)
		}
	}
	if failure(nil, []byte("ok"), nil) != nil {
		t.Error("성공을 오류로 봄")
	}
}
