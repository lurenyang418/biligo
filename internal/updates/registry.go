package updates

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

const registry = "https://ghcr.io"
const manifestTypes = "application/vnd.oci.image.index.v1+json, application/vnd.docker.distribution.manifest.list.v2+json, application/vnd.oci.image.manifest.v1+json, application/vnd.docker.distribution.manifest.v2+json"
const createdLabel = "org.opencontainers.image.created"

var digestPattern = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)

func registryClient(transport http.RoundTripper) *http.Client {
	return &http.Client{
		Transport: transport,
		CheckRedirect: func(req *http.Request, previous []*http.Request) error {
			if len(previous) != 1 || !strings.Contains(previous[0].URL.Path, "/blobs/") ||
				req.URL.Scheme != "https" || req.URL.Host != "pkg-containers.githubusercontent.com" || req.URL.User != nil {
				return http.ErrUseLastResponse
			}
			req.Header.Del("Authorization")
			return nil
		},
	}
}

type imageManifest struct {
	Config struct {
		Digest string `json:"digest"`
	} `json:"config"`
	Manifests []struct {
		Digest   string `json:"digest"`
		Platform struct {
			OS   string `json:"os"`
			Arch string `json:"architecture"`
		} `json:"platform"`
	} `json:"manifests"`
}

func (c *Checker) imageTime(ctx context.Context) (time.Time, bool, error) {
	query := url.Values{"service": {"ghcr.io"}, "scope": {"repository:" + c.repository + ":pull"}}
	var auth struct {
		Token string `json:"token"`
	}
	if err := c.fetch(ctx, registry+"/token?"+query.Encode(), "", "", &auth); err != nil {
		return time.Time{}, false, err
	}
	if len(auth.Token) == 0 || len(auth.Token) > 8192 || strings.ContainsAny(auth.Token, "\r\n") {
		return time.Time{}, false, errors.New("GHCR 未返回有效的只读访问令牌")
	}
	base := registry + "/v2/" + c.repository
	var manifest imageManifest
	if err := c.fetch(ctx, base+"/manifests/"+c.config.Tag, manifestTypes, auth.Token, &manifest); err != nil {
		return time.Time{}, false, err
	}
	if manifest.Manifests != nil {
		var matching string
		for _, item := range manifest.Manifests {
			if item.Platform.OS == "linux" && item.Platform.Arch == c.arch && digestPattern.MatchString(item.Digest) {
				matching = item.Digest
				break
			}
		}
		if matching == "" {
			return time.Time{}, false, errors.New("发布仓库缺少当前架构的 Linux 镜像")
		}
		manifest = imageManifest{}
		if err := c.fetch(ctx, base+"/manifests/"+matching, manifestTypes, auth.Token, &manifest); err != nil {
			return time.Time{}, false, err
		}
	}
	if !digestPattern.MatchString(manifest.Config.Digest) {
		return time.Time{}, false, errors.New("镜像清单缺少有效的配置摘要")
	}
	var image struct {
		Created string `json:"created"`
		OS      string `json:"os"`
		Arch    string `json:"architecture"`
		Config  struct {
			Labels map[string]string `json:"Labels"`
		} `json:"config"`
	}
	if err := c.fetch(ctx, base+"/blobs/"+manifest.Config.Digest, "", auth.Token, &image); err != nil {
		return time.Time{}, false, err
	}
	if image.OS != "linux" || image.Arch != c.arch {
		return time.Time{}, false, errors.New("发布镜像的平台与当前架构不匹配")
	}
	if labelled, err := time.Parse(time.RFC3339Nano, image.Config.Labels[createdLabel]); err == nil && !labelled.IsZero() {
		return labelled.UTC(), true, nil
	}
	if created, err := time.Parse(time.RFC3339Nano, image.Created); err == nil && !created.IsZero() {
		return created.UTC(), false, nil
	}
	return time.Time{}, false, errors.New("发布镜像缺少有效的构建时间")
}

func (c *Checker) fetch(ctx context.Context, address, accept, token string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return errors.New("无法创建 GHCR 请求")
	}
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := c.client.Do(req)
	if err != nil {
		return errors.New("无法连接 GHCR")
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("GHCR 返回 HTTP %d", res.StatusCode)
	}
	const maxSize = 2 << 20
	body, err := io.ReadAll(io.LimitReader(res.Body, maxSize+1))
	if err != nil || len(body) > maxSize || json.Unmarshal(body, out) != nil {
		return errors.New("GHCR 返回了无效的镜像元数据")
	}
	return nil
}
