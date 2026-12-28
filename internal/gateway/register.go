// Package gateway 实现 OpenAI 兼容的开放网关 /v1/*。
package gateway

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"

	"llmstack/internal/app"
	"llmstack/internal/logbus"
	"llmstack/internal/models"
	"llmstack/internal/router"
)

// Register 挂载网关路由，全部请求走用户令牌鉴权。
// 注意：gate 组路径由调用方传入（cfg.GatewayPrefix + "v1"）。
// rl 为按用户限流器（可为 nil/禁用）。
func Register(v1 *gin.RouterGroup, a *app.App, bus *logbus.Bus, pen *router.Penalizer, rl *RateLimiter) {
	v1.Use(gatewayAuth(a, rl, bus))
	v1.GET("/models", handleListModels(a, bus))
	v1.POST("/chat/completions", handleForward(a, bus, pen, "/v1/chat/completions"))
	// Anthropic Messages 入口：Claude 系列在 commandcode 等上游只接受 /messages 形态，
	// 请求/响应原样透传（路由层只重写 model），鉴权同时接受 Bearer 与 x-api-key。
	v1.POST("/messages", handleForward(a, bus, pen, "/v1/messages"))
	v1.POST("/completions", handleForward(a, bus, pen, "/v1/completions"))
	v1.POST("/embeddings", handleForward(a, bus, pen, "/v1/embeddings"))
	v1.POST("/responses", handleResponses(a, bus, pen))
	v1.POST("/audio/transcriptions", handleAudioTranscription(a, bus, pen))
	v1.POST("/audio/speech", handleAudioSpeech(a, bus, pen))
	v1.GET("/realtime", handleRealtime(a, bus, pen))
	v1.POST("/realtime/sessions", handleRealtimeSession(a, bus))
	v1.POST("/realtime/transcription_sessions", handleRealtimeSession(a, bus))
	v1.GET("/listen", handleDeepgramListen(a, bus, pen))
	v1.POST("/listen", handleDeepgramListenHTTP(a, bus, pen))
}

const ctxTokenKey = "llmstack.token"

// tokenOwnerID 返回当前网关请求令牌的归属用户 id（0 = 管理员/遗留）。
func tokenOwnerID(c *gin.Context) int64 {
	if v, ok := c.Get(ctxTokenKey); ok {
		if t, ok := v.(*models.GatewayToken); ok && t != nil {
			return t.UserID
		}
	}
	return 0
}

// routerFor 构造按令牌归属用户隔离的 Router。
func routerFor(c *gin.Context, a *app.App, pen *router.Penalizer) *router.Router {
	return router.NewForOwner(a, pen, tokenOwnerID(c))
}

// writeError replies with the OpenAI error envelope {"error":{"message","type"}}.
func writeError(c *gin.Context, status int, message, typ string) {
	c.JSON(status, gin.H{"error": gin.H{"message": message, "type": typ}})
}

