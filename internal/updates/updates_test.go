package updates

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

type registryFixture func(*http.Request) (*http.Response, error)

func (f registryFixture) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func jsonResponse(body string) *http.Response {
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}
}

func TestImageUpdateSelectsRunningArchitectureAndCachesResult(t *testing.T) {
	amd := "sha256:" + strings.Repeat("a", 64)
	arm := "sha256:" + strings.Repeat("b", 64)
	config := "sha256:" + strings.Repeat("c", 64)
	base := "/v2/fixture/biligo"
	requests := 0
	checker := NewChecker("ghcr.io/fixture/biligo", "beta", "2026-12-04T10:00:00Z",
		registryFixture(func(req *http.Request) (*http.Response, error) {
			requests++
			if req.URL.Host != "ghcr.io" && req.URL.Host != "pkg-containers.githubusercontent.com" {
				t.Fatalf("unexpected registry host %s", req.URL.Host)
			}
			if req.URL.Host == "ghcr.io" && req.URL.Path != "/token" &&
				req.Header.Get("Authorization") != "Bearer fixture-token" {
				t.Fatal("GHCR request lost its scoped token")
			}
			switch req.URL.Path {
			case "/token":
				if req.URL.Query().Get("scope") != "repository:fixture/biligo:pull" ||
					req.URL.Query().Get("service") != "ghcr.io" {
					t.Fatal("incorrect registry token scope")
				}
				return jsonResponse(`{"token":"fixture-token"}`), nil
			case base + "/manifests/beta":
				return jsonResponse(fmt.Sprintf(`{"manifests":[
					{"digest":"%s","platform":{"os":"linux","architecture":"amd64"}},
					{"digest":"%s","platform":{"os":"linux","architecture":"arm64"}}]}`, amd, arm)), nil
			case base + "/manifests/" + arm:
				return jsonResponse(fmt.Sprintf(`{"config":{"digest":"%s"}}`, config)), nil
			case base + "/blobs/" + config:
				return &http.Response{
					StatusCode: http.StatusTemporaryRedirect,
					Header:     http.Header{"Location": {"https://pkg-containers.githubusercontent.com/config"}},
				}, nil
			case "/config":
				if req.Header.Get("Authorization") != "" {
					t.Fatal("registry bearer token was forwarded to the blob host")
				}
				return jsonResponse(`{"architecture":"arm64","os":"linux","created":"2026-12-04T10:09:00Z",
					"config":{"Labels":{"org.opencontainers.image.created":"2026-12-04T10:00:15Z"}}}`), nil
			default:
				t.Fatalf("unexpected registry path %s", req.URL.Path)
				return nil, nil
			}
		}))
	checker.arch = "arm64"
	first := checker.Status(t.Context())
	second := checker.Status(t.Context())
	if !first.Available || first.Tag != "beta" || first.Error != "" || first.CheckedAt == nil || first.Remote == nil ||
		first.Remote.Format(time.RFC3339) != "2026-12-04T10:00:15Z" || second.CheckedAt != first.CheckedAt || requests != 5 {
		t.Fatalf("unexpected metadata or cache: %+v %+v, requests=%d", first, second, requests)
	}
}

func TestImageUpdateRejectsMissingMetadataAndWrongPlatform(t *testing.T) {
	for _, checker := range []*Checker{
		NewChecker("", "", "", nil),
		NewChecker("https://fixture.test/biligo", "", "", nil),
		NewChecker("fixture/biligo", "unknown", "", nil),
		NewChecker("fixture/biligo", "stable", "invalid-time", nil),
	} {
		if status := checker.Status(t.Context()); status.Available || status.Error == "" || status.CheckedAt != nil {
			t.Fatalf("unexpected status for incomplete config: %+v", status)
		}
	}
	checker := NewChecker("fixture/biligo", "stable", "2026-12-04T10:00:00Z",
		registryFixture(func(req *http.Request) (*http.Response, error) {
			switch req.URL.Path {
			case "/token":
				return jsonResponse(`{"token":"fixture-token"}`), nil
			case "/v2/fixture/biligo/manifests/latest":
				return jsonResponse(`{"manifests":[{"platform":{"os":"linux","architecture":"arm64"}}]}`), nil
			default:
				t.Fatalf("unexpected registry call %s", req.URL.Path)
				return nil, nil
			}
		}))
	checker.arch = "amd64"
	if status := checker.Status(t.Context()); status.Available || status.Error == "" || status.CheckedAt == nil {
		t.Fatalf("unexpected status for wrong platform: %+v", status)
	}
}

func TestImageUpdatePrefersBuildLabelOverLaterImageExport(t *testing.T) {
	digest := "sha256:" + strings.Repeat("c", 64)
	checker := NewChecker("fixture/biligo", "stable", "2026-12-04T10:00:00Z",
		registryFixture(func(req *http.Request) (*http.Response, error) {
			switch req.URL.Path {
			case "/token":
				return jsonResponse(`{"token":"fixture-token"}`), nil
			case "/v2/fixture/biligo/manifests/latest":
				return jsonResponse(fmt.Sprintf(`{"config":{"digest":"%s"}}`, digest)), nil
			case "/v2/fixture/biligo/blobs/" + digest:
				return jsonResponse(`{"architecture":"amd64","os":"linux","created":"2026-12-04T11:00:00Z",
					"config":{"Labels":{"org.opencontainers.image.created":"2026-12-04T10:00:00Z"}}}`), nil
			default:
				t.Fatalf("unexpected registry request %s", req.URL.Path)
				return nil, nil
			}
		}))
	checker.arch = "amd64"
	if status := checker.Status(t.Context()); status.Available || status.Error != "" ||
		status.Local == nil || status.Remote == nil || !status.Remote.Equal(*status.Local) {
		t.Fatalf("identical build incorrectly considered an update: %+v", status)
	}
}
