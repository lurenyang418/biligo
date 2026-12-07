package server

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

// Exercise serialized HTTP responses against the documented schema rather than
// comparing two schema builders. Keep this validator limited to the vocabulary
// used by these contracts; it is not a general OpenAPI validator.
func assertDocumentedResponse(t *testing.T, s *Server, method, path string, rec *httptest.ResponseRecorder) {
	t.Helper()
	raw, err := json.Marshal(s.openAPIDocument())
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	operation := doc["paths"].(map[string]any)[path].(map[string]any)[strings.ToLower(method)].(map[string]any)
	response, ok := operation["responses"].(map[string]any)[fmt.Sprint(rec.Code)].(map[string]any)
	if !ok {
		t.Fatalf("undocumented HTTP %d for %s %s", rec.Code, method, path)
	}
	schema := response["content"].(map[string]any)["application/json"].(map[string]any)["schema"].(map[string]any)
	var value any
	if err := json.Unmarshal(rec.Body.Bytes(), &value); err != nil {
		t.Fatal(err)
	}
	schemas := doc["components"].(map[string]any)["schemas"].(map[string]any)
	var check func(map[string]any, any, string)
	check = func(schema map[string]any, value any, location string) {
		t.Helper()
		if ref, ok := schema["$ref"].(string); ok {
			check(schemas[strings.TrimPrefix(ref, "#/components/schemas/")].(map[string]any), value, location)
			return
		}
		if value == nil && (schema["nullable"] == true || schema["type"] == nil) {
			return
		}
		if allowed, ok := schema["enum"].([]any); ok {
			found := false
			for _, candidate := range allowed {
				found = found || reflect.DeepEqual(value, candidate)
			}
			if !found {
				t.Fatalf("%s: value %v outside enum %v", location, value, allowed)
			}
		}
		switch schema["type"] {
		case "object":
			fields, ok := value.(map[string]any)
			if !ok {
				t.Fatalf("%s: expected object, got %T", location, value)
			}
			for _, required := range schema["required"].([]any) {
				if _, ok := fields[required.(string)]; !ok {
					t.Fatalf("%s: missing %s", location, required)
				}
			}
			properties := schema["properties"].(map[string]any)
			for name, item := range fields {
				if child, ok := properties[name].(map[string]any); ok {
					check(child, item, location+"."+name)
				}
			}
		case "array":
			items, ok := value.([]any)
			if !ok {
				t.Fatalf("%s: expected array, got %T", location, value)
			}
			for i, item := range items {
				check(schema["items"].(map[string]any), item, fmt.Sprintf("%s[%d]", location, i))
			}
		case "string":
			if _, ok := value.(string); !ok {
				t.Fatalf("%s: expected string, got %T", location, value)
			}
		case "boolean":
			if _, ok := value.(bool); !ok {
				t.Fatalf("%s: expected boolean, got %T", location, value)
			}
		case "integer":
			if n, ok := value.(float64); !ok || n != float64(int64(n)) {
				t.Fatalf("%s: expected integer, got %v", location, value)
			}
		}
	}
	check(schema, value, method+" "+path)
}

func TestAccountAndSettingHTTPContracts(t *testing.T) {
	s, _ := newTestServer(t, "contract-token")
	for _, tc := range []struct {
		method, path, template, body string
		status                       int
	}{
		{"GET", "/api/setup/check", "/api/setup/check", "", 200},
		{"POST", "/api/setup/auth-token", "/api/setup/auth-token", `{"auth_token":""}`, 400},
		{"PUT", "/api/credential", "/api/credential", `{}`, 400},
		{"PUT", "/api/credential", "/api/credential", `{"sessdata":"fixture","bili_jct":"fixture","buvid3":"fixture","dedeuserid":"42"}`, 200},
		{"POST", "/api/auth/clear-credential", "/api/auth/clear-credential", "", 200},
		{"GET", "/api/auth/qr/poll", "/api/auth/qr/poll", "", 200},
		{"PUT", "/api/config/item/interval", "/api/config/item/{key}", `{"value":60}`, 200},
		{"GET", "/api/config/item/interval", "/api/config/item/{key}", "", 200},
		{"GET", "/api/config/item/credential", "/api/config/item/{key}", "", 501},
		{"POST", "/api/config/batch", "/api/config/batch", `{"items":{"interval":90}}`, 200},
		{"POST", "/api/config/batch", "/api/config/batch", `{"items":{}}`, 400},
		{"GET", "/api/config/history?key=auth_token", "/api/config/history", "", 200},
		{"GET", "/api/config/history?limit=0", "/api/config/history", "", 200},
		{"GET", "/api/config/history?limit=-1", "/api/config/history", "", 400},
	} {
		req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		req.Header.Set("Authorization", "contract-token")
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		if rec.Code != tc.status {
			t.Fatalf("%s %s = %d %s", tc.method, tc.path, rec.Code, rec.Body)
		}
		assertDocumentedResponse(t, s, tc.method, tc.template, rec)
	}
	// Unauthorized envelopes carry JSON null, not an error string.
	req := httptest.NewRequest("GET", "/api/auth/current-user", nil)
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	assertDocumentedResponse(t, s, "GET", "/api/auth/current-user", rec)
}
