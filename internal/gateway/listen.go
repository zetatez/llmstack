package gateway

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"

	"llmstack/internal/app"
	"llmstack/internal/logbus"
	"llmstack/internal/models"
	"llmstack/internal/router"
)

// handleDeepgramListenHTTP 代理 Deepgram 预录音频：POST /v1/listen。
func handleDeepgramListenHTTP(a *app.App, bus *logbus.Bus, pen *router.Penalizer) gin.HandlerFunc {
	return func(c *gin.Context) {
		model, ok := resolveRequestModel(c)
		if !ok {
			le := &models.RequestLog{UserID: tokenOwnerID(c), DisplayModel: c.Query("model"), CreatedAt: models.Now(), ErrorCode: "invalid_request"}
			setErrorDetail(le, http.StatusForbidden, "model does not match session")
			bus.Write(le)
			c.JSON(http.StatusForbidden, gin.H{"error": gin.H{"message": "model does not match session", "type": "invalid_request_error"}})
			return
		}
		if model == "" {
			le := &models.RequestLog{UserID: tokenOwnerID(c), CreatedAt: models.Now(), ErrorCode: "invalid_request"}
			setErrorDetail(le, http.StatusBadRequest, "missing model query parameter")
			bus.Write(le)
			c.JSON(http.StatusBadRequest, gin.H{"error": gin.H{"message": "missing model query parameter", "type": "invalid_request_error"}})
			return
		}
		body, err := io.ReadAll(io.LimitReader(c.Request.Body, maxAudioBody+1))
		if err != nil {
			le := &models.RequestLog{UserID: tokenOwnerID(c), DisplayModel: model, CreatedAt: models.Now(), ErrorCode: "bad_request"}
			setErrorDetail(le, http.StatusBadRequest, "read audio body failed: "+err.Error())
			bus.Write(le)
			c.JSON(http.StatusBadRequest, gin.H{"error": gin.H{"message": "read audio body failed", "type": "invalid_request_error"}})
			return
		}
		if int64(len(body)) > maxAudioBody {
			le := &models.RequestLog{UserID: tokenOwnerID(c), DisplayModel: model, CreatedAt: models.Now(), ErrorCode: "request_too_large"}
			setErrorDetail(le, http.StatusRequestEntityTooLarge, fmt.Sprintf("request body too large: %d bytes (limit %d)", len(body), maxAudioBody))
			bus.Write(le)
			c.JSON(http.StatusRequestEntityTooLarge, gin.H{"error": gin.H{"message": "request body too large", "type": "invalid_request_error"}})
			return
		}
		rt := routerFor(c, a, pen)
		all, err := rt.Candidates(c.Request.Context(), model)
		if err != nil {
			log.Printf("gateway: list candidates failed (model %q): %v", model, err)
			le := &models.RequestLog{UserID: tokenOwnerID(c), DisplayModel: model, CreatedAt: models.Now()}
			setRouteError(le, err, http.StatusInternalServerError)
			le.ErrorCode = "route_failed"
			bus.Write(le)
			writeError(c, http.StatusInternalServerError, "internal error", "internal_error")
			return
		}
		cands := make([]router.Candidate, 0, len(all))
		for _, cd := range all {
			if cd.Channel.Adapter == "deepgram" {
				cands = append(cands, cd)
			}
		}
		if len(cands) == 0 {
			le := &models.RequestLog{UserID: tokenOwnerID(c), DisplayModel: model, CreatedAt: models.Now(), ErrorCode: "no_candidate"}
			setErrorDetail(le, http.StatusNotFound, "no deepgram channel for model "+model)
			bus.Write(le)
			c.JSON(http.StatusNotFound, gin.H{"error": gin.H{"message": "no deepgram channel for model " + model, "type": "upstream_error"}})
			return
		}

		ct := c.GetHeader("Content-Type")
		if ct == "" {
			ct = "application/octet-stream"
		}
		logEntry := &models.RequestLog{UserID: tokenOwnerID(c), DisplayModel: model, CreatedAt: models.Now()}
		start := time.Now()
		res, ferr := rt.ForwardRawCandidates(c.Request.Context(), cands, body, model, "/v1/listen", http.MethodPost, ct, buildPassHeaders(c.Request.Header), false,
			func(upstreamModel string) ([]byte, string, string, error) {
				q := upstreamQuery(c)
				q.Set("model", upstreamModel)
				return body, ct, "/v1/listen?" + q.Encode(), nil
			})
		logEntry.LatencyMS = time.Since(start).Milliseconds()

		if res != nil {
			logEntry.ChannelID = res.Channel.ID
			logEntry.KeyID = res.KeyID
			logEntry.UpstreamModel = res.Route.UpstreamModel
			if successOrError(res.StatusCode) == "error" {
				setPassthroughError(logEntry, res.StatusCode, res.ContentType, res.Body)
			} else {
				logEntry.Status = "success"
				var dg struct {
					Metadata struct {
						Duration float64 `json:"duration"`
					} `json:"metadata"`
				}
				dur := 0.0
				if json.Unmarshal(res.Body, &dg) == nil {
					dur = dg.Metadata.Duration
				}
				if dur <= 0 {
					// 上游未返回时长时用 WAV 头估算，避免免费转写。
					dur = wavDuration(body)
				}
				if dur > 0 {
					tokens := int64(math.Ceil(dur * audioTokensPerSecond))
					logEntry.PromptTokens, logEntry.TotalTokens = tokens, tokens
				}
			}
			finalizeLog(a, bus, logEntry)
			if logEntry.Status == "success" {
			}
			resCT := res.ContentType
			if resCT == "" {
				resCT = "application/json"
			}
			c.Data(res.StatusCode, resCT, res.Body)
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
}

// handleDeepgramListen 代理 Deepgram 兼容的实时转写 WebSocket：GET /v1/listen。
// 查询参数（model/language/encoding/...）原样透传，鉴权使用 Deepgram Token 方案。
func handleDeepgramListen(a *app.App, bus *logbus.Bus, pen *router.Penalizer) gin.HandlerFunc {
	return func(c *gin.Context) {
		fail := func(status int, code, detail string) {
			if bus == nil {
				return
			}
			le := &models.RequestLog{UserID: tokenOwnerID(c), DisplayModel: c.Query("model"), CreatedAt: models.Now(), ErrorCode: code}
			setErrorDetail(le, status, detail)
			bus.Write(le)
		}
		if !websocket.IsWebSocketUpgrade(c.Request) {
			fail(http.StatusBadRequest, "invalid_request", "websocket upgrade required")
			c.JSON(http.StatusBadRequest, gin.H{"error": gin.H{"message": "websocket upgrade required", "type": "invalid_request_error"}})
			return
		}
		model, ok := resolveRequestModel(c)
		if !ok {
			fail(http.StatusForbidden, "invalid_request", "model does not match session")
			c.JSON(http.StatusForbidden, gin.H{"error": gin.H{"message": "model does not match session", "type": "invalid_request_error"}})
			return
		}
		if model == "" {
			fail(http.StatusBadRequest, "invalid_request", "missing model query parameter")
			c.JSON(http.StatusBadRequest, gin.H{"error": gin.H{"message": "missing model query parameter", "type": "invalid_request_error"}})
			return
		}
		rt := routerFor(c, a, pen)
		all, err := rt.Candidates(c.Request.Context(), model)
		if err != nil {
			log.Printf("gateway: list candidates failed (model %q): %v", model, err)
			if bus != nil {
				le := &models.RequestLog{UserID: tokenOwnerID(c), DisplayModel: model, CreatedAt: models.Now()}
				setRouteError(le, err, http.StatusInternalServerError)
				le.ErrorCode = "route_failed"
				bus.Write(le)
			}
			writeError(c, http.StatusInternalServerError, "internal error", "internal_error")
			return
		}
		cands := make([]router.Candidate, 0, len(all))
		for _, cd := range all {
			if cd.Channel.Adapter == "deepgram" {
				cands = append(cands, cd)
			}
		}
		if len(cands) == 0 {
			fail(http.StatusNotFound, "no_candidate", "no deepgram channel for model "+model)
			c.JSON(http.StatusNotFound, gin.H{"error": gin.H{"message": "no deepgram channel for model " + model, "type": "upstream_error"}})
			return
		}

		upstream, cand, key, lastErr := dialModelWS(c, rt, cands, model, "/v1/listen", "Token", upstreamQuery(c))
		if upstream == nil {
			code, msg := mapRouteError(router.ErrChannelBusy, model)
			if lastErr != nil {
				log.Printf("gateway: deepgram websocket dial failed (model %q): %v", model, lastErr)
				msg = "upstream request failed"
				code = http.StatusBadGateway
			}
			if bus != nil {
				le := &models.RequestLog{UserID: tokenOwnerID(c), DisplayModel: model, CreatedAt: models.Now()}
				if lastErr != nil {
					setRouteError(le, lastErr, code)
					le.ErrorCode = "upstream_dial_failed"
				} else {
					setRouteError(le, router.ErrChannelBusy, code)
					le.ErrorCode = "channel_busy"
				}
				bus.Write(le)
			}
			writeError(c, code, oneLine(msg, 500), routeErrorType(code))
			return
		}
		defer upstream.Close()

		client, err := wsUpgrader.Upgrade(c.Writer, c.Request, nil)
		if err != nil {
			return
		}
		defer client.Close()

		start := time.Now()
		// aggregate=1 时在透传上游消息的同时附加网关累积转写（gateway_transcript / gateway_final）。
		if v := strings.ToLower(strings.TrimSpace(c.Query("aggregate"))); v == "1" || v == "true" || v == "yes" {
			proxyDeepgramAggregated(client, upstream)
		} else {
			proxyWS(client, upstream)
		}
		dur := time.Since(start)
		tokens := int64(math.Ceil(dur.Seconds() * audioTokensPerSecond))
		le := &models.RequestLog{
			UserID:        tokenOwnerID(c),
			DisplayModel:  model,
			ChannelID:     cand.Channel.ID,
			KeyID:         key.ID,
			UpstreamModel: cand.Route.UpstreamModel,
			PromptTokens:  tokens,
			TotalTokens:   tokens,
			Status:        "success",
			Stream:        1,
			LatencyMS:     dur.Milliseconds(),
			CreatedAt:     models.Now(),
		}
		finalizeLog(a, bus, le)
	}
}
