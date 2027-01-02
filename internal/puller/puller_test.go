package puller

import (
	"context"
	"database/sql"
	"io"
	"strings"
	"testing"
	"time"

	"llmstack/internal/adapter"
	"llmstack/internal/app"
	"llmstack/internal/config"
	"llmstack/internal/models"
	"llmstack/internal/router"
	"llmstack/internal/store"
)

type fakeAdapter struct {
	name string
	mk   func() *adapter.Response // 每次 Do 返回全新响应，避免二次拉取拿到已被读尽的 reader
	err  error
}

func (f *fakeAdapter) Name() string { return f.name }
func (f *fakeAdapter) Do(ctx context.Context, ch adapter.BaseChannel, key string, req *adapter.Request) (*adapter.Response, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.mk(), nil
}
func (f *fakeAdapter) DoStream(ctx context.Context, ch adapter.BaseChannel, key string, req *adapter.Request) (io.ReadCloser, error) {
	return nil, nil
}

func newPuller(t *testing.T, chs ...func(a *app.App)) (*Puller, *app.App, *sql.DB) {
	t.Helper()
	cfg := &config.Config{}
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if err := store.Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	a, err := app.New(cfg, db)
	if err != nil {
		t.Fatalf("app.New: %v", err)
	}
	pen := router.NewPenalizer()
	// 注册 fake adapter
	if adapter.Get("testpull") == nil {
		adapter.Register(&fakeAdapter{name: "testpull", mk: func() *adapter.Response { return modelsResp("deepseek-v4-flash") }})
	}
	for _, setup := range chs {
		setup(a)
	}
	return New(a, pen), a, db
}

func modelsResp(models ...string) *adapter.Response {
	body := `{"data":[`
	for i, m := range models {
		if i > 0 {
			body += `,`
		}
		body += `{"id":"` + m + `"}`
	}
	body += `]}`
	return &adapter.Response{StatusCode: 200, Body: io.NopCloser(reader(body)), Headers: map[string]string{}}
}

func reader(s string) *strReader { return &strReader{s: s, r: 0} }

type strReader struct {
	s string
	r int
}

func (r *strReader) Read(p []byte) (int, error) {
	if r.r >= len(r.s) {
		return 0, io.EOF
	}
	n := copy(p, r.s[r.r:])
	r.r += n
	return n, nil
}
func (r *strReader) Close() error { return nil }

func addEnabledChannel(a *app.App, name string) int64 {
	chID, _ := store.CreateChannel(a.DB, &models.Channel{Name: name, BaseURL: "http://x", Adapter: "testpull", Weight: 1, TimeoutMS: 1000, Enabled: 1, HealthState: "healthy"})
	enc, _ := a.Secret.Encrypt("key")
	_ = store.AddChannelKeys(a.DB, chID, []store.KeyInput{{Name: "k", Encrypted: enc}})
	return chID
}

func TestTickCreatesRoutes(t *testing.T) {
	p, a, _ := newPuller(t, func(a *app.App) { addEnabledChannel(a, "c1") })
	res := p.SyncNow() // 直接调用 tick（New 未启动协程）
	if res["created"] != 1 {
		t.Fatalf("created = %v want 1", res["created"])
	}
	// 再次同步 → skipped
	res = p.SyncNow()
	if res["skipped"] != 1 {
		t.Fatalf("skipped = %v want 1", res["skipped"])
	}
	// 记录 model_pull_last
	if v, _ := a.GetSetting("model_pull_last"); v == "" {
		t.Fatal("model_pull_last not recorded")
	}
}

func TestTickSkipsDisabledAndCooldown(t *testing.T) {
	p, _, _ := newPuller(t, func(a *app.App) {
		store.CreateChannel(a.DB, &models.Channel{Name: "disabled", BaseURL: "http://x", Adapter: "testpull", Weight: 1, TimeoutMS: 1000, Enabled: 0})
		id := addEnabledChannel(a, "cd")
		_ = store.SetChannelCooldown(a.DB, id, models.Now()+999999)
	})
	res := p.SyncNow()
	if res["created"] != 0 {
		t.Fatalf("disabled/cooldown channels should be skipped, got %+v", res)
	}
}

