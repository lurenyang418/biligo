// Package updates checks the configured public biligo image on GHCR.
package updates

import (
	"context"
	"errors"
	"net/http"
	"os"
	"regexp"
	"runtime"
	"strings"
	"time"
)

var (
	// Set by the release build's Go linker flags.
	builtAt         string
	imageRepository = regexp.MustCompile(`^[a-z0-9]+(?:[._-][a-z0-9]+)*(?:/[a-z0-9]+(?:[._-][a-z0-9]+)*)+$`)
)

type Status struct {
	Available bool       `json:"update_available"`
	Channel   string     `json:"release_channel,omitempty"`
	Tag       string     `json:"checked_tag,omitempty"`
	Local     *time.Time `json:"local_built_at,omitempty"`
	Remote    *time.Time `json:"remote_pushed_at,omitempty"`
	CheckedAt *time.Time `json:"checked_at,omitempty"`
	Error     string     `json:"error,omitempty"`
}

type Checker struct {
	repository string
	arch       string
	client     *http.Client
	config     Status

	gate    chan struct{}
	expires time.Time
	cached  Status
}

func FromEnvironment() *Checker {
	stamp := os.Getenv("BILIGO_IMAGE_BUILT_AT")
	if stamp == "" {
		stamp = builtAt
	}
	return NewChecker(os.Getenv("BILIGO_IMAGE_REPOSITORY"), os.Getenv("BILIGO_RELEASE_CHANNEL"), stamp, nil)
}

func NewChecker(repository, channel, stamp string, transport http.RoundTripper) *Checker {
	base := &Checker{
		repository: strings.TrimPrefix(strings.TrimSpace(repository), "ghcr.io/"),
		arch:       runtime.GOARCH, client: registryClient(transport), gate: make(chan struct{}, 1),
	}
	if base.repository == "" {
		base.config.Error = "未配置 biligo 镜像仓库"
		return base
	}
	if len(base.repository) > 255 || !imageRepository.MatchString(base.repository) {
		base.config.Error = "biligo 镜像仓库地址无效"
		return base
	}
	switch strings.ToLower(strings.TrimSpace(channel)) {
	case "", "stable", "release", "latest":
		base.config.Channel, base.config.Tag = "stable", "latest"
	case "beta", "test", "testing":
		base.config.Channel, base.config.Tag = "beta", "beta"
	case "dev", "debug":
		base.config.Channel, base.config.Tag = "dev", "dev"
	default:
		base.config.Error = "biligo 发布渠道无效"
		return base
	}
	local, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(stamp))
	if err != nil || local.IsZero() {
		base.config.Error = "缺少有效的 biligo 构建时间"
		return base
	}
	local = local.UTC()
	base.config.Local = &local
	return base
}

func (c *Checker) Status(ctx context.Context) Status {
	status := c.config
	if status.Error != "" {
		return status
	}
	select {
	case c.gate <- struct{}{}:
		defer func() { <-c.gate }()
	case <-ctx.Done():
		status.Error = "更新检查已取消"
		return status
	}
	now := time.Now().UTC()
	if now.Before(c.expires) {
		return c.cached
	}
	status.CheckedAt = &now
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	remote, labelled, err := c.imageTime(ctx)
	ttl := 10 * time.Minute
	if err != nil {
		status.Error = err.Error()
		ttl = time.Minute
	} else {
		status.Remote = &remote
		threshold := time.Duration(0)
		if !labelled {
			threshold = 2 * time.Minute
		}
		status.Available = remote.Sub(*status.Local) > threshold
	}
	if ctx.Err() == nil || errors.Is(ctx.Err(), context.DeadlineExceeded) {
		c.cached, c.expires = status, time.Now().Add(ttl)
	}
	return status
}
