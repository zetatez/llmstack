// Package puller 定时自动拉取上游模型并创建映射路由。
// 间隔由 settings 的 pull_interval_min 控制（分钟，0 表示禁用），
// 每次循环重新读取，修改配置后下一个周期即生效。
package puller

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"runtime/debug"
	"strconv"
	"sync"
	"time"

	"llmstack/internal/adapter"
	"llmstack/internal/app"
	"llmstack/internal/modelpull"
	"llmstack/internal/models"
	"llmstack/internal/router"
	"llmstack/internal/store"
)

const defaultIntervalMin = 60

// probeBackoff 探活失败后施加的退避冷却：到期后探活才会再次尝试。
// 既避免下一个 tick 立刻重打同一个欠费/挂掉的上游，又保证在退避到期后可尽快恢复。
const probeBackoff = 10 * time.Second

// 坏 Key 的后台恢复探测：每 5s 跑一轮，每轮最多探测 keyProbeBatch 个，
// 避免对上游造成集中压力；失败后按该 Key 自身的 probe 间隔（带抖动）重排。
const (
	keyProbeTick  = 5 * time.Second
	keyProbeBatch = 4
)

// modelProbeBatch 每轮最多探测的模型级拒权项，避免集中探测上游。
const modelProbeBatch = 4

// Puller 定时任务执行体。
type Puller struct {
	a    *app.App
	stop chan struct{}
	pen  *router.Penalizer
	mu   sync.Mutex // 定时循环与手动 SyncNow 互斥，避免并发同步

	quotaMu   sync.Mutex
	quotaNext map[int64]time.Time
	quotaFail map[int64]int
	chanFail  map[int64]int
}

// New 创建定时拉取任务。
func New(a *app.App, pen *router.Penalizer) *Puller {
	return &Puller{
		a: a, pen: pen, stop: make(chan struct{}),
		quotaNext: map[int64]time.Time{}, quotaFail: map[int64]int{}, chanFail: map[int64]int{},
	}
}

// Run 阻塞执行：启动立即跑一次，之后按设定的间隔循环。
func (p *Puller) Run() {
	for {
		interval := p.intervalMin()
		if interval > 0 {
			p.safeRun("model-sync", func() { p.SyncNow() })
		}
		d := time.Duration(interval) * time.Minute
		if d < 0 {
			d = 0
		}
		select {
		case <-time.After(d):
		case <-p.stop:
			return
		}
	}
}

// SyncNow 立即执行一次同步（手动触发或定时循环共用），返回本次执行摘要。
func (p *Puller) SyncNow() map[string]any {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.tick()
}

// RunBackground 后台任务：冷却渠道探活（每 15s）、坏 Key 恢复探测（每 5s）+ 日志清理与错误详情裁剪（启动时执行一次，之后每小时）。
func (p *Puller) RunBackground() {
	probeTk := time.NewTicker(15 * time.Second)
	keyTk := time.NewTicker(keyProbeTick)
	modelTk := time.NewTicker(keyProbeTick)
	cleanTk := time.NewTicker(time.Hour)
	defer probeTk.Stop()
	defer keyTk.Stop()
	defer modelTk.Stop()
	defer cleanTk.Stop()

	p.safeRun("probe-once", p.probeOnce)
	p.safeRun("probe-memory-channels", p.probeInMemoryChannels)
	p.safeRun("probe-models", p.probeModelsOnce)
	p.safeRun("probe-quota", p.probePersistedQuotaOnce)
	p.safeRun("cleanup-once", p.cleanupOnce)
	for {
		select {
		case <-probeTk.C:
			p.safeRun("probe-once", p.probeOnce)
			p.safeRun("probe-memory-channels", p.probeInMemoryChannels)
		case <-keyTk.C:
			p.safeRun("probe-keys", p.probeKeysOnce)
		case <-modelTk.C:
			p.safeRun("probe-models", p.probeModelsOnce)
			p.safeRun("probe-quota", p.probePersistedQuotaOnce)
		case <-cleanTk.C:
			p.safeRun("cleanup-once", p.cleanupOnce)
		case <-p.stop:
			return
		}
	}
}

// safeRun 隔离单次后台任务 panic：仅中止当次，绝不让进程因后台任务异常而整体崩溃。
func (p *Puller) safeRun(name string, fn func()) {
	defer func() {
		if rec := recover(); rec != nil {
			log.Printf("puller: panic in %s recovered: %v\n%s", name, rec, debug.Stack())
		}
	}()
	fn()
}

