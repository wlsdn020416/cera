package main

import (
	"crypto/ed25519"
	"encoding/base64"
	"os"
	"path/filepath"
	"testing"

	"github.com/wlsdn020416/cera/internal/update"
)

func TestKeygenAndSign(t *testing.T) {
	dir := t.TempDir()
	keyPath := filepath.Join(dir, "test.key")
	if err := keygen(keyPath); err != nil {
		t.Fatal(err)
	}
	if err := keygen(keyPath); err == nil {
		t.Fatal("이미 있는 키를 덮어썼다")
	}
	key, err := readKey(keyPath)
	if err != nil {
		t.Fatal(err)
	}
	public := base64.StdEncoding.EncodeToString(key.Public().(ed25519.PublicKey))
	if err := sign(keyPath, dir, "1.2.3", public); err == nil {
		t.Fatal("설치파일 없이 목록을 만들었다")
	}
	if err := os.WriteFile(filepath.Join(dir, "Cera.dmg"), []byte("dmg"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := sign(keyPath, dir, "1.2.3", ""); err == nil {
		t.Fatal("앱의 공개 키와 다른 키로 서명했다")
	}
	if err := sign(keyPath, dir, "1.2.3", public); err != nil {
		t.Fatal(err)
	}
	manifest, _ := os.ReadFile(filepath.Join(dir, update.ManifestName))
	sig, _ := os.ReadFile(filepath.Join(dir, update.SignatureName))
	m, err := update.OpenManifest(manifest, sig, public)
	if err != nil || m.Version != "1.2.3" || len(m.Files) != 1 || m.Files[0].Name != "Cera.dmg" || m.Files[0].Size != 3 {
		t.Fatalf("%+v %v", m, err)
	}
}

func TestKeygenRefusesRepository(t *testing.T) {
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(repo, "secret.key")
	if err := keygen(path); err == nil {
		t.Fatal("저장소 안에 비밀 키를 만들었다")
	}
	if _, err := os.Stat(path); err == nil {
		t.Fatal("비밀 키 파일이 남았다")
	}
}
