package server

import (
	"reflect"
	"strings"

	"biligo/internal/database"
	"github.com/gin-gonic/gin"
)

// readSchema describes the JSON-only DTOs used by catalog and dashboard reads.
// Keep custom marshalers and request validation in explicit endpoint contracts.
func readSchema(t reflect.Type) gin.H {
	if t.Kind() == reflect.Pointer {
		schema := readSchema(t.Elem())
		schema["nullable"] = true
		return schema
	}
	switch t.Kind() {
	case reflect.String:
		return gin.H{"type": "string"}
	case reflect.Bool:
		return gin.H{"type": "boolean"}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return gin.H{"type": "integer"}
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return gin.H{"type": "integer", "minimum": 0}
	case reflect.Slice, reflect.Array:
		schema := gin.H{"type": "array", "items": readSchema(t.Elem())}
		if t.Kind() == reflect.Slice {
			schema["nullable"] = true
		} else {
			schema["minItems"] = t.Len()
			schema["maxItems"] = t.Len()
		}
		return schema
	case reflect.Struct:
		properties := gin.H{}
		required := []string{}
		for i := 0; i < t.NumField(); i++ {
			field := t.Field(i)
			if !field.IsExported() {
				continue
			}
			tags := strings.Split(field.Tag.Get("json"), ",")
			name := tags[0]
			if name == "-" {
				continue
			}
			if name == "" {
				name = field.Name
			}
			properties[name] = readSchema(field.Type)
			if !strings.Contains(","+field.Tag.Get("json")+",", ",omitempty,") {
				required = append(required, name)
			}
		}
		return gin.H{"type": "object", "properties": properties, "required": required}
	default:
		panic("unsupported API read schema type: " + t.String())
	}
}

func addReadContracts(schemas gin.H, operations map[string]gin.H) {
	types := map[string]reflect.Type{
		"VideoList":     reflect.TypeFor[database.VideoList](),
		"VideoDetail":   reflect.TypeFor[database.VideoDetail](),
		"VideoSources":  reflect.TypeFor[database.VideoSources](),
		"Dashboard":     reflect.TypeFor[database.Dashboard](),
		"QueueSnapshot": reflect.TypeFor[queueSnapshot](),
		"IngestItems": reflect.TypeFor[struct {
			Items []database.IngestItem `json:"items"`
		}](),
	}
	for name, t := range types {
		schemas[name] = readSchema(t)
	}
	success := func(schema gin.H) gin.H {
		return gin.H{"description": "成功响应", "content": gin.H{"application/json": gin.H{"schema": gin.H{
			"type": "object", "required": []string{"status_code", "data"}, "properties": gin.H{
				"status_code": gin.H{"type": "integer", "enum": []int{200}}, "data": schema,
			},
		}}}}
	}
	errorResponse := gin.H{"description": "错误响应", "content": gin.H{"application/json": gin.H{"schema": gin.H{
		"type": "object", "required": []string{"status_code", "data"}, "properties": gin.H{
			"status_code": gin.H{"type": "integer"}, "data": gin.H{"type": "string", "nullable": true},
		},
	}}}}
	for _, endpoint := range []struct {
		path, name string
		errors     []string
	}{
		{"/api/videos", "VideoList", []string{"400", "401", "500", "503"}},
		{"/api/videos/{id}", "VideoDetail", []string{"400", "401", "404", "500", "503"}},
		{"/api/video-sources", "VideoSources", []string{"401", "500", "503"}},
		{"/api/dashboard", "Dashboard", []string{"401", "503"}},
		{"/api/queue-status", "QueueSnapshot", []string{"401", "500"}},
		{"/api/ingest/latest", "IngestItems", []string{"400", "401", "503"}},
		{"/api/ingest/recent", "IngestItems", []string{"400", "401", "503"}},
	} {
		responses := gin.H{"200": success(gin.H{"$ref": "#/components/schemas/" + endpoint.name})}
		for _, code := range endpoint.errors {
			responses[code] = errorResponse
		}
		operation := gin.H{"responses": responses}
		operations["GET "+endpoint.path] = operation
	}
	query := reflect.TypeFor[database.VideoListQuery]()
	parameters := []gin.H{}
	for i := 0; i < query.NumField(); i++ {
		field := query.Field(i)
		t := field.Type
		if t.Kind() == reflect.Pointer {
			t = t.Elem()
		}
		schema := readSchema(t)
		if field.Name == "PageSize" {
			schema["minimum"] = 1
		}
		parameters = append(parameters, gin.H{"name": field.Tag.Get("form"), "in": "query", "required": false, "schema": schema})
	}
	operations["GET /api/videos"]["parameters"] = parameters
	operations["GET /api/videos"]["description"] = "同时提供 page 和 page_size 才使用自定义分页，缺少任意一项时返回首页 10 条。排序和清晰度筛选沿用现有接口语义。"
	for _, path := range []string{"/api/ingest/latest", "/api/ingest/recent"} {
		operations["GET "+path]["parameters"] = []gin.H{{"name": "limit", "in": "query", "required": false, "schema": gin.H{"type": "integer", "minimum": 0}, "description": "默认 10，服务端将输入限制在 1 到 100 条之间"}}
	}
}