func TestTickPropagatesPullError(t *testing.T) {
	// 覆盖 adapter 报错通道：注册一个返回错误的 adapter
	adapter.Register(&fakeAdapter{name: "testpull-err", mk: nil, err: context.DeadlineExceeded})
	p, _, _ := newPuller(t, func(a *app.App) {
		store.CreateChannel(a.DB, &models.Channel{Name: "errc", BaseURL: "http://x", Adapter: "testpull-err", Weight: 1, TimeoutMS: 1000, Enabled: 1, HealthState: "healthy"})
	})
	res := p.SyncNow()
	if res["errored"] != 1 {
		t.Fatalf("errored = %v want 1", res["errored"])
	}
}

// 模型拉取失败（上游返回完整错误体）必须落请求日志，含状态码与完整错误体。
func TestTickRecordsPullFailureLogWithFullBody(t *testing.T) {
	adapter.Register(&fakeAdapter{
		name: "testpull-html",
		mk: func() *adapter.Response {
			body := `<!doctype html><html><body>bad gateway detail-token ` + strings.Repeat("x", 400) + `</body></html>`
			return &adapter.Response{
				StatusCode: 502,
				Body:       io.NopCloser(strings.NewReader(body)),
				Headers:    map[string]string{"Content-Type": "text/html"},
			}
		},
	})
	p, _, db := newPuller(t, func(a *app.App) {
		chID, _ := store.CreateChannel(a.DB, &models.Channel{Name: "badhtml", BaseURL: "http://upstream", Adapter: "testpull-html", Weight: 1, TimeoutMS: 1000, Enabled: 1, HealthState: "healthy"})
		enc, _ := a.Secret.Encrypt("key")
		_ = store.AddChannelKeys(a.DB, chID, []store.KeyInput{{Name: "k", Encrypted: enc}})
	})
	res := p.SyncNow()
	if res["errored"] != 1 {
		t.Fatalf("errored = %v want 1", res["errored"])
	}
	logs, err := store.QueryLogs(db, store.LogFilter{Limit: 10})
	if err != nil || len(logs) != 1 {
		t.Fatalf("failure log missing: %+v err=%v", logs, err)
	}
	got := logs[0]
	if got.ErrorCode != "model_pull_failed" || got.UpstreamStatus != 502 {
		t.Fatalf("pull failure fields wrong: %+v", got)
	}
	if !strings.Contains(got.ErrorDetail, "<!doctype html>") || !strings.Contains(got.ErrorDetail, "detail-token") ||
		!strings.Contains(got.ErrorDetail, strings.Repeat("x", 350)) || !strings.Contains(got.ErrorDetail, "channel=badhtml") {
		t.Fatalf("pull failure detail incomplete: %s", got.ErrorDetail)
	}
}

func TestSafeRunRecoversPanic(t *testing.T) {
	p := &Puller{}
	ran := false
	p.safeRun("boom", func() {
		ran = true
		panic("oops")
	})
	// safeRun 捕获 panic，不崩溃，但 fn 已执行（panic 在 fn 内）
	if !ran {
		t.Fatal("fn should have run")
	}
	p.safeRun("ok", func() {})
}

func TestIntSettingAndIntervalMin(t *testing.T) {
	p, a, _ := newPuller(t)
	if p.intervalMin() != defaultIntervalMin {
		t.Fatalf("default interval = %v", p.intervalMin())
	}
	_ = a.SetSetting("pull_interval_min", "15")
	if p.intervalMin() != 15 {
		t.Fatalf("interval from setting = %v", p.intervalMin())
	}
	_ = a.SetSetting("pull_interval_min", "abc")
	if p.intervalMin() != defaultIntervalMin {
		t.Fatalf("bad int should fallback to default")
	}
	if got := intSetting(a, "missing", 7); got != 7 {
		t.Fatalf("missing setting default = %v", got)
	}
}

