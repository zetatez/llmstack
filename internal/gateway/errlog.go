package gateway

import (
	"bytes"
	"fmt"
	"net/http"
	"strings"

	"llmstack/internal/app"
	"llmstack/internal/logbus"
	"llmstack/internal/models"
	"llmstack/internal/router"
	"llmstack/internal/store"
)

// isBinaryBody 判断响应体是否为不可读的二进制（避免把音频等写入日志）。
func isBinaryBody(body []byte) bool {
	if len(body) == 0 {
		return false
	}
	limit := len(body)
	if limit > 512 {
		limit = 512
	}
	if bytes.IndexByte(body[:limit], 0) >= 0 {
		return true
	}
	for _, b := range body[:limit] {
		if b < 0x09 || (b > 0x0d && b < 0x20) {
			return true
		}
	}
	return false
}

func bodyText(body []byte, contentType string) string {
	if len(body) == 0 {
		return ""
	}
	ct := strings.ToLower(contentType)
	if strings.HasPrefix(ct, "audio/") || strings.HasPrefix(ct, "image/") || strings.HasPrefix(ct, "video/") {
		return fmt.Sprintf("<binary response omitted: %s, %d bytes>", contentType, len(body))
	}
	if isBinaryBody(body) {
		return fmt.Sprintf("<binary response omitted: %d bytes>", len(body))
	}
	return string(body)
}

// setErrorDetail 为失败日志填充 HTTP 状态码与脱敏截断后的完整错误详情。
func setErrorDetail(logEntry *models.RequestLog, status int, detail string) {
	logEntry.Status = "error"
	logEntry.UpstreamStatus = status
	logEntry.ErrorDetail = store.SanitizeErrorDetail(strings.TrimSpace(detail))
}

// setPassthroughError 记录上游非 2xx 透传错误的完整响应体与状态码。
func setPassthroughError(logEntry *models.RequestLog, status int, contentType string, body []byte) {
	logEntry.Status = "error"
	logEntry.UpstreamStatus = status
	logEntry.ErrorCode = http.StatusText(status)
	if logEntry.ErrorCode == "" {
		logEntry.ErrorCode = fmt.Sprintf("http_%d", status)
	}
	setErrorDetail(logEntry, status, bodyText(body, contentType))
}

// setRouteError 记录路由/网络/内部分析失败：优先取 router.RouteError 的完整上游响应体，
// 否则回退到 err.Error()。
func setRouteError(logEntry *models.RequestLog, err error, status int) {
	if err == nil {
		return
	}
	logEntry.Status = "error"
	logEntry.ErrorCode = oneLine(err.Error(), 200)
	if re := router.AsRouteError(err); re != nil {
		if re.UpstreamStatus > 0 {
			logEntry.UpstreamStatus = re.UpstreamStatus
		} else {
			logEntry.UpstreamStatus = status
		}
		detail := re.Body
		if detail == "" {
			detail = re.Summary
		}
		if re.Channel != "" || re.UpstreamModel != "" {
			detail = fmt.Sprintf("channel=%s upstream_model=%s\n%s", re.Channel, re.UpstreamModel, detail)
		}
		setErrorDetail(logEntry, logEntry.UpstreamStatus, detail)
		return
	}
	logEntry.UpstreamStatus = status
	setErrorDetail(logEntry, status, err.Error())
}

// setRequestError 记录请求校验/解析阶段的失败（无上游调用）。
func setRequestError(logEntry *models.RequestLog, detail string) {
	if logEntry.ErrorCode == "" {
		logEntry.ErrorCode = oneLine(detail, 200)
	}
	setErrorDetail(logEntry, logEntry.UpstreamStatus, detail)
}

// logFailure 把请求校验/读取阶段的失败日志写入总线（无上游调用）。
func logFailure(a *app.App, bus *logbus.Bus, logEntry *models.RequestLog, status int, detail string) {
	setRequestError(logEntry, detail)
	setErrorDetail(logEntry, status, detail)
	if bus != nil {
		bus.Write(logEntry)
	}
}
