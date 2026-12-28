package store

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

// MaxErrorDetailBytes 是单条请求日志完整错误详情的存储上限。
const MaxErrorDetailBytes = 64 << 10 // 64KB

const redactedMarker = "[REDACTED]"

var (
	// 认证方案要求前面不是单词字符/连字符（避免把 "detail-token xxx" 这类正文误当凭据）。
	reBearer = regexp.MustCompile(`(?i)(^|[^A-Za-z0-9_-])(Bearer|Token|Basic)[ \t]+([A-Za-z0-9._~+/\-=]{4,})`)
	reSkKey  = regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{4,}\b`)
	reEKKey  = regexp.MustCompile(`\bek_[A-Za-z0-9_-]{4,}\b`)
	// 认证头整段遮蔽（含可选认证方案与后续 Token），避免只遮掉 scheme 留下凭据。
	reAuthHeader = regexp.MustCompile(`(?i)\b(authorization|proxy-authorization)\s*[:=]\s*(?:bearer|token|basic)?\s*["']?[^\s"',;}\r\n]+`)
	// Cookie 头可能包含多组键值，整行遮蔽到换行或引号结束。
	reCookieHeader = regexp.MustCompile(`(?i)\b(cookie|set-cookie)\s*[:=]\s*[^\r\n"']+`)
	reJSONSecret   = regexp.MustCompile(`(?i)"(api[_-]?key|access[_-]?token|refresh[_-]?token|id[_-]?token|token|secret|password|cookie|set-cookie|authorization|x-api-key)"\s*:\s*"[^"]*"`)
	reHeaderValue  = regexp.MustCompile(`(?i)\b(x-api-key|api[_-]?key|access[_-]?token|refresh[_-]?token|id[_-]?token|token|secret|password)\b\s*[:=]\s*["']?[^"',;\s}]+["']?`)
	reQuerySecret  = regexp.MustCompile(`(?i)([?&](?:api_key|token|access_token|key|secret)=)[^&\s"']+`)
	// URL 内嵌 userinfo（如 https://user:pass@host）整段遮蔽。
	reURLUserinfo = regexp.MustCompile(`(?i)\b([a-z][a-z0-9+.-]*://)[^/@\s]+@`)
)

// SanitizeErrorDetail 对完整错误详情做脱敏与长度限制：
//  1. 遮蔽 API key / Bearer token / Cookie / 密码等敏感值；
//  2. 超过 MaxErrorDetailBytes 时保留前部并追加截断标记（总长度仍在上限内）。
func SanitizeErrorDetail(s string) string {
	if s == "" {
		return ""
	}
	s = strings.ToValidUTF8(s, "\uFFFD")
	s = reJSONSecret.ReplaceAllStringFunc(s, func(m string) string {
		idx := strings.IndexByte(m, ':')
		if idx < 0 {
			return redactedMarker
		}
		return m[:idx] + `:"` + redactedMarker + `"`
	})
	s = reAuthHeader.ReplaceAllStringFunc(s, func(m string) string {
		sep := strings.IndexAny(m, ":=")
		if sep < 0 {
			return redactedMarker
		}
		return m[:sep+1] + " " + redactedMarker
	})
	s = reCookieHeader.ReplaceAllStringFunc(s, func(m string) string {
		sep := strings.IndexAny(m, ":=")
		if sep < 0 {
			return redactedMarker
		}
		return m[:sep+1] + " " + redactedMarker
	})
	s = reHeaderValue.ReplaceAllStringFunc(s, func(m string) string {
		sep := strings.IndexAny(m, ":=")
		if sep < 0 {
			return redactedMarker
		}
		return m[:sep+1] + " " + redactedMarker
	})
	s = reBearer.ReplaceAllStringFunc(s, func(m string) string {
		idx := reBearer.FindStringSubmatchIndex(m)
		if idx == nil {
			return m
		}
		prefix := m[idx[2]:idx[3]]
		scheme := m[idx[4]:idx[5]]
		return prefix + scheme + " " + redactedMarker
	})
	s = reSkKey.ReplaceAllString(s, redactedMarker)
	s = reEKKey.ReplaceAllString(s, redactedMarker)
	s = reQuerySecret.ReplaceAllString(s, "${1}"+redactedMarker)
	s = reURLUserinfo.ReplaceAllString(s, "${1}"+redactedMarker+"@")
	if len(s) <= MaxErrorDetailBytes {
		return s
	}
	note := fmt.Sprintf("\n... [truncated: original %d bytes, limit %d bytes]", len(s), MaxErrorDetailBytes)
	keep := MaxErrorDetailBytes - len(note)
	if keep < 0 {
		keep = 0
	}
	prefix := s[:keep]
	for len(prefix) > 0 && !utf8.ValidString(prefix) {
		prefix = prefix[:len(prefix)-1]
	}
	return prefix + note
}