// gatewayAuth 校验 Bearer sk-xxx 令牌（gateway_tokens.token_hash）并施加限流。
func gatewayAuth(a *app.App, rl *RateLimiter, bus *logbus.Bus) gin.HandlerFunc {
	authFail := func(c *gin.Context, status int, code, detail string) {
		if bus != nil {
			le := &models.RequestLog{UserID: tokenOwnerID(c), DisplayModel: c.Query("model"), CreatedAt: models.Now()}
			le.ErrorCode = code
			setErrorDetail(le, status, detail)
			bus.Write(le)
		}
	}
	return func(c *gin.Context) {
		token := bearerValue(c.GetHeader("Authorization"))
		if token == "" && strings.HasSuffix(c.Request.URL.Path, "/messages") {
			// Anthropic 官方 SDK 默认用 x-api-key 头鉴权；仅对 /messages 入口接受，
			// 兼容 Claude Code 等原生客户端。
			token = strings.TrimSpace(c.GetHeader("x-api-key"))
		}
		if token == "" && websocket.IsWebSocketUpgrade(c.Request) {
			// 浏览器 WebSocket 无法设置自定义头：允许短时 ek_ 会话令牌走 query。
			token = c.Query("api_key")
		}
		if token == "" {
			authFail(c, http.StatusUnauthorized, "auth_failed", fmt.Sprintf("missing Authorization header on %s %s", c.Request.Method, c.Request.URL.Path))
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{
				"error": gin.H{"message": "missing Authorization: Bearer <sk-xxx>", "type": "unauthorized"},
			})
			return
		}
		var gwToken *models.GatewayToken
		sessionModel := ""
		if strings.HasPrefix(token, "ek_") {
			// 会话令牌仅用于 WebSocket 握手，避免被当作长期 API Key 复用。
			if !websocket.IsWebSocketUpgrade(c.Request) {
				authFail(c, http.StatusUnauthorized, "auth_failed", "session token is only valid for websocket upgrades")
				c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": gin.H{"message": "session token is only valid for websocket upgrades", "type": "unauthorized"}})
				return
			}
			var ok bool
			gwToken, sessionModel, ok = resolveEphemeralSession(a.DB, token)
			if !ok {
				authFail(c, http.StatusUnauthorized, "auth_failed", "invalid or expired session token")
				c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": gin.H{"message": "invalid or expired session token", "type": "unauthorized"}})
				return
			}
			c.Set(ctxSessionModelKey, sessionModel)
		} else {
			var err error
			gwToken, err = a.LookupGatewayToken(app.HashToken(token))
			if err != nil {
				if bus != nil {
					le := &models.RequestLog{UserID: 0, DisplayModel: c.Query("model"), CreatedAt: models.Now()}
					setRouteError(le, err, http.StatusInternalServerError)
					le.ErrorCode = "auth_lookup_failed"
					bus.Write(le)
				}
				c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{"error": gin.H{"message": "internal error", "type": "internal_error"}})
				return
			}
		}
		// 缓存命中时有效期由应用层再校验一次，避免 TTL 窗口内使用已过期令牌。
		if gwToken == nil || gwToken.Enabled != 1 ||
			(gwToken.ExpiresAt != 0 && gwToken.ExpiresAt <= models.Now()) {
			authFail(c, http.StatusUnauthorized, "auth_failed", "invalid or disabled token")
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{
				"error": gin.H{"message": "invalid or disabled token", "type": "unauthorized"},
			})
			return
		}
		// 先写入令牌上下文，保证限流失败日志也能归属到正确用户。
		c.Set(ctxTokenKey, gwToken)
		// 按归属用户限流（多令牌共享同一额度）：并发覆盖整条请求（含流式），QPS 秒窗口计数
		if rl != nil && rl.Enabled() {
			limitKey := gwToken.UserID
			if !rl.Acquire(limitKey) {
				authFail(c, http.StatusTooManyRequests, "rate_limited", "rate limit exceeded: too many concurrent requests")
				c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{
					"error": gin.H{"message": "too many concurrent requests, please retry later", "type": "rate_limit_exceeded"},
				})
				return
			}
			defer rl.Release(limitKey)
			if !rl.AllowQPS(limitKey) {
				authFail(c, http.StatusTooManyRequests, "rate_limited", "rate limit exceeded: QPS limit")
				c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{
					"error": gin.H{"message": "rate limit exceeded, please slow down", "type": "rate_limit_exceeded"},
				})
				return
			}
		}
		if !strings.HasPrefix(token, "ek_") {
			touchGatewayToken(a.DB, gwToken.ID)
		}
		c.Next()
	}
}

// upstreamQuery 复制查询参数并剔除仅网关使用的参数，避免把会话令牌/聚合开关透传给上游。
func upstreamQuery(c *gin.Context) url.Values {
	out := url.Values{}
	for k, vs := range c.Request.URL.Query() {
		switch k {
		case "api_key", "aggregate":
			continue
		}
		out[k] = append([]string(nil), vs...)
	}
	return out
}

