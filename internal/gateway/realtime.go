package gateway

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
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

// realtimeURL 把渠道 BaseURL 转成 WebSocket 地址，并把 model 换成上游模型名。
func realtimeURL(baseURL, upstreamModel string, q url.Values) (string, error) {
	return wsEndpointURL(baseURL, "/v1/realtime", upstreamModel, q)
}

func wsEndpointURL(baseURL, endpoint, upstreamModel string, q url.Values) (string, error) {
	u, err := url.Parse(baseURL)
	if err != nil {
		return "", err
	}
	switch u.Scheme {
	case "https":
		u.Scheme = "wss"
	case "http", "":
		u.Scheme = "ws"
	}
	basePath := strings.TrimSuffix(u.Path, "/")
	basePath = strings.TrimSuffix(basePath, "/v1")
	u.Path = basePath + endpoint

	out := url.Values{}
	for k, vs := range q {
		out[k] = append([]string(nil), vs...)
	}
	if upstreamModel != "" {
		out.Set("model", upstreamModel)
	}
	u.RawQuery = out.Encode()
	return u.String(), nil
}

// handleRealtime 处理 GET /v1/realtime（OpenAI Realtime WebSocket 代理）。
func handleRealtime(a *app.App, bus *logbus.Bus, pen *router.Penalizer) gin.HandlerFunc {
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
		cands, err := rt.Candidates(c.Request.Context(), model)
		if err != nil {
			if bus != nil {
				le := &models.RequestLog{UserID: tokenOwnerID(c), DisplayModel: model, CreatedAt: models.Now()}
				setRouteError(le, err, http.StatusInternalServerError)
				le.ErrorCode = "route_failed"
				bus.Write(le)
			}
			c.JSON(http.StatusInternalServerError, gin.H{"error": gin.H{"message": err.Error(), "type": "internal_error"}})
			return
		}
		if len(cands) == 0 {
			code, msg := mapRouteError(router.ErrNoCandidate, model)
			if bus != nil {
				le := &models.RequestLog{UserID: tokenOwnerID(c), DisplayModel: model, CreatedAt: models.Now()}
				setRouteError(le, router.ErrNoCandidate, code)
				le.ErrorCode = "no_candidate"
				bus.Write(le)
			}
			c.JSON(code, gin.H{"error": gin.H{"message": msg, "type": "upstream_error"}})
			return
		}

		upstream, cand, key, lastErr := dialModelWS(c, rt, cands, model, "/v1/realtime", "", upstreamQuery(c))
		if upstream == nil {
			code, msg := mapRouteError(router.ErrChannelBusy, model)
			if lastErr != nil {
				msg = lastErr.Error()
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
			c.JSON(code, gin.H{"error": gin.H{"message": oneLine(msg, 500), "type": "upstream_error"}})
			return
		}
		defer upstream.Close()

		client, err := wsUpgrader.Upgrade(c.Writer, c.Request, nil)
		if err != nil {
			return
		}
		defer client.Close()

		start := time.Now()
		proxyWS(client, upstream)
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

// dialModelWS 在候选中选路并建立上游 WebSocket；authScheme 为空时用 Bearer，否则用指定方案（如 Token）。
func dialModelWS(c *gin.Context, rt *router.Router, cands []router.Candidate, model, endpoint, authScheme string, q url.Values) (*websocket.Conn, *router.Candidate, *models.ChannelKey, error) {
	excluded := map[int64]bool{}
	failedKeys := map[int64]bool{}
	var lastErr error
	for i := 0; i < 5; i++ {
		cd, k, apiKey, serr := rt.Select(cands, model, excluded, failedKeys)
		if cd == nil {
			break
		}
		if serr != nil {
			lastErr = serr
			excluded[cd.Channel.ID] = true
			continue
		}
		upURL, uerr := wsEndpointURL(cd.Channel.BaseURL, endpoint, cd.Route.UpstreamModel, q)
		if uerr != nil {
			lastErr = uerr
			excluded[cd.Channel.ID] = true
			continue
		}
		header := http.Header{}
		if authScheme == "" {
			header.Set("Authorization", "Bearer "+apiKey)
		} else {
			header.Set("Authorization", authScheme+" "+apiKey)
		}
		var extra map[string]string
		if cd.Channel.ExtraHeaders != "" {
			_ = json.Unmarshal([]byte(cd.Channel.ExtraHeaders), &extra)
		}
		for hk, hv := range extra {
			header.Set(hk, hv)
		}
		conn, resp, derr := newWSDialer().DialContext(c.Request.Context(), upURL, header)
		if resp != nil && resp.Body != nil {
			var bodyStr string
			if derr != nil {
				bodyBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
				bodyStr = string(bodyBytes)
				if bodyStr == "" {
					bodyStr = http.StatusText(resp.StatusCode)
				}
			}
			resp.Body.Close()
			if derr != nil && resp.StatusCode >= 400 {
				lastErr = &router.RouteError{
					Summary:        fmt.Sprintf("channel %s: upstream websocket status %d: %s", cd.Channel.Name, resp.StatusCode, oneLine(bodyStr, 300)),
					UpstreamStatus: resp.StatusCode,
					Body:           bodyStr,
					Channel:        cd.Channel.Name,
					UpstreamModel:  cd.Route.UpstreamModel,
				}
				excluded[cd.Channel.ID] = true
				continue
			}
		}
		if derr != nil {
			lastErr = derr
			excluded[cd.Channel.ID] = true
			continue
		}
		return conn, cd, k, nil
	}
	return nil, nil, nil, lastErr
}