// probeOnce 对"冷却已到期"的渠道做一次轻量探活，成功则恢复 healthy 并清内存熔断。
func (p *Puller) probeOnce() {
	a := p.a
	due, err := store.ListCooldownChannels(a.DB, models.Now())
	if err != nil {
		log.Printf("puller: list cooldown channels: %v", err)
		return
	}
	// 探活失败后的退避时长可由 settings 调整（热生效）
	backoff, maxBackoff := channelProbeSettings(a)
	for _, ch := range due {
		if ch.Enabled != 1 {
			_ = store.SetChannelHealthy(a.DB, ch.ID)
			p.pen.ClearChan(ch.ID)
			p.channelProbeOK(ch.ID)
			continue
		}
		adpt := adapter.Get(ch.Adapter)
		if adpt == nil {
			next := p.channelProbeBackoff(ch.ID, backoff, maxBackoff)
			p.retryChannelAfterProbe(a, ch.ID, next)
			continue
		}
		// 用真实聊天路径探活（带该渠道任一启用路由的模型）：避免“models 列表通但 chat 挂”
		// 导致冷却被反复误恢复（探活约 15s 一轮，聊天接口持续 EOF/超时则不会恢复）。
		probeModel, _ := store.ProbeRouteModel(a.DB, ch.ID)
		probeKeyID, apiKey, err := p.firstHealthyKey(ch.ID, probeModel)
		if err != nil {
			next := p.channelProbeBackoff(ch.ID, backoff, maxBackoff)
			p.retryChannelAfterProbe(a, ch.ID, next)
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Duration(ch.TimeoutMS)*time.Millisecond)
		resp, err := adpt.Do(ctx, adapter.ChannelFrom(ch), apiKey, adapter.HealthRequest(probeModel))
		cancel()
		if err != nil || resp == nil || resp.StatusCode >= 400 {
			if resp != nil && resp.Body != nil {
				resp.Body.Close()
			}
			// 探活失败：施加一段退避冷却，避免下一个 tick 立刻再打同一个欠费/挂掉的上游；
			// 退避到期后探活会再次尝试，既不过度打扰又保证可尽快恢复。
			next := p.channelProbeBackoff(ch.ID, backoff, maxBackoff)
			p.retryChannelAfterProbe(a, ch.ID, next)
			continue
		}
		resp.Body.Close()
		_ = store.SetChannelHealthy(a.DB, ch.ID)
		p.pen.MarkChannelProbed(ch.ID, true)
		p.channelProbeOK(ch.ID)
		p.markKeySuccess(probeKeyID) // 探活用的 Key 也已验证可用
		log.Printf("puller: channel %q 探活成功，已恢复 healthy", ch.Name)
	}
}

// probeInMemoryChannels 探测仅存在于内存中的到期渠道冷却。
func (p *Puller) probeInMemoryChannels() {
	ids := p.pen.DueChannelIDs()
	if len(ids) == 0 {
		return
	}
	a := p.a
	backoff, maxBackoff := channelProbeSettings(a)
	for _, id := range ids {
		ch, err := store.GetChannel(a.DB, id)
		if err != nil || ch == nil || ch.Enabled != 1 {
			p.pen.MarkChannelProbed(id, true)
			p.channelProbeOK(id)
			_ = store.SetChannelHealthy(a.DB, id)
			continue
		}
		adpt := adapter.Get(ch.Adapter)
		if adpt == nil {
			p.pen.MarkChannelProbed(id, true)
			p.channelProbeOK(id)
			continue
		}
		probeModel, _ := store.ProbeRouteModel(a.DB, ch.ID)
		probeKeyID, apiKey, err := p.firstHealthyKey(ch.ID, probeModel)
		if err != nil {
			next := p.channelProbeBackoff(id, backoff, maxBackoff)
			p.retryChannelAfterProbe(a, ch.ID, next)
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Duration(ch.TimeoutMS)*time.Millisecond)
		resp, err := adpt.Do(ctx, adapter.ChannelFrom(ch), apiKey, adapter.HealthRequest(probeModel))
		cancel()
		if err != nil || resp == nil || resp.StatusCode >= 400 {
			if resp != nil {
				resp.Body.Close()
			}
			next := p.channelProbeBackoff(id, backoff, maxBackoff)
			p.retryChannelAfterProbe(a, ch.ID, next)
			continue
		}
		resp.Body.Close()
		p.pen.MarkChannelProbed(id, true)
		p.channelProbeOK(id)
		p.markKeySuccess(probeKeyID)
		_ = store.SetChannelHealthy(a.DB, ch.ID)
		log.Printf("puller: channel %q 内存冷却探测成功，已恢复 healthy", ch.Name)
	}
}

