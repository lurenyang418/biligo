package server

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

const qrLifetime = 3 * time.Minute

type qrSessions struct {
	sync.Mutex
	sessions map[string]qrSession
}
type qrSession struct {
	key               string
	owner             [32]byte
	expires, nextPoll time.Time
	inFlight          bool
	result            gin.H
}

func (q *qrSessions) add(key string, owner [32]byte, now time.Time) string {
	q.Lock()
	defer q.Unlock()
	if q.sessions == nil {
		q.sessions = make(map[string]qrSession)
	}
	for id, session := range q.sessions {
		if !now.Before(session.expires) {
			delete(q.sessions, id)
		}
	}
	if len(q.sessions) >= 64 {
		return ""
	}
	id := rand.Text()
	q.sessions[id] = qrSession{key: key, owner: owner, expires: now.Add(qrLifetime)}
	return id
}

func (s *Server) generateBiliQR(c *gin.Context) {
	if s.db.ReadOnly {
		biliError(c, http.StatusServiceUnavailable, "旧数据库以只读模式打开，无法保存扫码凭证")
		return
	}
	code, err := s.bili.GenerateQR(c.Request.Context())
	if err != nil {
		respondBiliError(c, err)
		return
	}
	id := s.qr.add(code.Key, sha256.Sum256([]byte(c.GetHeader("Authorization"))), time.Now())
	if id == "" {
		biliError(c, http.StatusTooManyRequests, "二维码会话已满，请稍后重试")
		return
	}
	biliOK(c, gin.H{"session_id": id, "qr_url": code.URL, "expires_in": int(qrLifetime / time.Second)})
}

func (s *Server) pollBiliQR(c *gin.Context) {
	id := c.Query("session_id")
	owner := sha256.Sum256([]byte(c.GetHeader("Authorization")))
	q := &s.qr
	q.Lock()
	entry, ok := q.sessions[id]
	now := time.Now()
	if !ok || entry.owner != owner || !now.Before(entry.expires) {
		q.Unlock()
		biliOK(c, qrStatus("expired", "二维码已过期", nil))
		return
	}
	if entry.result != nil {
		q.Unlock()
		biliOK(c, entry.result)
		return
	}
	if entry.inFlight || now.Before(entry.nextPoll) {
		q.Unlock()
		biliError(c, http.StatusTooManyRequests, "请稍后再查询二维码状态")
		return
	}
	entry.inFlight = true
	entry.nextPoll = now.Add(2 * time.Second)
	q.sessions[id] = entry
	q.Unlock()
	defer func() {
		q.Lock()
		defer q.Unlock()
		if value, ok := q.sessions[id]; ok {
			value.inFlight = false
			q.sessions[id] = value
		}
	}()

	status, cred, err := s.bili.PollQR(c.Request.Context(), entry.key)
	if err != nil {
		respondBiliError(c, err)
		return
	}
	switch status {
	case "confirmed":
		result := qrStatus("confirmed", "登录成功", gin.H{
			"user_id": cred.DedeUserID, "username": cred.DedeUserID, "avatar_url": "",
		})
		q.Lock()
		value, ok := q.sessions[id]
		if !ok || !time.Now().Before(value.expires) {
			q.Unlock()
			biliOK(c, qrStatus("expired", "二维码已过期", nil))
			return
		}
		if err := s.db.SaveCredential(c.Request.Context(), &cred); err != nil {
			q.Unlock()
			biliError(c, http.StatusInternalServerError, "无法保存 B 站凭证")
			return
		}
		clear(q.sessions)
		value.result = result
		value.key = ""
		q.sessions[id] = value
		q.Unlock()

		// The account lookup only enriches the display. A slow profile API
		// must not delay saving the credentials returned by confirmation.
		lookup, cancel := context.WithTimeout(c.Request.Context(), 3*time.Second)
		user, err := s.bili.CurrentUser(lookup, cred)
		cancel()
		q.Lock()
		if value, ok := q.sessions[id]; ok {
			if err == nil && strconv.FormatInt(user.ID, 10) == cred.DedeUserID {
				result = qrStatus("confirmed", "登录成功", gin.H{
					"user_id": cred.DedeUserID, "username": user.Name, "avatar_url": user.Avatar,
				})
				value.result = result
				q.sessions[id] = value
			}
		} else {
			result = qrStatus("expired", "二维码已过期", nil)
		}
		q.Unlock()
		biliOK(c, result)
	case "expired":
		q.Lock()
		delete(q.sessions, id)
		q.Unlock()
		biliOK(c, qrStatus(status, "二维码已过期", nil))
	case "scanned":
		biliOK(c, qrStatus(status, "已扫码，请在手机上确认", nil))
	default:
		biliOK(c, qrStatus("pending", "等待扫码", nil))
	}
}

func qrStatus(status, message string, user any) gin.H {
	return gin.H{"status": status, "message": message, "user_info": user}
}
