// update-sign은 자동 업데이트용 서명 키와 서명된 파일 목록을 만든다.
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/wlsdn020416/cera/internal/update"
)

const usage = `사용법(저장소 폴더에서 실행):

  go run ./scripts/update-sign keygen -key <비밀 키 파일>
      키를 새로 만든다. 비밀 키는 저장소 밖의 파일에만 쓰고 화면에는 공개 키만 보인다.
      공개 키를 internal/update/public_key.txt에 넣고 앱을 빌드한다.

  go run ./scripts/update-sign sign -key <비밀 키 파일> [-dir dist]
      폴더의 설치파일로 cera-update.json과 cera-update.json.sig를 만든다.
      버전은 app/wails.json에서 읽는다.

배포 순서:
  1. app/wails.json의 버전을 올리고 macOS와 Windows 설치파일을 만들어 dist에 모은다.
  2. sign을 실행한다.
  3. 설치파일, cera-update.json, cera-update.json.sig를 v<버전> 릴리스에 함께 올린다.

비밀 키를 잃으면 이미 설치된 앱은 자동 업데이트를 받을 수 없다. 안전한 곳에 따로 보관한다.`

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "update-sign:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		fmt.Println(usage)
		return nil
	}
	fs := flag.NewFlagSet(args[0], flag.ContinueOnError)
	fs.Usage = func() { fmt.Fprintln(os.Stderr, usage) }
	key := fs.String("key", "", "비밀 키 파일")
	dir := fs.String("dir", "dist", "설치파일 폴더")
	if err := fs.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if *key == "" {
		return errors.New("-key가 필요합니다")
	}
	switch args[0] {
	case "keygen":
		return keygen(*key)
	case "sign":
		version, err := appVersion("app/wails.json")
		if err != nil {
			return err
		}
		return sign(*key, *dir, version, update.PublicKey())
	}
	return fmt.Errorf("없는 명령입니다: %s", args[0])
}

func keygen(path string) error {
	abs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	for d := filepath.Dir(abs); ; d = filepath.Dir(d) {
		if _, err := os.Stat(filepath.Join(d, ".git")); err == nil {
			return errors.New("비밀 키는 git 저장소 밖에 두세요")
		}
		if filepath.Dir(d) == d {
			break
		}
	}
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	// 이미 있는 키는 덮어쓰지 않는다. 잃으면 되돌릴 수 없다.
	f, err := os.OpenFile(abs, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.WriteString(base64.StdEncoding.EncodeToString(private.Seed()) + "\n"); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	fmt.Println("비밀 키:", abs)
	fmt.Println("공개 키:", base64.StdEncoding.EncodeToString(public))
	return nil
}

func readKey(path string) (ed25519.PrivateKey, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	seed, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(b)))
	if err != nil || len(seed) != ed25519.SeedSize {
		return nil, errors.New("비밀 키 파일이 올바르지 않습니다") // 내용은 출력하지 않는다
	}
	return ed25519.NewKeyFromSeed(seed), nil
}

func appVersion(path string) (string, error) {
	var c struct {
		Info struct {
			ProductVersion string `json:"productVersion"`
		} `json:"info"`
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	err = json.Unmarshal(b, &c)
	return c.Info.ProductVersion, err
}

func sign(keyPath, dir, version, appKey string) error {
	key, err := readKey(keyPath)
	if err != nil {
		return err
	}
	public := base64.StdEncoding.EncodeToString(key.Public().(ed25519.PublicKey))
	if public != appKey {
		return errors.New("비밀 키가 internal/update/public_key.txt의 공개 키와 짝이 맞지 않습니다")
	}
	m := update.Manifest{Version: version}
	for _, name := range update.AssetNames() {
		f, err := update.HashFile(filepath.Join(dir, name))
		if errors.Is(err, os.ErrNotExist) {
			fmt.Println("없음:", name)
			continue
		}
		if err != nil {
			return err
		}
		f.Name = name
		m.Files = append(m.Files, f)
		fmt.Println("추가:", name)
	}
	if len(m.Files) == 0 {
		return fmt.Errorf("%s에 설치파일이 없습니다", dir)
	}
	manifest, signature, err := update.Sign(m, key)
	if err != nil {
		return err
	}
	if _, err := update.OpenManifest(manifest, signature, public); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, update.ManifestName), manifest, 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, update.SignatureName), signature, 0o644); err != nil {
		return err
	}
	fmt.Printf("완료: %s (%s)\n", filepath.Join(dir, update.ManifestName), version)
	return nil
}
