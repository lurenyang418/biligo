package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"biligo/internal/database"
)

func TestAPIDocumentUsesLiveRoutesAndRequiresToken(t *testing.T) {
	s, _ := newTestServer(t, "fixture-doc-token")
	request := func(token string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/api-docs/openapi.json", nil)
		req.Header.Set("Authorization", token)
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		return rec
	}
	for _, token := range []string{"", "wrong"} {
		if rec := request(token); rec.Code != http.StatusUnauthorized {
			t.Fatalf("document authentication = %d", rec.Code)
		}
	}
	rec := request("fixture-doc-token")
	if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("document response = %d %s", rec.Code, rec.Body)
	}
	var doc struct {
		OpenAPI string `json:"openapi"`
		Paths   map[string]map[string]struct {
			Parameters []struct {
				Name     string `json:"name"`
				In       string `json:"in"`
				Required bool   `json:"required"`
			} `json:"parameters"`
			Responses map[string]json.RawMessage `json:"responses"`
		} `json:"paths"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	if doc.OpenAPI != "3.0.3" {
		t.Fatal(doc.OpenAPI)
	}
	operation := doc.Paths["/api/video-sources/{source_type}/{id}/reset-path"]["post"]
	if len(operation.Parameters) != 2 || operation.Parameters[0].Name != "source_type" || operation.Parameters[1].Name != "id" {
		t.Fatalf("parameter names = %+v", operation.Parameters)
	}
	if _, exists := doc.Paths["/api/test/risk-control"]; exists {
		t.Fatal("removed legacy route should not be documented")
	}
	if len(doc.Paths["/api/ws"]["get"].Responses["101"]) == 0 {
		t.Fatal("WebSocket upgrade is missing")
	}
	count := 0
	for _, methods := range doc.Paths {
		count += len(methods)
	}
	registered := 0
	for _, route := range s.router.Routes() {
		if len(route.Path) >= 5 && route.Path[:5] == "/api/" {
			registered++
		}
	}
	if count != registered {
		t.Fatalf("documented operations=%d registered=%d", count, registered)
	}
}

func TestDownloadSchemaMatchesSerializedProgress(t *testing.T) {
	s, _ := newTestServer(t, "fixture-token")
	raw, err := json.Marshal(s.openAPIDocument())
	if err != nil {
		t.Fatal(err)
	}
	var document struct {
		Components struct {
			Schemas map[string]struct {
				Required   []string `json:"required"`
				Properties map[string]struct {
					Type     string `json:"type"`
					Nullable bool   `json:"nullable"`
				} `json:"properties"`
			} `json:"schemas"`
		} `json:"components"`
	}
	if err := json.Unmarshal(raw, &document); err != nil {
		t.Fatal(err)
	}
	schema := document.Components.Schemas["ActiveDownload"]
	actual, err := json.Marshal(database.ActiveDownload{})
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(actual, &fields); err != nil {
		t.Fatal(err)
	}
	if len(fields) != len(schema.Required) || len(fields) != len(schema.Properties) {
		t.Fatalf("documented fields=%d/%d serialized fields=%d", len(schema.Required), len(schema.Properties), len(fields))
	}
	for _, name := range schema.Required {
		if _, exists := fields[name]; !exists {
			t.Fatalf("required field %s absent from serialized progress", name)
		}
	}
	if !schema.Properties["eta_seconds"].Nullable || string(fields["eta_seconds"]) != "null" {
		t.Fatal("ETA must allow null")
	}
}

func TestCatalogResponseSchemas(t *testing.T) {
	s, _ := newTestServer(t, "fixture-token")
	raw, err := json.Marshal(s.openAPIDocument())
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Components struct {
			Schemas map[string]map[string]any `json:"schemas"`
		} `json:"components"`
		Paths map[string]map[string]map[string]any `json:"paths"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	detail := doc.Components.Schemas["VideoDetail"]
	properties := detail["properties"].(map[string]any)
	if properties["source"].(map[string]any)["nullable"] != true {
		t.Fatal("source must allow null")
	}
	video := properties["video"].(map[string]any)["properties"].(map[string]any)
	if _, exists := video["BangumiSeason"]; exists {
		t.Fatal("internal title lookup field exposed")
	}
	status := video["download_status"].(map[string]any)
	if status["minItems"] != float64(5) || status["maxItems"] != float64(5) {
		t.Fatal("status slots must have five entries")
	}
	for _, path := range []string{"/api/videos", "/api/videos/{id}", "/api/video-sources", "/api/dashboard", "/api/queue-status", "/api/ingest/latest", "/api/ingest/recent"} {
		responses := doc.Paths[path]["get"]["responses"].(map[string]any)
		if _, ok := responses["200"]; !ok {
			t.Fatalf("missing response contract for %s", path)
		}
	}
	for name, fixture := range map[string]any{"VideoList": database.VideoList{}, "VideoDetail": database.VideoDetail{}, "VideoSources": database.VideoSources{}, "Dashboard": database.Dashboard{}, "QueueSnapshot": queueSnapshot{}} {
		value, err := json.Marshal(fixture)
		if err != nil {
			t.Fatal(err)
		}
		var fields map[string]any
		if err := json.Unmarshal(value, &fields); err != nil {
			t.Fatal(err)
		}
		documented := doc.Components.Schemas[name]["properties"].(map[string]any)
		if len(documented) != len(fields) {
			t.Fatalf("%s fields differ: schema=%d JSON=%d", name, len(documented), len(fields))
		}
		for field := range fields {
			if _, ok := documented[field]; !ok {
				t.Fatalf("%s.%s undocumented", name, field)
			}
		}
	}
}
