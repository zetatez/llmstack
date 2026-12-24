package app

import (
	"testing"
	"time"
)

func TestRouteCacheSetGetInvalidate(t *testing.T) {
	a := &App{}
	a.CacheSet(CacheKeyCandidatePrefix+"m", []int{1}, time.Minute)
	a.CacheSet(CacheKeyChannelKeysPrefix+"1", []int{2}, time.Minute)

	if v, ok := a.CacheGet(CacheKeyCandidatePrefix + "m"); !ok {
		t.Fatal("expected candidate cache hit")
	} else if got, ok := v.([]int); !ok || len(got) != 1 || got[0] != 1 {
		t.Fatalf("unexpected candidate cache value: %#v", v)
	}

	a.InvalidateRouteCache()
	if _, ok := a.CacheGet(CacheKeyCandidatePrefix + "m"); ok {
		t.Fatal("candidate cache should be invalidated")
	}
	if _, ok := a.CacheGet(CacheKeyChannelKeysPrefix + "1"); ok {
		t.Fatal("channel key cache should be invalidated")
	}
}

func TestRouteCacheExpires(t *testing.T) {
	a := &App{}
	a.CacheSet("k", "v", time.Millisecond)
	time.Sleep(5 * time.Millisecond)
	if _, ok := a.CacheGet("k"); ok {
		t.Fatal("expected cache entry to expire")
	}
}

func TestRouteCacheScopedInvalidation(t *testing.T) {
	a := &App{}
	a.CacheSet(CandidateCacheKey(1, "m"), "u1", time.Minute)
	a.CacheSet(CandidateCacheKey(2, "m"), "u2", time.Minute)
	a.CacheSet(CandidateCacheKey(10, "m"), "u10", time.Minute)
	a.CacheSet(ChannelKeysCacheKey(1, 7), "k1-7", time.Minute)
	a.CacheSet(ChannelKeysCacheKey(1, 8), "k1-8", time.Minute)
	a.CacheSet(ChannelKeysCacheKey(2, 7), "k2-7", time.Minute)

	// 单渠道 Key 变更只清该渠道缓存。
	a.InvalidateChannelKeyCache(1, 7)
	if _, ok := a.CacheGet(ChannelKeysCacheKey(1, 7)); ok {
		t.Fatal("channel key cache should be invalidated")
	}
	for _, k := range []string{ChannelKeysCacheKey(1, 8), ChannelKeysCacheKey(2, 7), CandidateCacheKey(1, "m")} {
		if _, ok := a.CacheGet(k); !ok {
			t.Fatalf("%s should remain cached", k)
		}
	}

	// 用户 1 的路由变更只清用户 1 候选，不影响用户 2 与用户 10。
	a.InvalidateCandidateCacheForUser(1)
	if _, ok := a.CacheGet(CandidateCacheKey(1, "m")); ok {
		t.Fatal("user 1 candidate cache should be invalidated")
	}
	for _, k := range []string{CandidateCacheKey(2, "m"), CandidateCacheKey(10, "m"), ChannelKeysCacheKey(1, 8)} {
		if _, ok := a.CacheGet(k); !ok {
			t.Fatalf("%s should remain cached", k)
		}
	}

	a.InvalidateRouteCacheForOwner(1)
	if _, ok := a.CacheGet(ChannelKeysCacheKey(1, 8)); ok {
		t.Fatal("user 1 channel key cache should be invalidated")
	}
	if _, ok := a.CacheGet(CandidateCacheKey(2, "m")); !ok {
		t.Fatal("user 2 candidate cache should not be affected")
	}
}
