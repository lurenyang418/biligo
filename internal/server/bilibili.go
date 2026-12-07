package server

import (
	"errors"
	"net/http"
	"strconv"

	"biligo/internal/bilibili"
	"biligo/internal/database"

	"github.com/gin-gonic/gin"
)

func (s *Server) updateBiliCredential(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 32<<10)
	var credential bilibili.Credential
	if err := c.ShouldBindJSON(&credential); err != nil {
		biliError(c, http.StatusBadRequest, "B 站凭证格式不正确")
		return
	}
	if err := credential.Normalize(); err != nil {
		biliError(c, http.StatusBadRequest, err.Error())
		return
	}
	s.saveBiliCredential(c, &credential, "B站凭证更新成功")
}

func (s *Server) clearBiliCredential(c *gin.Context) {
	s.saveBiliCredential(c, nil, "凭证已清除")
}

func (s *Server) saveBiliCredential(c *gin.Context, cred *bilibili.Credential, message string) {
	s.qr.Lock()
	err := s.db.SaveCredential(c.Request.Context(), cred)
	if err == nil {
		clear(s.qr.sessions)
	}
	s.qr.Unlock()
	switch {
	case errors.Is(err, database.ErrCredentialReadOnly):
		biliError(c, http.StatusServiceUnavailable, err.Error())
	case err != nil:
		biliError(c, http.StatusInternalServerError, "无法保存 B 站凭证")
	default:
		biliOK(c, gin.H{"success": true, "message": message})
	}
}

func (s *Server) biliCredential(c *gin.Context) (bilibili.Credential, bool) {
	cred, err := s.db.Credential(c.Request.Context())
	if err != nil {
		biliError(c, http.StatusServiceUnavailable, "无法读取 B 站凭证")
		return cred, false
	}
	return cred, true
}

func (s *Server) biliCurrentUser(c *gin.Context) {
	cred, ok := s.biliCredential(c)
	if !ok {
		return
	}
	user, err := s.bili.CurrentUser(c.Request.Context(), cred)
	if err != nil {
		respondBiliError(c, err)
		return
	}
	biliOK(c, gin.H{"user_id": strconv.FormatInt(user.ID, 10), "username": user.Name, "avatar_url": user.Avatar})
}

func (s *Server) biliFavoriteFolders(c *gin.Context) {
	var uid int64
	if raw := c.Param("param"); raw != "" {
		var err error
		uid, err = strconv.ParseInt(raw, 10, 64)
		if err != nil || uid <= 0 {
			biliError(c, http.StatusBadRequest, "无效的 B 站用户 ID")
			return
		}
	}
	cred, ok := s.biliCredential(c)
	if !ok {
		return
	}
	folders, err := s.bili.FavoriteFolders(c.Request.Context(), cred, uid)
	if err != nil {
		respondBiliError(c, err)
		return
	}
	type favorite struct {
		ID         string `json:"id"`
		FID        string `json:"fid"`
		Title      string `json:"title"`
		MediaCount int32  `json:"media_count"`
	}
	result := make([]favorite, 0, len(folders))
	for _, folder := range folders {
		result = append(result, favorite{strconv.FormatInt(folder.ID, 10), strconv.FormatInt(folder.FID, 10), folder.Title, folder.MediaCount})
	}
	biliOK(c, result)
}

func (s *Server) validateBiliFavorite(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("param"), 10, 64)
	if err != nil || id <= 0 {
		biliOK(c, gin.H{"valid": false, "fid": 0, "title": "", "message": "无效的收藏夹 ID"})
		return
	}
	cred, ok := s.biliCredential(c)
	if !ok {
		return
	}
	folder, err := s.bili.Favorite(c.Request.Context(), cred, id)
	if err != nil {
		biliOK(c, gin.H{"valid": false, "fid": id, "title": "", "message": "收藏夹验证失败：" + err.Error()})
		return
	}
	biliOK(c, gin.H{"valid": true, "fid": folder.ID, "title": folder.Title, "message": "收藏夹验证成功"})
}

func respondBiliError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, bilibili.ErrCredential), errors.Is(err, bilibili.ErrInvalidID):
		biliError(c, http.StatusBadRequest, err.Error())
	case errors.Is(err, bilibili.ErrRestricted):
		biliError(c, http.StatusTooManyRequests, err.Error())
	default:
		biliError(c, http.StatusBadGateway, "B 站接口请求失败："+err.Error())
	}
}

func biliError(c *gin.Context, code int, message string) {
	c.Header("Cache-Control", "no-store")
	c.JSON(code, APIResponse{StatusCode: code, Data: message})
}

func biliOK(c *gin.Context, data any) {
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, APIResponse{StatusCode: http.StatusOK, Data: data})
}

func (s *Server) biliUserCollections(c *gin.Context) {
	mid, err := strconv.ParseInt(c.Param("param"), 10, 64)
	if err != nil || mid <= 0 {
		biliError(c, http.StatusBadRequest, "无效的 UP 主 ID")
		return
	}
	size := 20
	if raw := c.Query("page_size"); raw != "" {
		if requested, err := strconv.Atoi(raw); err == nil && requested > 0 {
			size = requested
		}
	}
	cred, ok := s.biliCredential(c)
	if !ok {
		return
	}
	items, total, err := s.bili.UserCollections(c.Request.Context(), cred, mid, size)
	if err != nil {
		respondBiliError(c, err)
		return
	}
	biliOK(c, gin.H{"success": true, "collections": items, "total": total, "page": 1, "page_size": len(items)})
}

func (s *Server) biliSubscribedCollections(c *gin.Context) {
	cred, ok := s.biliCredential(c)
	if !ok {
		return
	}
	items, err := s.bili.SubscribedCollections(c.Request.Context(), cred)
	if err != nil {
		respondBiliError(c, err)
		return
	}
	biliOK(c, items)
}

func (s *Server) biliFollowings(c *gin.Context) {
	cred, ok := s.biliCredential(c)
	if !ok {
		return
	}
	items, err := s.bili.Followings(c.Request.Context(), cred)
	if err != nil {
		respondBiliError(c, err)
		return
	}
	biliOK(c, items)
}