// channelProbeBackoff 计算渠道探活失败后的指数退避（封顶 maxBackoff）。
func (p *Puller) channelProbeBackoff(id int64, base, max time.Duration) time.Duration {
	p.quotaMu.Lock()
	defer p.quotaMu.Unlock()
	if p.chanFail == nil {
		p.chanFail = map[int64]int{}
	}
	p.chanFail[id]++
	d := base
	for i := 1; i < p.chanFail[id] && d < max; i++ {
		d *= 2
	}
	if d > max {
		d = max
	}
	return d
}

func (p *Puller) channelProbeOK(id int64) {
	p.quotaMu.Lock()
	defer p.quotaMu.Unlock()
	delete(p.chanFail, id)
}

// retryChannelAfterProbe 在探活失败后同步内存与 DB 的下一次探测时间。
func (p *Puller) retryChannelAfterProbe(a *app.App, id int64, next time.Duration) {
	p.pen.MarkChannelProbedWithBackoff(id, false, next)
	if !p.pen.ChPenalized(id) {
		p.pen.PenaliseChan(id, next)
	}
	_ = store.SetChannelCooldown(a.DB, id, models.Now()+int64(next.Seconds()))
}

// channelProbeSettings 读取渠道探活失败后的基础退避与上限（热生效）。
func channelProbeSettings(a *app.App) (time.Duration, time.Duration) {
	backoff := time.Duration(intSetting(a, "circuit_probe_backoff_s", int(probeBackoff.Seconds()))) * time.Second
	if backoff <= 0 {
		backoff = probeBackoff
	}
	maxBackoff := time.Duration(intSetting(a, "circuit_probe_max_backoff_s", 300)) * time.Second
	if maxBackoff < backoff {
		maxBackoff = backoff
	}
	return backoff, maxBackoff
}

// firstHealthyKey 优先取一个未冷却/未被该模型拒权的 Key 做渠道探活；
// 全部不可用时回退到任意启用 Key，避免因首个 Key 是坏 Key 而误冷却整条渠道。
func (p *Puller) firstHealthyKey(channelID int64, model string) (int64, string, error) {
	keys, err := store.ListEnabledChannelKeys(p.a.DB, channelID)
	if err != nil {
		return 0, "", err
	}
	var fallbackID int64
	var fallback string
	for _, k := range keys {
		plain, derr := p.a.Secret.PlainChannelKey(k.APIKeyEnc, k.AKEnc)
		if derr != nil || plain == "" {
			continue
		}
		if !p.pen.KeyPenalized(k.ID) && !p.pen.ModelDeniedKey(k.ID, model) {
			return k.ID, plain, nil
		}
		if fallbackID == 0 {
			fallbackID, fallback = k.ID, plain
		}
	}
	if fallbackID != 0 {
		return fallbackID, fallback, nil
	}
	return 0, "", fmt.Errorf("no enabled key for channel %d", channelID)
}

func (p *Puller) markKeySuccess(id int64) {
	if p.pen.MarkKeySuccess(id) && p.a != nil && p.a.DB != nil && id > 0 {
		_ = store.SetChannelKeyQuotaExhausted(p.a.DB, id, false)
	}
}

