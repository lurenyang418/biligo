package server

import (
	"embed"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
)

//go:embed api_catalog.json api_contracts.json api_docs.html
var apiDocs embed.FS

// Set by release build Go linker flags.
var appVersion = "dev"

type catalogRoute struct {
	Method  string `json:"method"`
	Path    string `json:"path"`
	Handler string `json:"handler"`
}

func routeShape(path string) string {
	parts := strings.Split(path, "/")
	for i, part := range parts {
		if strings.HasPrefix(part, ":") || strings.HasPrefix(part, "{") {
			parts[i] = "{}"
		}
	}
	return strings.Join(parts, "/")
}

func (s *Server) openAPIDocument() gin.H {
	raw, err := apiDocs.ReadFile("api_catalog.json")
	if err != nil {
		panic(err)
	}
	var catalog []catalogRoute
	if err := json.Unmarshal(raw, &catalog); err != nil {
		panic(err)
	}
	raw, err = apiDocs.ReadFile("api_contracts.json")
	if err != nil {
		panic(err)
	}
	var contracts struct {
		Schemas    gin.H            `json:"schemas"`
		Operations map[string]gin.H `json:"operations"`
	}
	if err := json.Unmarshal(raw, &contracts); err != nil {
		panic(err)
	}
	addReadContracts(contracts.Schemas, contracts.Operations)
	audited := make(map[string]catalogRoute)
	for _, route := range catalog {
		audited[route.Method+" "+routeShape(route.Path)] = route
	}
	paths := gin.H{}
	for _, route := range s.router.Routes() {
		if !strings.HasPrefix(route.Path, "/api/") {
			continue
		}
		path := route.Path
		item, known := audited[route.Method+" "+routeShape(path)]
		if !known && route.Method == http.MethodHead {
			item, known = audited[http.MethodGet+" "+routeShape(path)]
		}
		if known {
			path = item.Path
		} else {
			parts := strings.Split(path, "/")
			param := 0
			for i, part := range parts {
				if strings.HasPrefix(part, ":") {
					param++
					parts[i] = "{id" + strconv.Itoa(param) + "}"
				}
			}
			path = strings.Join(parts, "/")
		}
		parameters := []gin.H{}
		concrete := path
		for _, part := range strings.Split(path, "/") {
			if strings.HasPrefix(part, "{") {
				key := strings.Trim(part, "{}")
				parameters = append(parameters, gin.H{"name": key, "in": "path", "required": true, "schema": gin.H{"type": "string"}})
				concrete = strings.ReplaceAll(concrete, part, "1")
			}
		}
		security := []gin.H{{"Token": []string{}}}
		if isPublicPath(concrete) {
			security = []gin.H{}
		}
		operation := gin.H{
			"summary":    route.Method + " " + path,
			"parameters": parameters, "security": security,
			"responses": gin.H{"default": gin.H{"description": "接口响应。"}},
		}
		if path == "/api/ws" {
			operation["description"] = "WebSocket 升级。浏览器使用 URL-safe Base64 Token 子协议，接收 tasks、sysInfo、downloads 事件。"
			operation["security"] = []gin.H{{"Token": []string{}}, {"WebSocketToken": []string{}}}
			operation["responses"] = gin.H{"101": gin.H{"description": "已升级 WebSocket 连接"}, "401": gin.H{"description": "缺少或无效 Token"}}
		}
		for field, value := range contracts.Operations[route.Method+" "+path] {
			operation[field] = value
		}
		methods, ok := paths[path].(gin.H)
		if !ok {
			methods = gin.H{}
			paths[path] = methods
		}
		methods[strings.ToLower(route.Method)] = operation
	}
	return gin.H{"openapi": "3.0.3", "info": gin.H{"title": "biligo API", "version": strings.TrimPrefix(strings.TrimSpace(appVersion), "v"),
		"description": "biligo 当前运行版本的 HTTP 与 WebSocket 接口目录。"},
		"paths": paths, "components": gin.H{"schemas": contracts.Schemas, "securitySchemes": gin.H{
			"Token":          gin.H{"type": "apiKey", "in": "header", "name": "Authorization"},
			"WebSocketToken": gin.H{"type": "apiKey", "in": "header", "name": "Sec-WebSocket-Protocol"},
		}}}
}

func (s *Server) apiDocument(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	token, err := s.expectedToken(c)
	if err != nil || !tokensEqual(c.GetHeader("Authorization"), token) {
		c.JSON(http.StatusUnauthorized, APIResponse{StatusCode: http.StatusUnauthorized})
		return
	}
	c.JSON(http.StatusOK, s.openAPIDocument())
}
func (s *Server) apiDocumentation(c *gin.Context) {
	body, err := apiDocs.ReadFile("api_docs.html")
	if err != nil {
		c.Status(http.StatusInternalServerError)
		return
	}
	c.Data(http.StatusOK, "text/html; charset=utf-8", body)
}
