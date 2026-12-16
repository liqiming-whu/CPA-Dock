package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

const (
	coreRepo  = "router-for-me/CLIProxyAPI"
	panelRepo = "router-for-me/Cli-Proxy-API-Management-Center"
)

func repository(kind string) string {
	if kind == "core" {
		return coreRepo
	}
	return panelRepo
}
func approvedURL(u *url.URL) bool {
	if u.Scheme != "https" || u.Port() != "" || u.User != nil {
		return false
	}
	switch strings.ToLower(u.Hostname()) {
	case "api.github.com", "github.com", "objects.githubusercontent.com", "release-assets.githubusercontent.com", "github-releases.githubusercontent.com":
		return true
	}
	return false
}

var upstream = &http.Client{
	Timeout: 4 * time.Minute,
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) > 6 || !approvedURL(req.URL) {
			return errors.New("拒绝非预期的发布地址")
		}
		return nil
	},
}

type fetcher func(context.Context, string, int64, func(int64, int64)) ([]byte, *url.URL, error)

func fetch(ctx context.Context, raw string, maxBytes int64, progress func(int64, int64)) ([]byte, *url.URL, error) {
	u, e := url.Parse(raw)
	if e != nil || !approvedURL(u) {
		return nil, nil, errors.New("发布地址不受支持")
	}
	req, e := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if e != nil {
		return nil, nil, e
	}
	req.Header.Set("User-Agent", "CPA-Dock/"+version)
	r, e := upstream.Do(req)
	if e != nil {
		return nil, nil, errors.New("无法连接 GitHub，请检查网络或系统代理")
	}
	defer r.Body.Close()
	if r.StatusCode != 200 {
		return nil, nil, fmt.Errorf("GitHub 返回 HTTP %d", r.StatusCode)
	}
	if r.ContentLength > maxBytes {
		return nil, nil, errors.New("发布资源超过大小限制")
	}
	var reader io.Reader = r.Body
	if progress != nil {
		reader = &progressReader{Reader: reader, total: r.ContentLength, report: progress}
	}
	b, err := readBounded(reader, maxBytes)
	if err != nil {
		return nil, nil, errors.New("下载未完成")
	}
	return b, r.Request.URL, nil
}

type progressReader struct {
	io.Reader
	total, read int64
	report      func(int64, int64)
}

func (r *progressReader) Read(b []byte) (int, error) {
	n, e := r.Reader.Read(b)
	r.read += int64(n)
	r.report(r.read, r.total)
	return n, e
}
func apiAsset(kind string, data []byte) (asset, error) {
	var rel struct {
		Tag     string `json:"tag_name"`
		Draft   bool   `json:"draft"`
		Preview bool   `json:"prerelease"`
		Assets  []struct {
			Name, Digest string
			Size         int64
		} `json:"assets"`
	}
	if err := json.Unmarshal(data, &rel); err != nil || !semver.MatchString(rel.Tag) || rel.Draft || rel.Preview {
		return asset{}, errors.New("发布信息无效")
	}
	name := filename(kind, rel.Tag)
	for _, a := range rel.Assets {
		if a.Name != name || a.Size < 1 || !strings.HasPrefix(a.Digest, "sha256:") {
			continue
		}
		h := strings.TrimPrefix(a.Digest, "sha256:")
		if !hexHash.MatchString(h) {
			continue
		}
		return asset{rel.Tag, name, strings.ToLower(h), a.Size}, nil
	}
	return asset{}, errors.New("未找到带校验值的发布包")
}
func releasePath(kind, tag, name string) string {
	return "/" + repository(kind) + "/releases/download/" + tag + "/" + name
}

var hashRx = regexp.MustCompile(`sha256:([a-fA-F0-9]{64})\b`)

func webAsset(kind, tag string, body []byte) (asset, error) {
	if !semver.MatchString(tag) {
		return asset{}, errors.New("无法识别版本")
	}
	name := filename(kind, tag)
	page := string(body)
	// Limit the digest search to the same release asset, never the next archive.
	for _, cell := range strings.Split(page, "</li>") {
		marker := `href="` + releasePath(kind, tag, name) + `"`
		_, rest, ok := strings.Cut(cell, marker)
		if !ok {
			continue
		}
		rest, _, _ = strings.Cut(rest, "<a ")
		if h := hashRx.FindStringSubmatch(rest); len(h) == 2 {
			return asset{tag, name, strings.ToLower(h[1]), 0}, nil
		}
	}
	return asset{}, errors.New("GitHub 发布页缺少本平台的校验值")
}
func latest(ctx context.Context, get fetcher, kind string) (asset, error) {
	c, cancel := context.WithTimeout(ctx, 15*time.Second)
	data, _, e := get(c, "https://api.github.com/repos/"+repository(kind)+"/releases/latest", 5<<20, nil)
	cancel()
	if e == nil {
		if a, err := apiAsset(kind, data); err == nil {
			return a, nil
		}
	}
	c, cancel = context.WithTimeout(ctx, 35*time.Second)
	defer cancel()
	base := "https://github.com/" + repository(kind) + "/releases/"
	_, end, err := get(c, base+"latest", 8<<20, nil)
	if err != nil {
		return asset{}, err
	}
	prefix := "/" + repository(kind) + "/releases/tag/"
	if end == nil || end.Host != "github.com" || !strings.HasPrefix(end.Path, prefix) {
		return asset{}, errors.New("发布页跳转异常")
	}
	tag := strings.TrimPrefix(end.Path, prefix)
	if !semver.MatchString(tag) {
		return asset{}, errors.New("未找到稳定版")
	}
	data, _, err = get(c, base+"expanded_assets/"+tag, 4<<20, nil)
	if err != nil {
		return asset{}, err
	}
	return webAsset(kind, tag, data)
}
func pull(ctx context.Context, get fetcher, home, kind string, a asset, notify func(int64, int64)) (part, error) {
	if !semver.MatchString(a.Version) || !hexHash.MatchString(a.Hash) || a.Name != filename(kind, a.Version) {
		return part{}, errors.New("请先检查更新")
	}
	limit := int64(maxArchive)
	if kind == "panel" {
		limit = maxPanel
	}
	b, _, err := get(ctx, "https://github.com"+releasePath(kind, a.Version, a.Name), limit, notify)
	if err != nil {
		return part{}, err
	}
	if a.Size == 0 {
		a.Size = int64(len(b))
	}
	return stage(home, kind, a, b)
}
