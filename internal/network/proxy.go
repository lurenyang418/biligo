package network

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
)

var ErrProxyURL = errors.New("网络代理地址无效，请使用 HTTP、HTTPS 或 SOCKS5 地址")

func ParseProxy(address string) (*url.URL, error) {
	address = strings.TrimSpace(address)
	if address == "" {
		return nil, nil
	}
	u, err := url.Parse(address)
	if err != nil || len(address) > 4096 || u.Hostname() == "" || u.Opaque != "" ||
		u.ForceQuery || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") ||
		strings.HasSuffix(u.Host, ":") {
		return nil, ErrProxyURL
	}
	switch u.Scheme {
	case "http", "https", "socks5", "socks5h":
	default:
		return nil, ErrProxyURL
	}
	if port := u.Port(); port != "" {
		number, err := strconv.ParseUint(port, 10, 16)
		if err != nil || number == 0 {
			return nil, ErrProxyURL
		}
	}
	return u, nil
}

// ProxyTransport reads the stored setting at the start of each request and
// retains one connection pool. Changing the setting retires the old pool.
type ProxyTransport struct {
	read func(context.Context) (string, error)
	base *http.Transport

	mu        sync.Mutex
	address   string
	transport *http.Transport
}

func NewProxyTransport(read func(context.Context) (string, error)) *ProxyTransport {
	return &ProxyTransport{base: http.DefaultTransport.(*http.Transport), read: read}
}

func (t *ProxyTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	address, err := t.read(request.Context())
	if err != nil {
		return nil, err
	}
	transport, err := t.transportFor(address)
	if err != nil {
		return nil, err
	}
	response, err := transport.RoundTrip(request)
	if err != nil && address != "" {
		if ctxErr := request.Context().Err(); ctxErr != nil {
			return nil, ctxErr
		}
		// Transport errors may quote userinfo or untrusted proxy responses.
		return nil, errors.New("网络代理连接失败")
	}
	return response, err
}

func (t *ProxyTransport) transportFor(address string) (*http.Transport, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.transport != nil && t.address == address {
		return t.transport, nil
	}
	proxy, err := ParseProxy(address)
	if err != nil {
		return nil, err
	}
	next := t.base.Clone()
	if proxy != nil {
		next.Proxy = http.ProxyURL(proxy)
	}
	if t.transport != nil {
		t.transport.CloseIdleConnections()
	}
	t.transport, t.address = next, address
	return next, nil
}

func (t *ProxyTransport) CloseIdleConnections() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.transport != nil {
		t.transport.CloseIdleConnections()
	}
}
