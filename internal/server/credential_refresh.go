package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"biligo/internal/account"
	"biligo/internal/bilibili"
	"biligo/internal/database"
	"github.com/gin-gonic/gin"
)

type credentialFieldStatus struct {
	Present  bool `json:"has_credential"`
	Session  int  `json:"sessdata_len"`
	CSRF     int  `json:"bili_jct_len"`
	Device   int  `json:"buvid3_len"`
	UserID   int  `json:"dedeuserid_len"`
	Token    int  `json:"ac_time_value_len"`
	Device4  bool `json:"has_buvid4"`
	Checksum bool `json:"has_dedeuserid_ckmd5"`
}

type credentialRefreshResponse struct {
	Success     bool                  `json:"success"`
	Message     string                `json:"message"`
	Stage       string                `json:"stage"`
	ErrorType   *string               `json:"error_type"`
	ShouldRetry bool                  `json:"should_retry"`
	Diagnosis   string                `json:"diagnosis"`
	Details     *string               `json:"details"`
	Fields      credentialFieldStatus `json:"credential_fields"`
}

func (s *Server) testCredentialRefresh(c *gin.Context) {
	body, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, 4<<10))
	var request struct {
		Force bool `json:"force"`
	}
	if err != nil || len(body) > 0 && json.Unmarshal(body, &request) != nil {
		biliError(c, http.StatusBadRequest, "凭证刷新请求格式无效")
		return
	}
	result, refreshErr := account.Refresh(c.Request.Context(), s.db, s.bili, request.Force)
	credential := result.Credential
	response := credentialRefreshResponse{Fields: credentialFieldStatus{
		Present: result.Present, Session: len(credential.Sessdata), CSRF: len(credential.BiliJCT),
		Device: len(credential.Buvid3), UserID: len(credential.DedeUserID), Token: len(credential.ACTimeValue),
		Device4:  credential.Buvid4 != nil && *credential.Buvid4 != "",
		Checksum: credential.DedeUserIDChecksum != nil && *credential.DedeUserIDChecksum != "",
	}}
	if refreshErr != nil {
		refreshDiagnostic(&response, refreshErr)
	} else if !result.Rotated {
		response.Success, response.Stage = true, "precheck_not_needed"
		response.Message = "B 站返回当前凭据不需要刷新"
		response.Diagnosis = "刷新状态检查通过。"
	} else {
		response.Success, response.Stage = true, "completed"
		response.Message = "B 站凭据已刷新并保存"
		response.Diagnosis = "B 站已确认新凭据。"
		if request.Force {
			response.Stage = "force_completed"
		}
	}
	biliOK(c, response)
}

func refreshDiagnostic(response *credentialRefreshResponse, err error) {
	response.Stage = "unknown"
	var stage *bilibili.RefreshError
	if errors.As(err, &stage) {
		response.Stage = stage.Stage
	}
	classification := "Upstream"
	response.Message = "B 站凭据刷新未完成"
	response.Diagnosis = "请检查凭据和网络连接后重试。"
	switch {
	case response.Stage == "field_check":
		classification = "Configuration"
		response.Diagnosis = "刷新需要有效的 SESSDATA、bili_jct、buvid3、DedeUserID 和 ac_time_value，请检查配置或重新扫码登录。"
	case errors.Is(err, database.ErrCredentialRefreshBusy):
		classification, response.ShouldRetry = "Busy", true
		response.Diagnosis = "另一个请求正在刷新凭据，请稍后重试。"
	case errors.Is(err, database.ErrCredentialReadOnly):
		classification = "Configuration"
		response.Diagnosis = "当前数据库以只读方式打开。"
	case errors.Is(err, database.ErrCredentialChanged):
		classification, response.ShouldRetry = "Configuration", true
		response.Diagnosis = "本次检查期间凭据已变更，请重新检查。"
	case response.Stage == "storage":
		classification, response.ShouldRetry = "Storage", true
		response.Diagnosis = "无法写入或读取刷新状态，请检查数据库后重试。"
	case response.Stage == "confirm_refresh":
		response.ShouldRetry = true
		response.Diagnosis = "新凭据已保存，再次测试会继续确认。"
	case errors.Is(err, bilibili.ErrCredential):
		classification = "Authentication"
		response.Diagnosis = "请重新扫码登录或更新整套凭据。"
	case errors.Is(err, bilibili.ErrRestricted):
		classification, response.ShouldRetry = "Restricted", true
		response.Diagnosis = "B 站暂时限制此操作，请稍后重试。"
	case errors.Is(err, bilibili.ErrUpstream), errors.Is(err, context.DeadlineExceeded):
		response.ShouldRetry = true
	}
	var apiErr *bilibili.APIError
	if errors.As(err, &apiErr) {
		detail := apiErr.Error()
		response.Details = &detail
	}
	response.ErrorType = &classification
}