// probeKeysOnce 对处于冷却、且已到恢复探测时间的坏 Key 做一次轻量探活。
// 放在后台执行，正常请求始终优先健康 Key，不会因恢复探测增加用户延迟。
func (p *Puller) probeKeysOnce() {
	ids := p.pen.DueKeyIDs()
	if len(ids) == 0 {
		return
	}
	if len(ids) > keyProbeBatch {
		ids = ids[:keyProbeBatch] // 每轮限量，避免集中打上游
	}
	a := p.a
	for _, id := range ids {
		key, err := store.GetChannelKey(a.DB, id)
		if err != nil || key == nil || key.Enabled != 1 {
			p.markKeySuccess(id) // Key 已删除/禁用：直接清理内存冷却
			continue
		}
		ch, err := store.GetChannel(a.DB, key.ChannelID)
		if err != nil || ch == nil || ch.Enabled != 1 {
			p.markKeySuccess(id)
			continue
		}
		plain, err := a.Secret.PlainChannelKey(key.APIKeyEnc, key.AKEnc)
		if err != nil || plain == "" {
			p.markKeySuccess(id)
			continue
		}
		adpt := adapter.Get(ch.Adapter)
		if adpt == nil {
			p.markKeySuccess(id)
			continue
		}
		probeDisplay, probeModel, _ := store.ProbeRoutePair(a.DB, ch.ID)
		ctx, cancel := context.WithTimeout(context.Background(), time.Duration(ch.TimeoutMS)*time.Millisecond)
		resp, err := adpt.Do(ctx, adapter.ChannelFrom(ch), plain, adapter.HealthRequest(probeModel))
		cancel()
		if err != nil || resp == nil || resp.StatusCode >= 400 {
			if resp != nil {
				resp.Body.Close()
			}
			p.pen.MarkKeyProbed(id, 0) // 仍失败：按该 Key 的探测间隔（带抖动）重排
			continue
		}
		// 读取极少量响应体以复用连接，然后立即关闭。
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 8<<10))
		resp.Body.Close()
		p.markKeySuccess(id)
		if probeDisplay != "" {
			p.pen.ClearModelDeniedKey(id, probeDisplay) // 该模型的 access_denied 也一并恢复
		}
		if probeModel != "" && probeModel != probeDisplay {
			p.pen.ClearModelDeniedKey(id, probeModel)
		}
		log.Printf("puller: key #%d 探测成功，已解除冷却", id)
	}
}

// probeModelsOnce 对到期的模型级拒权（渠道+模型 / Key+模型）做恢复探测：
// 成功清除拒权并恢复选路；失败按指数退避重排（上限 maxProbeBackoff），不会永久放弃。
func (p *Puller) probeModelsOnce() {
	refs := p.pen.DueModelRefs()
	if len(refs) == 0 {
		return
	}
	if len(refs) > modelProbeBatch {
		refs = refs[:modelProbeBatch]
	}
	a := p.a
	for _, ref := range refs {
		if ref.Key {
			p.probeKeyModel(ref)
			continue
		}
		ch, err := store.GetChannel(a.DB, ref.ID)
		if err != nil || ch == nil || ch.Enabled != 1 {
			p.pen.MarkModelProbed(ref, true)
			continue
		}
		keyID, apiKey, err := p.firstHealthyKey(ch.ID, ref.Model)
		if err != nil {
			p.pen.MarkModelProbed(ref, false)
			continue
		}
		upstream := p.probeModelName(ch.ID, ref.Model)
		if p.probeModelRequest(ch, apiKey, upstream) {
			p.pen.MarkModelProbed(ref, true)
			p.markKeySuccess(keyID)
			log.Printf("puller: model %q on channel %q 探测成功，已解除拒权", ref.Model, ch.Name)
		} else {
			p.pen.MarkModelProbed(ref, false)
		}
	}
}

// probeKeyModel 探测 Key 维度的模型拒权（403 access_denied 等）。
func (p *Puller) probeKeyModel(ref router.ModelRef) {
	a := p.a
	key, err := store.GetChannelKey(a.DB, ref.ID)
	if err != nil || key == nil || key.Enabled != 1 {
		p.pen.MarkModelProbed(ref, true)
		return
	}
	ch, err := store.GetChannel(a.DB, key.ChannelID)
	if err != nil || ch == nil || ch.Enabled != 1 {
		p.pen.MarkModelProbed(ref, true)
		return
	}
	plain, err := a.Secret.PlainChannelKey(key.APIKeyEnc, key.AKEnc)
	if err != nil || plain == "" {
		p.pen.MarkModelProbed(ref, true)
		return
	}
	if p.probeModelRequest(ch, plain, p.probeModelName(ch.ID, ref.Model)) {
		p.pen.MarkModelProbed(ref, true)
		p.markKeySuccess(key.ID)
		log.Printf("puller: key #%d model %q 探测成功，已解除拒权", key.ID, ref.Model)
		return
	}
	p.pen.MarkModelProbed(ref, false)
}

// probeModelRequest 向渠道发起一次最小 chat 请求，判断该模型是否可用。
func (p *Puller) probeModelRequest(ch *models.Channel, apiKey, model string) bool {
	adpt := adapter.Get(ch.Adapter)
	if adpt == nil {
		return false
	}
	timeout := time.Duration(ch.TimeoutMS) * time.Millisecond
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	resp, err := adpt.Do(ctx, adapter.ChannelFrom(ch), apiKey, adapter.HealthRequest(model))
	if err != nil || resp == nil {
		return false
	}
	if resp.Body != nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 8<<10))
		resp.Body.Close()
	}
	return resp.StatusCode < 400
}

