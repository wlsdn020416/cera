package update

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

// 릴리스에 함께 올리는 서명 목록이다. scripts/update-sign이 만든다.
const (
	ManifestName  = "cera-update.json"
	SignatureName = "cera-update.json.sig"
)

//go:embed public_key.txt
var publicKeyFile string

// PublicKey는 앱에 넣은 공개 키(base64)다. 넣지 않았으면 ""이고 자동 설치가 꺼진다.
func PublicKey() string {
	for line := range strings.Lines(publicKeyFile) {
		if line = strings.TrimSpace(line); line != "" && !strings.HasPrefix(line, "#") {
			return line
		}
	}
	return ""
}

// Manifest는 릴리스 하나의 설치파일 목록이다.
type Manifest struct {
	Version string `json:"version"`
	Files   []File `json:"files"`
}

// File은 설치파일 하나다.
type File struct {
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// AssetName은 이 플랫폼의 설치파일 이름이다. 지원하지 않으면 "".
func AssetName(goos, goarch string) string {
	switch {
	case goos == "darwin":
		return "Cera.dmg" // Apple Silicon과 Intel을 함께 담는다
	case goos == "windows" && (goarch == "amd64" || goarch == "arm64"):
		return "Cera-" + goarch + "-installer.exe"
	}
	return ""
}

// AssetNames는 릴리스에 올릴 수 있는 설치파일 이름 전부다.
func AssetNames() []string {
	return []string{AssetName("darwin", ""), AssetName("windows", "amd64"), AssetName("windows", "arm64")}
}

// Sign은 목록과 서명(base64)을 만든다.
func Sign(m Manifest, key ed25519.PrivateKey) (manifest, signature []byte, err error) {
	if _, ok := parseVersion(m.Version); !ok {
		return nil, nil, fmt.Errorf("잘못된 버전: %q", m.Version)
	}
	manifest, err = json.MarshalIndent(m, "", "  ")
	if err != nil {
		return nil, nil, err
	}
	manifest = append(manifest, '\n')
	signature = []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(key, manifest)) + "\n")
	return manifest, signature, nil
}

// OpenManifest는 서명을 확인한 뒤에만 목록을 읽는다.
func OpenManifest(manifest, signature []byte, publicKey string) (Manifest, error) {
	var m Manifest
	key, err := base64.StdEncoding.DecodeString(publicKey)
	if err != nil || len(key) != ed25519.PublicKeySize {
		return m, errors.New("공개 키가 올바르지 않습니다")
	}
	sig, err := base64.StdEncoding.DecodeString(string(bytes.TrimSpace(signature)))
	if err != nil || !ed25519.Verify(key, manifest, sig) {
		return m, errors.New("서명이 맞지 않습니다")
	}
	if err := json.Unmarshal(manifest, &m); err != nil {
		return m, fmt.Errorf("파일 목록을 읽지 못했습니다: %w", err)
	}
	return m, nil
}

// file은 목록이 이 릴리스의 것인지 확인하고 name의 항목을 찾는다.
func (m Manifest) file(release, name string) (File, error) {
	want, okA := parseVersion(release)
	got, okB := parseVersion(m.Version)
	if !okA || !okB || want != got {
		return File{}, fmt.Errorf("서명된 버전(%s)이 릴리스(%s)와 다릅니다", m.Version, release)
	}
	for _, f := range m.Files {
		if f.Name == name {
			if sum, err := hex.DecodeString(f.SHA256); err != nil || len(sum) != sha256.Size || f.Size <= 0 || f.Size > maxAsset {
				return File{}, errors.New("서명 목록의 크기나 체크섬이 올바르지 않습니다")
			}
			return f, nil
		}
	}
	return File{}, errors.New("서명 목록에 이 컴퓨터용 설치파일이 없습니다")
}

// HashFile은 파일의 크기와 SHA-256이다.
func HashFile(path string) (File, error) {
	f, err := os.Open(path)
	if err != nil {
		return File{}, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	return File{Size: n, SHA256: hex.EncodeToString(h.Sum(nil))}, err
}

// VerifyFile은 받은 파일의 크기와 체크섬이 서명된 값과 같은지 본다.
func VerifyFile(path string, want File) error {
	got, err := HashFile(path)
	if err != nil {
		return err
	}
	if got.Size != want.Size {
		return errors.New("받은 파일의 크기가 다릅니다")
	}
	if !strings.EqualFold(got.SHA256, want.SHA256) {
		return errors.New("받은 파일의 체크섬이 다릅니다")
	}
	return nil
}