func bearerValue(h string) string {
	h = strings.TrimSpace(h)
	for _, p := range []string{"Bearer ", "Token "} {
		if len(h) > len(p) && strings.EqualFold(h[:len(p)], p) {
			return strings.TrimSpace(h[len(p):])
		}
	}
	return ""
}

// passThroughDefault 常见客户端/上游会要求透传的会话头白名单（小写比较）。
var passThroughDefault = map[string]bool{
	"x-opencode-session":  true,
	"x-codex-session":     true,
	"x-api-key":           false, // 禁用：避免覆盖我们的 Bearer 鉴权
	"openai-organization": true,
	"openai-project":      true,
	"openai-request-id":   true,
	"x-request-id":        true,
	"x-conversation-id":   true,
	// Anthropic Messages 协议头：上游据此选择 API 版本/特性开关，必须原样透传。
	"anthropic-version": true,
	"anthropic-beta":    true,
}

// buildPassHeaders 从客户端请求头中提取需要透传给上游的头（内置白名单），大小写不敏感。
func buildPassHeaders(h http.Header) map[string]string {
	out := map[string]string{}
	for name := range h {
		key := strings.ToLower(name)
		if passThroughDefault[key] {
			if v := h.Get(name); v != "" {
				out[key] = v
			}
		}
	}
	return out
}

func handleListModels(a *app.App, bus *logbus.Bus) gin.HandlerFunc {
	return func(c *gin.Context) {
		// 渠道、路由与上游 Key 池均为全局共享，模型列表同样不按令牌归属用户过滤。
		rows, err := a.DB.Query(`
			SELECT DISTINCT mr.display_name FROM model_routes mr
			JOIN channels ch ON ch.id = mr.channel_id
			WHERE mr.enabled = 1 AND ch.enabled = 1
				AND EXISTS (SELECT 1 FROM channel_keys ck
					WHERE ck.channel_id = ch.id AND ck.enabled = 1)
			ORDER BY mr.display_name`)
		if err != nil {
			if bus != nil {
				le := &models.RequestLog{UserID: tokenOwnerID(c), DisplayModel: "models", CreatedAt: models.Now()}
				setRouteError(le, err, http.StatusInternalServerError)
				le.ErrorCode = "models_query_failed"
				bus.Write(le)
			}
			writeError(c, http.StatusInternalServerError, "query models failed", "server_error")
			return
		}
		defer rows.Close()
		data := []gin.H{}
		for rows.Next() {
			var name string
			if err := rows.Scan(&name); err != nil {
				if bus != nil {
					le := &models.RequestLog{UserID: tokenOwnerID(c), DisplayModel: "models", CreatedAt: models.Now()}
					setRouteError(le, err, http.StatusInternalServerError)
					le.ErrorCode = "models_scan_failed"
					bus.Write(le)
				}
				writeError(c, http.StatusInternalServerError, "scan models failed", "server_error")
				return
			}
			data = append(data, gin.H{"id": name, "object": "model", "owned_by": "llmstack"})
		}
		c.JSON(http.StatusOK, gin.H{"object": "list", "data": data})
	}
}

// maxRequestBody OpenAI 网关请求体上限（防异常大请求占内存）。
const maxRequestBody = 32 << 20 // 32MB