func TestProbeOnceRestoresHealthy(t *testing.T) {
	p, a, _ := newPuller(t, func(a *app.App) {
		id := addEnabledChannel(a, "cd")
		_ = store.SetChannelCooldown(a.DB, id, time.Now().Add(-time.Minute).Unix())
	})
	p.probeOnce()
	chs, _ := store.ListChannels(a.DB)
	for _, c := range chs {
		if c.HealthState != "healthy" {
			t.Fatalf("cooldown channel should be restored, got %q", c.HealthState)
		}
	}
}

func TestProbeOnceSkipsDisabled(t *testing.T) {
	p, _, _ := newPuller(t, func(a *app.App) {
		id, _ := store.CreateChannel(a.DB, &models.Channel{Name: "d", BaseURL: "http://x", Adapter: "testpull", Weight: 1, TimeoutMS: 1000, Enabled: 0})
		_ = store.SetChannelCooldown(a.DB, id, time.Now().Add(-time.Minute).Unix())
	})
	p.probeOnce() // 不应 panic；disabled 渠道直接恢复 healthy
}

func TestCleanupOnceDeletesOldLogs(t *testing.T) {
	p, a, db := newPuller(t)
	_ = a.SetSetting("log_retain_days", "1")
	// 插入一条很旧的日志
	_ = store.InsertLogs(db, []*models.RequestLog{{DisplayModel: "m", CreatedAt: models.Now() - 100*86400, Status: "success"}})
	p.cleanupOnce()
	var n int
	_ = db.QueryRow(`SELECT COUNT(1) FROM request_logs`).Scan(&n)
	if n != 0 {
		t.Fatalf("old logs should be deleted, left %d", n)
	}
}

func TestCleanupOnceDisabledWhenDaysZero(t *testing.T) {
	p, a, db := newPuller(t)
	_ = a.SetSetting("log_retain_days", "0")
	_ = store.InsertLogs(db, []*models.RequestLog{{DisplayModel: "m", CreatedAt: 1, Status: "success"}})
	p.cleanupOnce()
	var n int
	_ = db.QueryRow(`SELECT COUNT(1) FROM request_logs`).Scan(&n)
	if n != 1 {
		t.Fatalf("disabled cleanup should keep logs, left %d", n)
	}
}

