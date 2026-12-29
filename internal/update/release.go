package update

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

const (
	releasesAPI  = "https://api.github.com/repos/wlsdn020416/cera/releases?per_page=100"
	DownloadPage = "https://github.com/wlsdn020416/cera/releases"

	maxList         = 8 << 20
	maxManifest     = 1 << 20
	maxAsset        = 1 << 30
	checkTimeout    = 30 * time.Second
	downloadTimeout = 30 * time.Minute
	stallTimeout    = time.Minute // 이만큼 한 바이트도 오지 않으면 그만둔다
)

// Release는 현재보다 높은 정식 릴리스다.
type Release struct {
	Version     string `json:"version"`
	Notes       string `json:"notes"` // 외부 글이다. 화면은 HTML로 실행되지 않게 그린다
	Size        int64  `json:"size"`  // 이 컴퓨터용 설치파일 크기(모르면 0)
	PageURL     string `json:"page_url"`
	Installable bool   `json:"installable"`      // 앱에서 바로 설치할 수 있는지
	Reason      string `json:"reason,omitempty"` // 바로 설치할 수 없는 이유

	url  string
	file File // 서명을 확인한 값
}

type ghAsset struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
	URL  string `json:"browser_download_url"`
}

type ghRelease struct {
	Tag        string    `json:"tag_name"`
	Draft      bool      `json:"draft"`
	Prerelease bool      `json:"prerelease"`
	Body       string    `json:"body"`
	URL        string    `json:"html_url"`
	Assets     []ghAsset `json:"assets"`
}

func (r ghRelease) asset(name string) (ghAsset, bool) {
	for _, a := range r.Assets {
		if name != "" && a.Name == name {
			return a, true
		}
	}
	return ghAsset{}, false
}

// latest는 초안과 사전 릴리스를 뺀 릴리스 가운데 버전이 가장 높은 것이다.
func latest(list []ghRelease) (ghRelease, bool) {
	var best ghRelease
	var top version
	found := false
	for _, r := range list {
		v, ok := parseVersion(r.Tag)
		if !ok || r.Draft || r.Prerelease || (found && !v.newer(top)) {
			continue
		}
		best, top, found = r, v, true
	}
	return best, found
}

// source는 릴리스를 읽고 파일을 받는 곳이다.
type source struct {
	client    *http.Client
	api       string
	publicKey string
	asset     string // 이 컴퓨터용 설치파일 이름
}

// newClient는 리다이렉트까지 HTTPS만 따라가는 클라이언트다.
func newClient(rt http.RoundTripper) *http.Client {
	if rt == nil {
		t := http.DefaultTransport.(*http.Transport).Clone()
		t.ResponseHeaderTimeout = checkTimeout
		rt = t
	}
	return &http.Client{Transport: rt, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if req.URL.Scheme != "https" {
			return errors.New("HTTPS가 아닌 주소로 이동하려 해 멈췄습니다")
		}
		if len(via) >= 5 {
			return errors.New("리다이렉트가 너무 많습니다")
		}
		return nil
	}}
}

func (s source) open(ctx context.Context, url string) (*http.Response, error) {
	if !strings.HasPrefix(url, "https://") {
		return nil, errors.New("HTTPS 주소가 아닙니다")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Cera") // 버전이나 사용자 정보는 보내지 않는다
	res, err := s.client.Do(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode != http.StatusOK {
		res.Body.Close()
		return nil, fmt.Errorf("서버 응답 %s", res.Status)
	}
	return res, nil
}

func (s source) read(ctx context.Context, url string, limit int64) ([]byte, error) {
	res, err := s.open(ctx, url)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err == nil && int64(len(b)) > limit {
		err = errors.New("응답이 너무 큽니다")
	}
	return b, err
}

// find는 current보다 높은 정식 릴리스를 찾는다. 없으면 nil이다.
func (s source) find(ctx context.Context, current string) (*Release, error) {
	ctx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	b, err := s.read(ctx, s.api, maxList)
	if err != nil {
		return nil, err
	}
	var list []ghRelease
	if err := json.Unmarshal(b, &list); err != nil {
		return nil, fmt.Errorf("릴리스 목록을 읽지 못했습니다: %w", err)
	}
	r, ok := latest(list)
	if !ok || !newer(r.Tag, current) {
		return nil, nil
	}
	v, _ := parseVersion(r.Tag)
	out := &Release{Version: v.String(), Notes: r.Body, PageURL: DownloadPage}
	if strings.HasPrefix(r.URL, "https://github.com/") {
		out.PageURL = r.URL
	}
	asset, ok := r.asset(s.asset)
	if !ok {
		out.Reason = "이 컴퓨터용 설치파일이 없습니다"
		return out, nil
	}
	out.Size, out.url = asset.Size, asset.URL
	if out.file, err = s.signedFile(ctx, r, asset); err != nil {
		out.Reason = err.Error()
		return out, nil
	}
	out.Installable = true
	return out, nil
}

func (s source) signedFile(ctx context.Context, r ghRelease, asset ghAsset) (File, error) {
	if s.publicKey == "" {
		return File{}, errors.New("이 앱에는 서명 확인용 공개 키가 없습니다")
	}
	list, okA := r.asset(ManifestName)
	sig, okB := r.asset(SignatureName)
	if !okA || !okB {
		return File{}, errors.New("서명되지 않은 릴리스입니다")
	}
	manifest, err := s.read(ctx, list.URL, maxManifest)
	if err != nil {
		return File{}, fmt.Errorf("서명 목록을 받지 못했습니다: %w", err)
	}
	signature, err := s.read(ctx, sig.URL, maxManifest)
	if err != nil {
		return File{}, fmt.Errorf("서명을 받지 못했습니다: %w", err)
	}
	m, err := OpenManifest(manifest, signature, s.publicKey)
	if err != nil {
		return File{}, err
	}
	f, err := m.file(r.Tag, asset.Name)
	if err == nil && f.Size != asset.Size {
		err = errors.New("서명된 크기가 릴리스 파일과 다릅니다")
	}
	return f, err
}

// download는 path에 새로 받는다. 서명된 크기보다 많이 받지 않는다. 내용 검증은 VerifyFile이 한다.
func (s source) download(parent context.Context, r *Release, path string, progress func(int64)) (err error) {
	ctx, cancel := context.WithTimeout(parent, downloadTimeout)
	defer func() {
		if err != nil && ctx.Err() != nil && parent.Err() == nil {
			err = errors.New("시간이 초과됐습니다")
		}
		cancel()
	}()
	stall := time.AfterFunc(stallTimeout, cancel)
	defer stall.Stop()
	res, err := s.open(ctx, r.url)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	body := io.LimitReader(res.Body, r.file.Size+1)
	buf := make([]byte, 256<<10)
	var done int64
	for {
		n, err := body.Read(buf)
		if n > 0 {
			stall.Reset(stallTimeout)
			if _, err := f.Write(buf[:n]); err != nil {
				return err
			}
			done += int64(n)
			progress(min(done, r.file.Size))
		}
		if err == io.EOF {
			return f.Close()
		}
		if err != nil {
			return err
		}
	}
}