// handleForward 读取请求体，按 stream 分流：非流式转发或 SSE 流式代理。
func handleForward(a *app.App, bus *logbus.Bus, pen *router.Penalizer, upstreamPath string) gin.HandlerFunc {
	return func(c *gin.Context) {
		body, err := io.ReadAll(io.LimitReader(c.Request.Body, maxRequestBody+1))
		if err != nil {
			le := &models.RequestLog{UserID: tokenOwnerID(c), CreatedAt: models.Now(), ErrorCode: "bad_request"}
			setErrorDetail(le, http.StatusBadRequest, "read body failed: "+err.Error())
			bus.Write(le)
			writeError(c, http.StatusBadRequest, "read body failed", "invalid_request_error")
			return
		}
		if len(body) > maxRequestBody {
			le := &models.RequestLog{UserID: tokenOwnerID(c), CreatedAt: models.Now(), ErrorCode: "request_too_large"}
			setErrorDetail(le, http.StatusRequestEntityTooLarge, fmt.Sprintf("request body too large: %d bytes (limit %d)", len(body), maxRequestBody))
			bus.Write(le)
			c.JSON(http.StatusRequestEntityTooLarge, gin.H{
				"error": gin.H{"message": "request body too large", "type": "invalid_request_error"},
			})
			return
		}
		var meta struct {
			Model  string `json:"model"`
			Stream bool   `json:"stream"`
		}
		if err := json.Unmarshal(body, &meta); err != nil || meta.Model == "" {
			detail := "missing valid model field"
			if err != nil {
				detail = "invalid JSON request body: " + err.Error()
			}
			le := &models.RequestLog{UserID: tokenOwnerID(c), CreatedAt: models.Now(), ErrorCode: "invalid_request"}
			setErrorDetail(le, http.StatusBadRequest, detail)
			bus.Write(le)
			c.JSON(http.StatusBadRequest, gin.H{
				"error": gin.H{"message": "missing valid model field", "type": "invalid_request_error"},
			})
			return
		}

		tokenAny, _ := c.Get(ctxTokenKey)
		token := tokenAny.(*models.GatewayToken)
		rt := routerFor(c, a, pen)

		logEntry := &models.RequestLog{
			UserID:       token.UserID,
			DisplayModel: meta.Model,
			Stream:       boolToInt(meta.Stream),
			CreatedAt:    models.Now(),
		}

		// 需要透传的上游会话头（opencode/codex/OpenAI 系客户端白名单）
		passHeaders := buildPassHeaders(c.Request.Header)

		// opencode.ai 要求请求带稳定的 x-opencode-session（用于会话路由/缓存）；
		// 客户端没带时按「用户+模型」派生稳定值自动附带（渠道配置的额外头可覆盖）
		if _, ok := passHeaders["x-opencode-session"]; !ok {
			passHeaders["x-opencode-session"] = fmt.Sprintf("llmstack-%d-%s", token.ID, meta.Model)
		}

		if meta.Stream {
			handleStreamRoute(c, a, bus, rt, body, meta.Model, upstreamPath, logEntry, passHeaders)
			return
		}
		handlePlainRoute(c, a, bus, rt, body, meta.Model, upstreamPath, logEntry, passHeaders)
	}
}

func finalizeLog(a *app.App, bus *logbus.Bus, logEntry *models.RequestLog) {
	bus.Write(logEntry)
}

// oneLine 把多行文本压成单行（用于日志/错误记录，避免换行破坏展示）。
func oneLine(s string, max int) string {
	if max <= 0 {
		max = 200
	}
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > max {
		s = s[:max] + "..."
	}
	return s
}