// probeModelName 解析对外模型名在该渠道对应的上游模型名；无匹配时回退渠道首个启用路由。
func (p *Puller) probeModelName(channelID int64, displayModel string) string {
	if m, err := store.ProbeUpstreamModel(p.a.DB, channelID, displayModel); err == nil && m != "" {
		return m
	}
	m, _ := store.ProbeRouteModel(p.a.DB, channelID)
	return m
}

// probePersistedQuotaOnce 探测仍带持久化 quota_exhausted 标记的 Key：
// 进程重启后这些 Key 没有内存冷却，若不探测会永久停在额度耗尽状态。
// 成功清除持久化标记恢复选路；失败按指数退避节流重试。
func (p *Puller) probePersistedQuotaOnce() {
	keys, err := store.ListQuotaExhaustedKeys(p.a.DB)
	if err != nil || len(keys) == 0 {
		return
	}
	a := p.a
	probed := 0
	for _, key := range keys {
		if probed >= keyProbeBatch {
			break
		}
		if p.pen.KeyPenalized(key.ID) || key.Enabled != 1 {
			continue
		}
		if !p.quotaProbeDue(key.ID) {
			continue
		}
		ch, err := store.GetChannel(a.DB, key.ChannelID)
		if err != nil || ch == nil || ch.Enabled != 1 {
			continue
		}
		plain, err := a.Secret.PlainChannelKey(key.APIKeyEnc, key.AKEnc)
		if err != nil || plain == "" {
			continue
		}
		probeModel, _ := store.ProbeRouteModel(a.DB, ch.ID)
		if probeModel == "" {
			// 没有可用路由时无法验证真实 chat 路径，保持标记等待后续探测。
			p.quotaProbeFail(key.ID)
			continue
		}
		probed++
		if p.probeModelRequest(ch, plain, probeModel) {
			p.pen.MarkKeySuccess(key.ID)
			_ = store.SetChannelKeyQuotaExhausted(a.DB, key.ID, false)
			p.quotaProbeOK(key.ID)
			log.Printf("puller: key #%d 持久化额度标记探测成功，已恢复", key.ID)
		} else {
			p.quotaProbeFail(key.ID)
		}
	}
}

// quotaProbeDue 持久化额度标记的探测节流：失败后按指数退避，上限 5 分钟。
func (p *Puller) quotaProbeDue(id int64) bool {
	p.quotaMu.Lock()
	defer p.quotaMu.Unlock()
	if p.quotaNext == nil {
		return true
	}
	return !time.Now().Before(p.quotaNext[id])
}

func (p *Puller) quotaProbeOK(id int64) {
	p.quotaMu.Lock()
	defer p.quotaMu.Unlock()
	if p.quotaNext == nil {
		p.quotaNext = map[int64]time.Time{}
		p.quotaFail = map[int64]int{}
	}
	delete(p.quotaNext, id)
	delete(p.quotaFail, id)
}

func (p *Puller) quotaProbeFail(id int64) {
	p.quotaMu.Lock()
	defer p.quotaMu.Unlock()
	if p.quotaNext == nil {
		p.quotaNext = map[int64]time.Time{}
		p.quotaFail = map[int64]int{}
	}
	p.quotaFail[id]++
	d := 10 * time.Second
	for i := 1; i < p.quotaFail[id] && d < 5*time.Minute; i++ {
		d *= 2
	}
	if d > 5*time.Minute {
		d = 5 * time.Minute
	}
	p.quotaNext[id] = time.Now().Add(d)
}

// cleanupOnce 按 log_retain_days 清理过期请求日志（0 = 禁用）。
func (p *Puller) cleanupOnce() {
	var deleted, pruned int64
	modified := false
	days := intSetting(p.a, "log_retain_days", 30)
	if days > 0 {
		cutoff := models.Now() - int64(days)*86400
		n, err := store.DeleteOldLogs(p.a.DB, cutoff)
		if err != nil {
			log.Printf("puller: cleanup logs: %v", err)
		} else {
			deleted = n
			modified = modified || n > 0
		}
	}
	detailDays := store.ConfiguredErrorDetailRetainDays(p.a.DB)
	if detailDays > 0 {
		cutoff := models.Now() - int64(detailDays)*86400
		n, err := store.PruneOldErrorDetails(p.a.DB, cutoff, 500)
		if err != nil {
			log.Printf("puller: prune old error details: %v", err)
		} else {
			pruned = n
			modified = modified || n > 0
		}
	}
	if modified {
		if err := store.CheckpointWAL(p.a.DB); err != nil {
			log.Printf("puller: wal checkpoint after log maintenance: %v", err)
		}
	}
	log.Printf("puller: 日志维护：删除 %d 条旧日志（保留 %d 天），裁剪 %d 条错误详情（保留 %d 天），DB 大小 %d bytes",
		deleted, days, pruned, detailDays, p.dbFileSize())
}

