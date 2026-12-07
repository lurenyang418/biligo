package server

import (
	"bytes"
	"container/list"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"strconv"
	"sync"
	"time"

	"biligo/internal/bilibili"
	"github.com/gin-gonic/gin"
)

const (
	imageCacheTTL     = 24 * time.Hour
	imageCacheBytes   = 32 << 20
	imageCacheEntries = 512
)

type cachedProxyImage struct {
	address           string
	expires           time.Time
	body              []byte
	contentType, etag string
}

type imageProxyCache struct {
	mu      sync.Mutex
	entries map[string]*list.Element
	lru     list.List
	bytes   int
	slots   chan struct{}
}

func newImageProxyCache() *imageProxyCache {
	return &imageProxyCache{entries: make(map[string]*list.Element), slots: make(chan struct{}, 4)}
}

func (cache *imageProxyCache) load(key string, now time.Time) (cachedProxyImage, bool) {
	cache.mu.Lock()
	defer cache.mu.Unlock()
	element := cache.entries[key]
	if element == nil {
		return cachedProxyImage{}, false
	}
	image := element.Value.(cachedProxyImage)
	if !now.Before(image.expires) {
		cache.remove(element)
		return cachedProxyImage{}, false
	}
	cache.lru.MoveToFront(element)
	return image, true
}

func (cache *imageProxyCache) store(image cachedProxyImage) {
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if existing := cache.entries[image.address]; existing != nil {
		cache.remove(existing)
	}
	cache.entries[image.address] = cache.lru.PushFront(image)
	cache.bytes += len(image.body)
	for cache.bytes > imageCacheBytes || len(cache.entries) > imageCacheEntries {
		cache.remove(cache.lru.Back())
	}
}

func (cache *imageProxyCache) remove(element *list.Element) {
	image := element.Value.(cachedProxyImage)
	cache.lru.Remove(element)
	delete(cache.entries, image.address)
	cache.bytes -= len(image.body)
}

func (cache *imageProxyCache) clear() {
	cache.mu.Lock()
	defer cache.mu.Unlock()
	clear(cache.entries)
	cache.lru.Init()
	cache.bytes = 0
}

func (s *Server) proxyImage(c *gin.Context) {
	raw := c.Query("url")
	if len(raw) > 4096 {
		biliError(c, http.StatusBadRequest, "无效的 B 站图片地址")
		return
	}
	address := bilibili.CoverURL(raw)
	if address == "" {
		biliError(c, http.StatusBadRequest, "无效的 B 站图片地址")
		return
	}
	image, hit, err := s.proxyImageContent(c.Request.Context(), address)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			biliError(c, http.StatusServiceUnavailable, "图片请求超时")
			return
		}
		biliError(c, http.StatusBadGateway, "无法读取上游图片")
		return
	}
	if len(image.body) == 0 {
		biliError(c, http.StatusNotFound, "图片不存在")
		return
	}
	status := "MISS"
	if hit {
		status = "HIT"
	}
	c.Header("X-Image-Cache", status)
	c.Header("ETag", image.etag)
	remaining := max(0, int64(time.Until(image.expires)/time.Second))
	c.Header("Cache-Control", "public, max-age="+strconv.FormatInt(remaining, 10))
	c.Header("Content-Type", image.contentType)
	c.Header("X-Content-Type-Options", "nosniff")
	http.ServeContent(c.Writer, c.Request, "", time.Time{}, bytes.NewReader(image.body))
}

func (s *Server) proxyImageContent(ctx context.Context, address string) (cachedProxyImage, bool, error) {
	if image, hit := s.images.load(address, time.Now()); hit {
		return image, true, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	select {
	case s.images.slots <- struct{}{}:
		defer func() { <-s.images.slots }()
	case <-ctx.Done():
		return cachedProxyImage{}, false, ctx.Err()
	}
	// Another request may have filled the cache while we waited.
	if image, hit := s.images.load(address, time.Now()); hit {
		return image, true, nil
	}
	cover, err := s.bili.CoverImage(ctx, address)
	if err != nil || len(cover.Body) == 0 {
		return cachedProxyImage{}, false, err
	}
	hash := sha256.Sum256(cover.Body)
	image := cachedProxyImage{
		address: address, expires: time.Now().Add(imageCacheTTL),
		body: cover.Body, contentType: coverMIME[cover.Extension],
		etag: "\"" + hex.EncodeToString(hash[:]) + "\"",
	}
	s.images.store(image)
	return image, false, nil
}