// handlePlainRoute 非流式转发。
func handlePlainRoute(c *gin.Context, a *app.App, bus *logbus.Bus, rt *router.Router, body []byte, model, upstreamPath string, logEntry *models.RequestLog, passHeaders map[string]string) {
	start := time.Now()
	res, ferr := rt.ForwardChat(c.Request.Context(), body, model, upstreamPath, passHeaders)
	logEntry.LatencyMS = time.Since(start).Milliseconds()

	if res != nil {
		logEntry.ChannelID = res.Channel.ID
		logEntry.KeyID = res.KeyID
		logEntry.UpstreamModel = res.Route.UpstreamModel
		if successOrError(res.StatusCode) == "error" {
			setPassthroughError(logEntry, res.StatusCode, contentType(res), res.Body)
		} else {
			logEntry.Status = "success"
		}
		parseUsage(res.Body, logEntry)
		finalizeLog(a, bus, logEntry)
		if logEntry.Status == "success" {
		}
		touchChannelKey(a.DB, res.KeyID)
		c.Data(res.StatusCode, contentType(res), res.Body)
		return
	}
	setRouteError(logEntry, ferr, 0)
	finalizeLog(a, bus, logEntry)
	code, msg := mapRouteError(ferr, model)
	if retryAfter := retryAfterFor(code); retryAfter != "" {
		c.Header("Retry-After", retryAfter)
	}
	writeError(c, code, oneLine(msg, 500), routeErrorType(code))
}

// retryAfterFor 返回指定错误码应带上的 Retry-After 秒数；空串表示不重试提示。
func retryAfterFor(code int) string {
	if code == http.StatusServiceUnavailable {
		// 下游 agent 自带指数退避；网关只给最小提示，避免叠加额外等待。
		return "1"
	}
	return ""
}