// dbFileSize 返回当前 SQLite 文件大小；内存库或路径不可用时返回 0。
func (p *Puller) dbFileSize() int64 {
	if p == nil || p.a == nil || p.a.Cfg == nil || p.a.Cfg.DBPath == "" || p.a.Cfg.DBPath == ":memory:" {
		return 0
	}
	if st, err := os.Stat(p.a.Cfg.DBPath); err == nil {
		return st.Size()
	}
	return 0
}

// Stop 停止任务。
func (p *Puller) Stop() { close(p.stop) }

// tick 对所有启用且非冷却的渠道执行一次拉取映射，返回执行摘要。
func (p *Puller) tick() map[string]any {
	a := p.a
	start := time.Now()
	priority := intSetting(a, "pull_default_priority", 0)
	weight := intSetting(a, "pull_default_weight", 1)

	chs, err := store.ListChannels(a.DB)
	if err != nil {
		log.Printf("puller: list channels: %v", err)
		return map[string]any{"error": err.Error()}
	}
	creErr, created, skipped, removed := 0, 0, 0, 0
	for _, ch := range chs {
		if ch.Enabled != 1 || ch.HealthState == "cooldown" {
			continue
		}
		res, err := modelpull.PullChannel(context.Background(), a, ch, modelpull.Options{Priority: priority, Weight: weight})
		if err != nil {
			creErr++
			log.Printf("puller: channel %q: %v", ch.Name, err)
			p.recordPullFailure(ch, err)
			continue
		}
		created += res.Created
		skipped += res.Skipped
		removed += res.Removed
		if res.Created > 0 || res.Removed > 0 {
			log.Printf("puller: channel %q: 新建 %d 路由, 清理 %d 陈旧路由", ch.Name, res.Created, res.Removed)
		}
	}
	// 拉取可能新增/删除了路由，使网关候选缓存立即失效（无需等 TTL）。
	if created > 0 || removed > 0 {
		a.InvalidateRouteCache()
	}
	// 记录最近一次执行结果（供后台展示）
	last := map[string]any{
		"at":      time.Now().Unix(),
		"created": created,
		"skipped": skipped,
		"removed": removed,
		"errored": creErr,
		"cost_ms": time.Since(start).Milliseconds(),
	}
	if b, err := json.Marshal(last); err == nil {
		_ = a.SetSetting("model_pull_last", string(b))
	}
	return last
}

// recordPullFailure 把渠道模型拉取失败写入请求日志（完整错误体经 store 脱敏/截断）。
func (p *Puller) recordPullFailure(ch *models.Channel, err error) {
	status := 0
	detail := err.Error()
	var ue *modelpull.UpstreamHTTPError
	if errors.As(err, &ue) {
		status = ue.StatusCode
		if ue.Body != "" {
			detail = ue.Body
		}
	}
	detail = fmt.Sprintf("channel=%s base_url=%s adapter=%s\n%s", ch.Name, ch.BaseURL, ch.Adapter, detail)
	le := &models.RequestLog{
		UserID:         ch.UserID,
		DisplayModel:   "model_sync",
		ChannelID:      ch.ID,
		UpstreamStatus: status,
		Status:         "error",
		ErrorCode:      "model_pull_failed",
		ErrorDetail:    detail,
		CreatedAt:      models.Now(),
	}
	if ierr := store.InsertLogs(p.a.DB, []*models.RequestLog{le}); ierr != nil {
		log.Printf("puller: record failure log: %v", ierr)
	}
}

func (p *Puller) intervalMin() int {
	return intSetting(p.a, "pull_interval_min", defaultIntervalMin)
}

func intSetting(a *app.App, key string, def int) int {
	v, err := a.GetSetting(key)
	if err != nil || v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return def
	}
	return n
}
