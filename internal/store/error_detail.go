package store

import (
	"database/sql"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

// MaxErrorDetailBytes 是单条请求日志完整错误详情的存储上限。
const MaxErrorDetailBytes = 64 << 10 // 64KB

// MinErrorDetailBytes 是可配置上限的最小值，确保截断标记本身仍可完整写入。
const MinErrorDetailBytes = 256

// 错误详情体积/保留策略相关的 settings 键与默认值。
const (
	SettingErrorDetailMaxBytes   = "log_error_detail_max_bytes"
	SettingErrorDetailRetainDays = "log_error_detail_retain_days"
	DefaultErrorDetailRetainDays = 7
)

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

// ClampErrorDetailBytes 将配置的上限限制在允许范围内；空/非法值回退默认上限。
func ClampErrorDetailBytes(limit int) int {
	if limit <= 0 {
		return MaxErrorDetailBytes
	}
	if limit < MinErrorDetailBytes {
		return MinErrorDetailBytes
	}
	if limit > MaxErrorDetailBytes {
		return MaxErrorDetailBytes
	}
	return limit
}

// ConfiguredErrorDetailMaxBytes 从 settings 表读取 error_detail 存储上限；
// 未配置或非法时回退默认 64KB。上限不会超过进程内预脱敏使用的 MaxErrorDetailBytes。
func ConfiguredErrorDetailMaxBytes(db *sql.DB) int {
	if db == nil {
		return MaxErrorDetailBytes
	}
	var v string
	if err := db.QueryRow(`SELECT value FROM settings WHERE key = ?`, SettingErrorDetailMaxBytes).Scan(&v); err != nil {
		return MaxErrorDetailBytes
	}
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil {
		return MaxErrorDetailBytes
	}
	return ClampErrorDetailBytes(n)
}

// ConfiguredErrorDetailRetainDays 从 settings 表读取老旧 error_detail 的保留天数；
// 未配置或非法值回退 7 天；0 表示禁用详情裁剪。
func ConfiguredErrorDetailRetainDays(db *sql.DB) int {
	if db == nil {
		return DefaultErrorDetailRetainDays
	}
	var v string
	if err := db.QueryRow(`SELECT value FROM settings WHERE key = ?`, SettingErrorDetailRetainDays).Scan(&v); err != nil {
		return DefaultErrorDetailRetainDays
	}
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil {
		return DefaultErrorDetailRetainDays
	}
	if n < 0 {
		return DefaultErrorDetailRetainDays
	}
	return n
}

// SanitizeErrorDetail 对完整错误详情做脱敏与长度限制：
//  1. 遮蔽 API key / Bearer token / Cookie / 密码等敏感值；
//  2. 超过 MaxErrorDetailBytes 时保留前部并追加截断标记（总长度仍在上限内）。
func SanitizeErrorDetail(s string) string {
	return SanitizeErrorDetailWithLimit(s, MaxErrorDetailBytes)
}

// SanitizeErrorDetailWithLimit 与 SanitizeErrorDetail 相同，但使用调用方给定的字节上限。
func SanitizeErrorDetailWithLimit(s string, limit int) string {
	if s == "" {
		return ""
	}
	limit = ClampErrorDetailBytes(limit)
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
	if len(s) <= limit {
		return s
	}
	note := fmt.Sprintf("\n... [truncated: original %d bytes, limit %d bytes]", len(s), limit)
	keep := limit - len(note)
	if keep < 0 {
		keep = 0
	}
	prefix := s[:keep]
	for len(prefix) > 0 && !utf8.ValidString(prefix) {
		prefix = prefix[:len(prefix)-1]
	}
	return prefix + note
}