// handleStreamRoute SSE 流式代理：上游首个 data 事件前可透明故障转移（连接即死不外露）；
// 首事件交付后绑定渠道；流中断时补发标准 error 事件。
func handleStreamRoute(c *gin.Context, a *app.App, bus *logbus.Bus, rt *router.Router, body []byte, model, upstreamPath string, logEntry *models.RequestLog, passHeaders map[string]string) {
	start := time.Now()
	sr, ferr := rt.ForwardChatStream(c.Request.Context(), body, model, upstreamPath, passHeaders)
	logEntry.LatencyMS = time.Since(start).Milliseconds()

	if ferr != nil {
		setRouteError(logEntry, ferr, 0)
		finalizeLog(a, bus, logEntry)
		code, msg := mapRouteError(ferr, model)
		if ra := retryAfterFor(code); ra != "" {
			c.Header("Retry-After", ra)
		}
		writeError(c, code, oneLine(msg, 500), routeErrorType(code))
		return
	}

	if sr != nil {
		logEntry.ChannelID = sr.Channel.ID
		logEntry.KeyID = sr.KeyID
		logEntry.UpstreamModel = sr.Route.UpstreamModel
	}
	if sr.Passthrough != nil {
		// 上游非 2xx 透传（原始错误体，非 SSE）
		if successOrError(sr.StatusCode) == "error" {
			setPassthroughError(logEntry, sr.StatusCode, sr.ContentType, sr.Passthrough)
		} else {
			logEntry.Status = "success"
		}
		finalizeLog(a, bus, logEntry)
		if logEntry.Status == "success" {
		}
		ct := sr.ContentType
		if ct == "" {
			ct = "application/json"
		}
		c.Data(sr.StatusCode, ct, sr.Passthrough)
		return
	}

	// SSE 代理：首事件已在路由层缓冲确认（上游稳定），先写给客户端再继续转发
	c.Writer.Header().Set("Content-Type", "text/event-stream")
	c.Writer.Header().Set("Cache-Control", "no-cache")
	c.Writer.Header().Set("Connection", "keep-alive")
	c.Writer.Header().Set("X-Accel-Buffering", "no")
	c.Writer.WriteHeader(http.StatusOK)
	flusher, _ := c.Writer.(http.Flusher)

	logEntry.Status = "success"
	var usageBuf sseUsageCollector
	if len(sr.Buffered) > 0 {
		_, _ = c.Writer.Write(sr.Buffered)
		usageBuf.Write(sr.Buffered)
		if flusher != nil {
			flusher.Flush()
		}
	}
	buf := make([]byte, 32<<10)
	clientGone := false
	for {
		// 客户端已断开连接：立即停止读上游，避免在渠道上继续白烧额度/占用连接。
		// 注意：服务停机不在此打断——健康流应自然跑完（由空闲超时兜底卡死的流）。
		if c.Request.Context().Err() != nil {
			clientGone = true
			break
		}
		n, rerr := sr.Stream.Read(buf)
		if n > 0 {
			if _, werr := c.Writer.Write(buf[:n]); werr != nil {
				// 写给客户端失败（对端断开/重置）：同样立即停，别再拖上游。
				clientGone = true
				break
			}
			usageBuf.Write(buf[:n])
			if flusher != nil {
				flusher.Flush()
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			if c.Request.Context().Err() != nil {
				clientGone = true
				break
			}
			// 上游流中断（客户仍在）：给客户端明确信号；已消耗的 token 照常计费。
			setErrorDetail(logEntry, http.StatusBadGateway, fmt.Sprintf("upstream stream interrupted (%s via %s): %v", logEntry.DisplayModel, sr.Channel.Name, rerr))
			logEntry.ErrorCode = "stream_interrupted"
			log.Printf("gateway: upstream stream interrupted (%s via %s): %v",
				logEntry.DisplayModel, sr.Channel.Name, rerr)
			if rt.RecordStreamInterruption(&sr.Channel) {
				log.Printf("gateway: channel %s cooling down after repeated stream interruptions", sr.Channel.Name)
			}
			_, _ = c.Writer.Write([]byte("data: {\"error\":{\"message\":\"upstream stream interrupted\",\"type\":\"stream_error\"}}\n\n"))
			_, _ = c.Writer.Write([]byte("data: [DONE]\n\n"))
			if flusher != nil {
				flusher.Flush()
			}
			break
		}
	}
	if clientGone {
		log.Printf("gateway: sse client disconnected early (%s)", logEntry.DisplayModel)
		if logEntry.Status == "success" {
			setErrorDetail(logEntry, 0, fmt.Sprintf("client disconnected early while streaming model %s", logEntry.DisplayModel))
			logEntry.ErrorCode = "client_disconnected"
		}
	}
	_ = sr.Stream.Close()
	parseUsageFromSSE(usageBuf.Bytes(), logEntry)
	finalizeLog(a, bus, logEntry)
	touchChannelKey(a.DB, logEntry.KeyID)
}

// sseUsageCollector 只保留上游 SSE 中含 usage 的完整 data 行。
// 不再截断整个响应前 1MB，避免长流末尾的 usage 事件被丢弃导致日志 token 为 0。
type sseUsageCollector struct {
	pending []byte
	kept    bytes.Buffer
}

const (
	maxSSEUsagePending = 512 << 10 // 单行上限：正常 usage 事件远小于此
	maxSSEUsageKept    = 1 << 20   // 保留的含 usage 行总上限
)

func (c *sseUsageCollector) Write(p []byte) {
	if len(p) == 0 {
		return
	}
	c.pending = append(c.pending, p...)
	for {
		idx := bytes.IndexByte(c.pending, '\n')
		if idx < 0 {
			break
		}
		c.keepLine(c.pending[:idx])
		c.pending = c.pending[idx+1:]
	}
	if len(c.pending) > maxSSEUsagePending {
		// 上游发来超长无换行数据：保留尾部等待换行，防止内存无界增长。
		c.pending = append(c.pending[:0], c.pending[len(c.pending)-maxSSEUsagePending:]...)
	}
}

func (c *sseUsageCollector) keepLine(line []byte) {
	line = bytes.TrimSpace(line)
	if !bytes.HasPrefix(line, []byte("data:")) || !bytes.Contains(line, []byte("usage")) {
		return
	}
	if c.kept.Len()+len(line)+1 > maxSSEUsageKept {
		c.kept.Reset() // 只保留最近的 usage 行（最终值通常来自末行）
	}
	c.kept.Write(line)
	c.kept.WriteByte('\n')
}

// Bytes 返回收集到的 usage data 行，并把末尾无换行的残余行也纳入解析。
func (c *sseUsageCollector) Bytes() []byte {
	if len(c.pending) > 0 {
		c.keepLine(c.pending)
		c.pending = nil
	}
	return c.kept.Bytes()
}

// parseUsage 从（非流式）上游响应体解析 usage。
// 同时兼容 OpenAI（prompt_tokens/completion_tokens）与 Anthropic（input_tokens/output_tokens）。
func parseUsage(body []byte, l *models.RequestLog) {
	var up struct {
		Usage struct {
			PromptTokens     int64 `json:"prompt_tokens"`
			CompletionTokens int64 `json:"completion_tokens"`
			TotalTokens      int64 `json:"total_tokens"`
			InputTokens      int64 `json:"input_tokens"`
			OutputTokens     int64 `json:"output_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(body, &up); err != nil {
		return
	}
	u := up.Usage
	p, c := u.PromptTokens, u.CompletionTokens
	if p == 0 && c == 0 { // Anthropic Messages 形态
		p, c = u.InputTokens, u.OutputTokens
	}
	if p == 0 && c == 0 {
		return
	}
	l.PromptTokens = p
	l.CompletionTokens = c
	l.TotalTokens = p + c
}

// parseUsageFromSSE 从 SSE 文本中提取最后一个包含 usage 的 data 块（需客户端开启 stream_options.include_usage）。
// 同时兼容 OpenAI 与 Anthropic 两种 usage 字段命名。
func parseUsageFromSSE(buf []byte, l *models.RequestLog) {
	for _, line := range strings.Split(string(buf), "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "data:") || !strings.Contains(line, "usage") {
			continue
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		var u struct {
			Usage struct {
				PromptTokens     int64 `json:"prompt_tokens"`
				CompletionTokens int64 `json:"completion_tokens"`
				TotalTokens      int64 `json:"total_tokens"`
				InputTokens      int64 `json:"input_tokens"`
				OutputTokens     int64 `json:"output_tokens"`
			} `json:"usage"`
		}
		if err := json.Unmarshal([]byte(payload), &u); err != nil {
			continue
		}
		p, c := u.Usage.PromptTokens, u.Usage.CompletionTokens
		if p == 0 && c == 0 { // Anthropic：input_tokens/output_tokens
			p, c = u.Usage.InputTokens, u.Usage.OutputTokens
		}
		if p == 0 && c == 0 {
			continue
		}
		l.PromptTokens = p
		l.CompletionTokens = c
		l.TotalTokens = p + c
	}
}

func successOrError(code int) string {
	if code >= 200 && code < 400 {
		return "success"
	}
	return "error"
}

func mapRouteError(err error, model string) (int, string) {
	suffix := ""
	if model != "" {
		suffix = ` (model: "` + model + `")`
	}
	switch {
	case errors.Is(err, router.ErrNoCandidate):
		return http.StatusNotFound, "no available channel for this model" + suffix
	case errors.Is(err, router.ErrChannelBusy):
		return http.StatusServiceUnavailable, "all channels for this model are cooling down or have no enabled key, please retry shortly" + suffix
	case errors.Is(err, router.ErrNetworkExhausted):
		return http.StatusServiceUnavailable, "all channels failed due to network errors, please retry shortly" + suffix
	default:
		// Detailed upstream failures can carry channel names and upstream response
		// bodies; keep them in the server log and return a generic client message.
		log.Printf("gateway: route error (model %q): %v", model, err)
		return http.StatusBadGateway, "upstream request failed"
	}
}

// routeErrorType picks the OpenAI error type for a mapped route error: the
// generic 502 returned above is a server error, the specific failover cases
// keep the upstream_error type.
func routeErrorType(code int) string {
	if code == http.StatusBadGateway {
		return "server_error"
	}
	return "upstream_error"
}

func contentType(res *router.Result) string {
	if res.ContentType != "" {
		return res.ContentType
	}
	return "application/json"
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
