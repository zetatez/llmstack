package app

import (
	"strconv"
	"strings"
	"sync"
	"time"
)

// 路由/渠道 Key 缓存的键前缀。Router 写入，管理端改动后按 owner 精准失效，
// 避免一个用户改配置导致所有用户的候选缓存被清空（多用户噪声邻居）。
const (
	CacheKeyCandidatePrefix   = "cand:"
	CacheKeyChannelKeysPrefix = "keys:"
)

// CandidateCacheKey 返回某用户+模型的候选缓存键。
func CandidateCacheKey(ownerID int64, displayModel string) string {
	return CacheKeyCandidatePrefix + strconv.FormatInt(ownerID, 10) + ":" + displayModel
}

// ChannelKeysCacheKey 返回某用户+渠道的 Key 池缓存键。
func ChannelKeysCacheKey(ownerID, channelID int64) string {
	return CacheKeyChannelKeysPrefix + strconv.FormatInt(ownerID, 10) + ":" + strconv.FormatInt(channelID, 10)
}

func candidateOwnerPrefix(ownerID int64) string {
	return CacheKeyCandidatePrefix + strconv.FormatInt(ownerID, 10) + ":"
}

func channelKeysOwnerPrefix(ownerID int64) string {
	return CacheKeyChannelKeysPrefix + strconv.FormatInt(ownerID, 10) + ":"
}

type ttlEntry struct {
	value   any
	expires time.Time
}

// ttlCache 是一个带过期时间的内存 KV 缓存（并发安全）。
// 零值可用；挂在 App 实例上，保证不同数据库实例之间互不影响。
type ttlCache struct {
	mu      sync.Mutex
	entries map[string]ttlEntry
}

func (c *ttlCache) get(key string) (any, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[key]
	if !ok {
		return nil, false
	}
	if time.Now().After(e.expires) {
		delete(c.entries, key)
		return nil, false
	}
	return e.value, true
}

func (c *ttlCache) set(key string, value any, ttl time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = map[string]ttlEntry{}
	}
	// 防无界增长：模型/渠道数量通常很少，超限时整体重置即可。
	if len(c.entries) > 50000 {
		c.entries = map[string]ttlEntry{}
	}
	c.entries[key] = ttlEntry{value: value, expires: time.Now().Add(ttl)}
}

func (c *ttlCache) delete(key string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.entries, key)
}

func (c *ttlCache) deletePrefix(prefix string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for k := range c.entries {
		if strings.HasPrefix(k, prefix) {
			delete(c.entries, k)
		}
	}
}

// CacheGet 读取路由缓存项。
func (a *App) CacheGet(key string) (any, bool) { return a.routeCache.get(key) }

// CacheSet 写入路由缓存项。
func (a *App) CacheSet(key string, value any, ttl time.Duration) {
	a.routeCache.set(key, value, ttl)
}

// InvalidateRouteCache 清空全部用户的模型候选与渠道 Key 缓存。
// 用于后台同步等影响范围未知的变更；单用户/单渠道变更应使用下面的精准失效。
func (a *App) InvalidateRouteCache() {
	a.routeCache.deletePrefix(CacheKeyCandidatePrefix)
	a.routeCache.deletePrefix(CacheKeyChannelKeysPrefix)
}

// InvalidateCandidateCacheForUser 只失效某用户的模型候选缓存（路由/渠道启停、优先级变更）。
func (a *App) InvalidateCandidateCacheForUser(ownerID int64) {
	a.routeCache.deletePrefix(candidateOwnerPrefix(ownerID))
}

// InvalidateChannelKeyCache 只失效某用户某渠道的 Key 池缓存（Key 增删改、启停、权重变更）。
func (a *App) InvalidateChannelKeyCache(ownerID, channelID int64) {
	a.routeCache.delete(ChannelKeysCacheKey(ownerID, channelID))
}

// InvalidateRouteCacheForOwner 失效某用户的候选与 Key 缓存（渠道删除等同时影响两者时使用）。
func (a *App) InvalidateRouteCacheForOwner(ownerID int64) {
	a.routeCache.deletePrefix(candidateOwnerPrefix(ownerID))
	a.routeCache.deletePrefix(channelKeysOwnerPrefix(ownerID))
}
