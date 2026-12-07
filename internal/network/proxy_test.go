package network

import (
	"bufio"
	"context"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
)

func TestProxyTransportUsesCurrentSettings(t *testing.T) {
	t.Setenv("HTTP_PROXY", "")
	t.Setenv("http_proxy", "")
	t.Setenv("ALL_PROXY", "")
	t.Setenv("all_proxy", "")
	type proxyRequest struct {
		dialed, destination, authorization string
		err                                error
	}
	requests := make(chan proxyRequest, 1)
	current := "http://fixture:password@first.test:8080"
	transport := NewProxyTransport(func(context.Context) (string, error) { return current, nil })
	transport.base = &http.Transport{DisableKeepAlives: true, DialContext: func(_ context.Context, _, addr string) (net.Conn, error) {
		client, proxy := net.Pipe()
		go func() {
			defer proxy.Close()
			req, err := http.ReadRequest(bufio.NewReader(proxy))
			if err != nil {
				requests <- proxyRequest{err: err}
				return
			}
			requests <- proxyRequest{dialed: addr, destination: req.RequestURI, authorization: req.Header.Get("Proxy-Authorization")}
			_, _ = io.WriteString(proxy, "HTTP/1.1 204 No Content\r\nConnection: close\r\n\r\n")
		}()
		return client, nil
	}}
	t.Cleanup(transport.CloseIdleConnections)
	check := func(want proxyRequest) {
		t.Helper()
		request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://origin.test/file", nil)
		if err != nil {
			t.Fatal(err)
		}
		res, err := transport.RoundTrip(request)
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		if observed := <-requests; observed != want || res.StatusCode != http.StatusNoContent {
			t.Fatalf("proxy request = %+v, status = %d", observed, res.StatusCode)
		}
	}
	check(proxyRequest{"first.test:8080", "http://origin.test/file", "Basic Zml4dHVyZTpwYXNzd29yZA==", nil})
	current = "http://second.test:3128"
	check(proxyRequest{"second.test:3128", "http://origin.test/file", "", nil})
	current = ""
	check(proxyRequest{"origin.test:80", "/file", "", nil})
}

func TestProxyURLValidationDoesNotEchoCredentials(t *testing.T) {
	for _, raw := range []string{
		"http://", "ftp://localhost:80", "http://user:sensitive@fixture.test:0",
		"http://fixture.test:65536", "https://fixture.test?token=sensitive", "http://fixture.test/foo",
	} {
		if _, err := ParseProxy(raw); err == nil || strings.Contains(err.Error(), "sensitive") {
			t.Fatalf("unexpected proxy validation result: %v", err)
		}
	}
	for _, raw := range []string{"", "https://proxy.test", " http://[::1]:3128 ", "socks5h://proxy.test:1080", "socks5://user:p%40ss@localhost:1080"} {
		if _, err := ParseProxy(raw); err != nil {
			t.Fatalf("valid proxy address rejected: %v", err)
		}
	}
}