// 日志清理：删除超过保留期的日志，同时仅清空较老日志的 error_detail，保留日志行和关键字段。
func TestCleanupOncePrunesOldErrorDetailsKeepingRows(t *testing.T) {
	p, a, db := newPuller(t)
	_ = a.SetSetting("log_retain_days", "30")
	now := models.Now()
	if err := store.InsertLogs(db, []*models.RequestLog{
		{DisplayModel: "deleted", Status: "error", ErrorCode: "old", ErrorDetail: "old-detail", UpstreamStatus: 500, CreatedAt: now - 40*86400},
		{DisplayModel: "pruned", Status: "error", ErrorCode: "pruned-code", ErrorDetail: "pruned-detail", UpstreamStatus: 502, CreatedAt: now - 10*86400},
		{DisplayModel: "kept", Status: "error", ErrorCode: "kept-code", ErrorDetail: "kept-detail", UpstreamStatus: 503, CreatedAt: now - 1*86400},
	}); err != nil {
		t.Fatal(err)
	}
	p.cleanupOnce()
	var count int
	if err := db.QueryRow(`SELECT COUNT(1) FROM request_logs`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 2 {
		t.Fatalf("retention delete should leave 2 rows, got %d", count)
	}
	rows, err := store.QueryLogs(db, store.LogFilter{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	byModel := map[string]*models.RequestLog{}
	for _, l := range rows {
		byModel[l.DisplayModel] = l
	}
	pruned := byModel["pruned"]
	if pruned == nil || pruned.ErrorDetail != "" || pruned.ErrorCode != "pruned-code" || pruned.UpstreamStatus != 502 {
		t.Fatalf("old row should keep metadata and clear detail: %+v", pruned)
	}
	kept := byModel["kept"]
	if kept == nil || kept.ErrorDetail != "kept-detail" || kept.ErrorCode != "kept-code" {
		t.Fatalf("recent row should keep detail: %+v", kept)
	}
}

// log_error_detail_retain_days=0 时禁用详情裁剪（但仍可删除超期日志）。
func TestCleanupOnceDetailPruneDisabled(t *testing.T) {
	p, a, db := newPuller(t)
	_ = a.SetSetting("log_retain_days", "30")
	_ = a.SetSetting("log_error_detail_retain_days", "0")
	_ = store.InsertLogs(db, []*models.RequestLog{
		{DisplayModel: "pruned", Status: "error", ErrorDetail: "keep-me", CreatedAt: models.Now() - 10*86400},
	})
	p.cleanupOnce()
	rows, err := store.QueryLogs(db, store.LogFilter{Limit: 10})
	if err != nil || len(rows) != 1 || rows[0].ErrorDetail != "keep-me" {
		t.Fatalf("disabled detail prune must keep error_detail: %+v err=%v", rows, err)
	}
}

func TestRunStop(t *testing.T) {
	p, a, _ := newPuller(t)
	_ = a.SetSetting("pull_interval_min", "60")
	done := make(chan struct{})
	go func() {
		p.Run()
		close(done)
	}()
	// 等 Run 完成一次 sync
	time.Sleep(50 * time.Millisecond)
	p.Stop()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Run should return after Stop")
	}
}

func TestRunBackgroundFieldsImmediately(t *testing.T) {
	p, _, _ := newPuller(t, func(a *app.App) { addEnabledChannel(a, "bg") })
	// 启动后台，观察第一轮 probe/cleanup 立即执行（不 panic）
	done := make(chan struct{})
	go func() {
		p.RunBackground()
		close(done)
	}()
	time.Sleep(50 * time.Millisecond)
	p.Stop()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("RunBackground should return after Stop")
	}
}

func TestProbeKeysOnceRecovers(t *testing.T) {
	var chID int64
	p, a, _ := newPuller(t, func(a *app.App) { chID = addEnabledChannel(a, "c1") })
	keys, err := store.ListChannelKeys(a.DB, chID)
	if err != nil || len(keys) != 1 {
		t.Fatalf("keys = %+v err=%v", keys, err)
	}
	id := keys[0].ID
	// 冷却 1min，但 1ms 后即到探测时间
	p.pen.PenalizeKeyWithProbe(id, time.Minute, time.Millisecond)
	if !p.pen.KeyPenalized(id) {
		t.Fatal("precondition: key should be cooling")
	}
	time.Sleep(5 * time.Millisecond)
	p.probeKeysOnce() // 后台探活成功
	if p.pen.KeyPenalized(id) {
		t.Fatal("successful background probe should clear the key cooldown")
	}
}

// Key 冷却探测成功时同时清除持久化 quota_exhausted 标记。
func TestProbeKeysOnceClearsPersistedQuotaFlag(t *testing.T) {
	var chID, keyID int64
	p, a, _ := newPuller(t, func(a *app.App) {
		chID = addEnabledChannel(a, "quota-key")
		store.CreateModelRoute(a.DB, &models.ModelRoute{DisplayName: "m", ChannelID: chID, UpstreamModel: "m", Priority: 0, Weight: 1, Enabled: 1})
	})
	keys, _ := store.ListChannelKeys(a.DB, chID)
	keyID = keys[0].ID
	p.pen.PenalizeKeyQuota(keyID, time.Minute, time.Millisecond)
	if err := store.SetChannelKeyQuotaExhausted(a.DB, keyID, true); err != nil {
		t.Fatal(err)
	}
	time.Sleep(5 * time.Millisecond)
	p.probeKeysOnce()
	if p.pen.KeyPenalized(keyID) {
		t.Fatal("successful key probe should clear memory cooldown")
	}
	k, _ := store.GetChannelKey(a.DB, keyID)
	if k == nil || k.QuotaExhausted != 0 {
		t.Fatalf("persisted quota flag should be cleared by key probe: %+v", k)
	}
}

// 持久化额度标记在进程重启（内存冷却为空）后仍会被后台探测清除。
func TestProbePersistedQuotaOnceRecovers(t *testing.T) {
	var chID, keyID int64
	p, a, _ := newPuller(t, func(a *app.App) {
		chID = addEnabledChannel(a, "quota-persist")
		store.CreateModelRoute(a.DB, &models.ModelRoute{DisplayName: "m", ChannelID: chID, UpstreamModel: "m", Priority: 0, Weight: 1, Enabled: 1})
	})
	keys, _ := store.ListChannelKeys(a.DB, chID)
	keyID = keys[0].ID
	if err := store.SetChannelKeyQuotaExhausted(a.DB, keyID, true); err != nil {
		t.Fatal(err)
	}
	// 模拟重启：内存 Penalizer 没有任何该 Key 的冷却状态。
	if p.pen.KeyPenalized(keyID) {
		t.Fatal("precondition: key must not be in memory")
	}
	p.probePersistedQuotaOnce()
	k, _ := store.GetChannelKey(a.DB, keyID)
	if k == nil || k.QuotaExhausted != 0 {
		t.Fatalf("persisted quota flag should be cleared after successful probe: %+v", k)
	}
}

// 渠道探活失败时按指数退避重排，且不会永久放弃（仍可在到期后再次探测）。
func TestProbeOnceFailureBackoffAndRetry(t *testing.T) {
	adapter.Register(&fakeAdapter{name: "testpull-fail", mk: nil, err: context.DeadlineExceeded})
	var chID int64
	p, a, _ := newPuller(t, func(a *app.App) {
		id, _ := store.CreateChannel(a.DB, &models.Channel{Name: "fail", BaseURL: "http://x", Adapter: "testpull-fail", Weight: 1, TimeoutMS: 1000, Enabled: 1, HealthState: "healthy"})
		chID = id
		enc, _ := a.Secret.Encrypt("key")
		store.AddChannelKeys(a.DB, id, []store.KeyInput{{Name: "k", Encrypted: enc}})
		store.CreateModelRoute(a.DB, &models.ModelRoute{DisplayName: "m", ChannelID: id, UpstreamModel: "m", Priority: 0, Weight: 1, Enabled: 1})
	})
	_ = store.SetChannelCooldown(a.DB, chID, models.Now()-1)
	p.probeOnce()
	ch, _ := store.GetChannel(a.DB, chID)
	if ch.HealthState != "cooldown" || ch.CooldownUntil <= models.Now() {
		t.Fatalf("failed probe should keep channel in cooldown with future retry: %+v", ch)
	}
	// 到期后可再次探测（不永久放弃）。
	_ = store.SetChannelCooldown(a.DB, chID, models.Now()-1)
	p.probeOnce()
	ch2, _ := store.GetChannel(a.DB, chID)
	if ch2.CooldownUntil <= ch.CooldownUntil {
		t.Fatalf("retry backoff should advance: first=%d second=%d", ch.CooldownUntil, ch2.CooldownUntil)
	}
}

// 重启后持久化冷却：已到期的渠道会被探测恢复，未到期的保持冷却不被提前探测。
func TestProbeOnceRecoversPersistedCooldownAfterRestart(t *testing.T) {
	var dueID, futureID int64
	p, a, _ := newPuller(t, func(a *app.App) {
		dueID = addEnabledChannel(a, "due")
		futureID = addEnabledChannel(a, "future")
		store.CreateModelRoute(a.DB, &models.ModelRoute{DisplayName: "m", ChannelID: dueID, UpstreamModel: "m", Priority: 0, Weight: 1, Enabled: 1})
		store.CreateModelRoute(a.DB, &models.ModelRoute{DisplayName: "m", ChannelID: futureID, UpstreamModel: "m", Priority: 0, Weight: 1, Enabled: 1})
	})
	_ = store.SetChannelCooldown(a.DB, dueID, models.Now()-1)
	_ = store.SetChannelCooldown(a.DB, futureID, models.Now()+3600)
	// 模拟进程重启后内存 Penalizer 为空，只依赖持久化冷却状态恢复。
	p.probeOnce()
	due, _ := store.GetChannel(a.DB, dueID)
	if due == nil || due.HealthState != "healthy" || due.CooldownUntil != 0 {
		t.Fatalf("expired persisted cooldown should recover after restart: %+v", due)
	}
	future, _ := store.GetChannel(a.DB, futureID)
	if future == nil || future.HealthState != "cooldown" || future.CooldownUntil == 0 {
		t.Fatalf("future persisted cooldown must stay until expiry: %+v", future)
	}
}

// 仅存在于内存中的渠道冷却到期后，由 probeInMemoryChannels 探测并恢复内存与 DB。
func TestProbeInMemoryChannelsRecovers(t *testing.T) {
	adapter.Register(&fakeAdapter{name: "testpull-mem-ok", mk: func() *adapter.Response {
		return &adapter.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"ok":true}`)), Headers: map[string]string{}}
	}})
	t.Cleanup(func() { delete(adapter.Registry, "testpull-mem-ok") })
	var chID int64
	p, a, _ := newPuller(t, func(a *app.App) {
		var err error
		chID, err = store.CreateChannel(a.DB, &models.Channel{Name: "mem-ok", BaseURL: "http://x", Adapter: "testpull-mem-ok", Weight: 1, TimeoutMS: 1000, Enabled: 1, HealthState: "healthy"})
		if err != nil {
			t.Fatal(err)
		}
		enc, _ := a.Secret.Encrypt("key")
		_ = store.AddChannelKeys(a.DB, chID, []store.KeyInput{{Name: "k", Encrypted: enc}})
		_, _ = store.CreateModelRoute(a.DB, &models.ModelRoute{DisplayName: "m", ChannelID: chID, UpstreamModel: "m", Priority: 0, Weight: 1, Enabled: 1})
	})
	p.pen.PenaliseChan(chID, time.Millisecond)
	time.Sleep(5 * time.Millisecond)
	if !hasChannelID(p.pen.DueChannelIDs(), chID) {
		t.Fatal("precondition: expired memory channel cooldown should be due")
	}
	p.probeInMemoryChannels()
	if p.pen.ChPenalized(chID) {
		t.Fatal("successful memory-channel probe should clear in-memory cooldown")
	}
	ch, _ := store.GetChannel(a.DB, chID)
	if ch == nil || ch.HealthState != "healthy" || ch.CooldownUntil != 0 {
		t.Fatalf("successful memory-channel probe should persist healthy state: %+v", ch)
	}
}

// 仅内存渠道探活失败时保持内存与 DB 冷却，并受 circuit_probe_backoff_s/max 约束。
func TestProbeInMemoryChannelsFailureBackoffSettings(t *testing.T) {
	adapter.Register(&fakeAdapter{name: "testpull-mem-fail", mk: nil, err: context.DeadlineExceeded})
	t.Cleanup(func() { delete(adapter.Registry, "testpull-mem-fail") })
	var chID int64
	p, a, _ := newPuller(t, func(a *app.App) {
		var err error
		chID, err = store.CreateChannel(a.DB, &models.Channel{Name: "mem-fail", BaseURL: "http://x", Adapter: "testpull-mem-fail", Weight: 1, TimeoutMS: 1000, Enabled: 1, HealthState: "healthy"})
		if err != nil {
			t.Fatal(err)
		}
		enc, _ := a.Secret.Encrypt("key")
		_ = store.AddChannelKeys(a.DB, chID, []store.KeyInput{{Name: "k", Encrypted: enc}})
		_, _ = store.CreateModelRoute(a.DB, &models.ModelRoute{DisplayName: "m", ChannelID: chID, UpstreamModel: "m", Priority: 0, Weight: 1, Enabled: 1})
	})
	_ = a.SetSetting("circuit_probe_backoff_s", "2")
	_ = a.SetSetting("circuit_probe_max_backoff_s", "4")
	base, max := channelProbeSettings(a)
	if base != 2*time.Second || max != 4*time.Second {
		t.Fatalf("channelProbeSettings = %v/%v, want 2s/4s", base, max)
	}
	if got := p.channelProbeBackoff(chID, base, max); got != 2*time.Second {
		t.Fatalf("first backoff = %v, want 2s", got)
	}
	if got := p.channelProbeBackoff(chID, base, max); got != 4*time.Second {
		t.Fatalf("second backoff = %v, want 4s", got)
	}
	if got := p.channelProbeBackoff(chID, base, max); got != 4*time.Second {
		t.Fatalf("capped backoff = %v, want 4s", got)
	}
	p.channelProbeOK(chID)
	p.pen.PenaliseChan(chID, time.Millisecond)
	time.Sleep(5 * time.Millisecond)
	before := models.Now()
	p.probeInMemoryChannels()
	if !p.pen.ChPenalized(chID) {
		t.Fatal("failed memory-channel probe should keep channel penalized")
	}
	ch, _ := store.GetChannel(a.DB, chID)
	if ch == nil || ch.HealthState != "cooldown" {
		t.Fatalf("failed memory-channel probe should persist cooldown: %+v", ch)
	}
	if ch.CooldownUntil < before+2 || ch.CooldownUntil > before+3 {
		t.Fatalf("cooldown_until = %d, want within ~%d", ch.CooldownUntil, before+2)
	}
}

func hasChannelID(ids []int64, id int64) bool {
	for _, v := range ids {
		if v == id {
			return true
		}
	}
	return false
}

// 模型级拒权到期后后台探测成功会清除拒权，重新参与选路。
func TestProbeModelsOnceRecoversDeniedModel(t *testing.T) {
	var chID int64
	p, _, _ := newPuller(t, func(a *app.App) {
		chID = addEnabledChannel(a, "model-probe")
		store.CreateModelRoute(a.DB, &models.ModelRoute{DisplayName: "m", ChannelID: chID, UpstreamModel: "m", Priority: 0, Weight: 1, Enabled: 1})
	})
	p.pen.DenyModel(chID, "m", 5*time.Millisecond)
	time.Sleep(15 * time.Millisecond)
	if !hasDueModelRef(p.pen.DueModelRefs(), chID, "m", false) {
		t.Fatal("precondition: expired channel model denial should be due for probe")
	}
	p.probeModelsOnce()
	if hasDueModelRef(p.pen.DueModelRefs(), chID, "m", false) || p.pen.ModelDenied(chID, "m") {
		t.Fatal("successful model probe should clear denial")
	}
}

// Key 维度模型拒权到期后探测成功会清除拒权。
func TestProbeModelsOnceRecoversDeniedKeyModel(t *testing.T) {
	var chID, keyID int64
	p, a, _ := newPuller(t, func(a *app.App) {
		chID = addEnabledChannel(a, "key-model-probe")
		store.CreateModelRoute(a.DB, &models.ModelRoute{DisplayName: "m", ChannelID: chID, UpstreamModel: "m", Priority: 0, Weight: 1, Enabled: 1})
	})
	keys, _ := store.ListChannelKeys(a.DB, chID)
	keyID = keys[0].ID
	for i := 0; i < 6; i++ {
		p.pen.FailModelKey(keyID, "m", 5*time.Millisecond)
	}
	time.Sleep(15 * time.Millisecond)
	if !hasDueModelRef(p.pen.DueModelRefs(), keyID, "m", true) {
		t.Fatal("precondition: expired key model denial should be due for probe")
	}
	p.probeModelsOnce()
	if hasDueModelRef(p.pen.DueModelRefs(), keyID, "m", true) || p.pen.ModelDeniedKey(keyID, "m") {
		t.Fatal("successful key model probe should clear denial")
	}
}

func hasDueModelRef(refs []router.ModelRef, id int64, model string, key bool) bool {
	for _, r := range refs {
		if r.ID == id && r.Model == model && r.Key == key {
			return true
		}
	}
	return false
}
