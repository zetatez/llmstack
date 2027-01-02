package router

import (
	"testing"
	"time"

	"llmstack/internal/models"
)

func mkCandidate(chID, chPrio, chWeight, routePrio, routeWeight int64) Candidate {
	return Candidate{
		Channel: models.Channel{ID: chID, Priority: int(chPrio), Weight: int(chWeight)},
		Route:   models.ModelRoute{ChannelID: chID, Priority: int(routePrio), Weight: int(routeWeight)},
	}
}

func TestPenaltyLadder(t *testing.T) {
	p := NewPenalizer()
	if d := p.PenaliseChan(1, 0); d != penaltyLadder[0] {
		t.Fatalf("first penalty = %v, want %v", d, penaltyLadder[0])
	}
	if d := p.PenaliseChan(1, 0); d != penaltyLadder[1] {
		t.Fatalf("second penalty = %v, want %v", d, penaltyLadder[1])
	}
	if d := p.PenaliseChan(1, 0); d != penaltyLadder[2] {
		t.Fatalf("third penalty = %v, want %v", d, penaltyLadder[2])
	}
	if d := p.PenaliseChan(1, 0); d != penaltyLadder[2] {
		t.Fatalf("fourth penalty = %v, want %v (capped)", d, penaltyLadder[2])
	}
	if !p.ChPenalized(1) {
		t.Fatal("channel 1 should be penalized")
	}
	p.ClearChan(1)
	if p.ChPenalized(1) {
		t.Fatal("channel 1 should be cleared")
	}
	// 清除后退避从头开始
	if d := p.PenaliseChan(1, 0); d != penaltyLadder[0] {
		t.Fatalf("post-clear penalty = %v, want %v", d, penaltyLadder[0])
	}
}

func TestPenaltyForced(t *testing.T) {
	p := NewPenalizer()
	if d := p.PenaliseChan(9, quotaPenalty); d != quotaPenalty {
		t.Fatalf("forced penalty = %v, want %v", d, quotaPenalty)
	}
}

func TestKeyPenalty(t *testing.T) {
	p := NewPenalizer()
	p.PenalizeKey(1, time.Minute)
	if !p.KeyPenalized(1) {
		t.Fatal("key 1 should be penalized")
	}
	if p.KeyPenalized(2) {
		t.Fatal("key 2 should not be penalized")
	}
}

func TestModelDenied(t *testing.T) {
	p := NewPenalizer()
	p.DenyModel(7, "gpt-x", 10*time.Minute)
	if !p.ModelDenied(7, "gpt-x") {
		t.Fatal("gpt-x on ch7 should be denied")
	}
	if p.ModelDenied(7, "other-model") || p.ModelDenied(8, "gpt-x") {
		t.Fatal("different model/channel should not be denied")
	}
	p.ClearModelDenied(7, "gpt-x")
	if p.ModelDenied(7, "gpt-x") {
		t.Fatal("denied flag should be cleared")
	}
}

func TestModelDeniedKey(t *testing.T) {
	p := NewPenalizer()
	// 未达阈值不拒权
	for i := 0; i < failThreshold-1; i++ {
		p.FailModelKey(11, "gpt-x", time.Minute)
	}
	if p.ModelDeniedKey(11, "gpt-x") {
		t.Fatal("should not deny before threshold")
	}
	p.FailModelKey(11, "gpt-x", time.Minute)
	if !p.ModelDeniedKey(11, "gpt-x") {
		t.Fatal("should deny key's model after threshold")
	}
	// Key 维度隔离：其它 Key / 其它模型不受影响
	if p.ModelDeniedKey(11, "other-model") || p.ModelDeniedKey(12, "gpt-x") {
		t.Fatal("other key/model must not be denied")
	}
	// 与渠道维度互不影响
	if p.ModelDenied(11, "gpt-x") {
		t.Fatal("channel-scoped denial must be independent from key-scoped")
	}
	p.ClearModelDeniedKey(11, "gpt-x")
	if p.ModelDeniedKey(11, "gpt-x") {
		t.Fatal("denied flag should be cleared")
	}
}

func TestCandidateLess(t *testing.T) {
	a := mkCandidate(1, 1, 1, 5, 1) // routePrio 5, chPrio 1
	b := mkCandidate(2, 0, 1, 5, 1) // routePrio 5, chPrio 0
	c := mkCandidate(3, 0, 1, 1, 1) // routePrio 1
	if !candidateLess(c, a) {
		t.Fatal("lower route priority should come first")
	}
	if !candidateLess(b, a) {
		t.Fatal("same route priority, lower channel priority should come first")
	}
	if candidateLess(a, b) {
		t.Fatal("higher channel priority should not win")
	}
}

func TestPickByPriority(t *testing.T) {
	r := &Router{pen: NewPenalizer()}
	// 高优先级(route 0, ch 0) 权重1；低优先级(route 1)
	cands := []Candidate{
		mkCandidate(1, 0, 1, 0, 1), // 最优
		mkCandidate(2, 0, 1, 1, 1), // 次
	}
	pick := r.pickByPriority(cands, map[int64]bool{}, "m")
	if pick == nil || pick.Channel.ID != 1 {
		t.Fatalf("expected channel 1 to be picked, got %+v", pick)
	}
	// 排除渠道 1 → 应选渠道 2
	pick = r.pickByPriority(cands, map[int64]bool{1: true}, "m")
	if pick == nil || pick.Channel.ID != 2 {
		t.Fatalf("expected channel 2 after excluding 1, got %+v", pick)
	}
	// 熔断渠道 1 → 应选渠道 2
	r.pen.PenaliseChan(1, time.Hour)
	pick = r.pickByPriority(cands, map[int64]bool{}, "m")
	if pick == nil || pick.Channel.ID != 2 {
		t.Fatalf("expected channel 2 when channel 1 penalized, got %+v", pick)
	}
	// 全部排除 → nil
	if pick := r.pickByPriority(cands, map[int64]bool{1: true, 2: true}, "m"); pick != nil {
		t.Fatal("expected nil when all excluded")
	}
}

// 所有候选渠道都在冷却（熔断）时，仍应"最后手段"兜底选中最低优先级渠道，
// 不能因为瞬时冷却就误报"无可用渠道"。
func TestPickLastResortOnCooldown(t *testing.T) {
	r := &Router{pen: NewPenalizer()}
	cands := []Candidate{
		mkCandidate(1, 0, 1, 0, 1),
		mkCandidate(2, 1, 1, 1, 1),
	}
	// 两个渠道都熔断冷却
	r.pen.PenaliseChan(1, time.Hour)
	r.pen.PenaliseChan(2, time.Hour)
	pick := r.pickByPriority(cands, map[int64]bool{}, "m")
	if pick == nil {
		t.Fatal("expected last-resort pick when all channels are in cooldown")
	}
	if pick.Channel.ID != 1 {
		t.Fatalf("expected lowest-priority channel 1 as last resort, got %d", pick.Channel.ID)
	}
	// 排除后严格路径仍为空，兜底应落到仅剩的渠道 2
	pick = r.pickByPriority(cands, map[int64]bool{1: true}, "m")
	if pick == nil || pick.Channel.ID != 2 {
		t.Fatalf("expected last-resort on channel 2, got %+v", pick)
	}
	// 模型级 403 拒权不应被兜底绕过
	r.pen.DenyModel(1, "m", time.Hour)
	pick = r.pickByPriority(cands, map[int64]bool{2: true}, "m")
	if pick != nil {
		t.Fatalf("expected nil when only remaining channel is model-denied, got %+v", pick)
	}
}

func TestWeightedRandomRespectsWeights(t *testing.T) {
	// 单元素必然返回它
	items := []int{42}
	if *weightedRandom(items, func(int) int { return 1 }) != 42 {
		t.Fatal("single item failed")
	}
	// 权重全 0 → 返回首个（兜底）
	zero := []string{"a", "b"}
	if *weightedRandom(zero, func(string) int { return 0 }) != "a" {
		t.Fatal("zero-weight fallback failed")
	}
}

func TestIsQuotaExceeded(t *testing.T) {
	cases := map[string]bool{
		`{"error":{"message":"insufficient_quota"}}`: true,
		"you have exceeded your quota":               true,
		"billing issue on your account":              true,
		"your subscription has expired":              true, // 过期/欠费应识别为配额类
		"api key expired, please renew":              true,
		"model not found":                            false,
		"the server had an error":                    false,
		"":                                           false,
	}
	for body, want := range cases {
		if got := isQuotaExceeded(body); got != want {
			t.Fatalf("isQuotaExceeded(%q) = %v, want %v", body, got, want)
		}
	}
}

// 冷却采用"连续失败达阈值才拉黑"，避免一两次偶发失败误伤正常渠道。
func TestFailChanThreshold(t *testing.T) {
	p := NewPenalizer()
	for i := 0; i < failThreshold-1; i++ {
		if d := p.FailChan(1, 0); d != 0 {
			t.Fatalf("below-threshold call #%d should return 0, got %v", i+1, d)
		}
		if p.ChPenalized(1) {
			t.Fatalf("channel must NOT be penalized below threshold (call %d)", i+1)
		}
	}
	// 达阈值才冷却，进入阶梯
	if d := p.FailChan(1, 0); d != penaltyLadder[0] {
		t.Fatalf("first cooldown should be %v, got %v", penaltyLadder[0], d)
	}
	if !p.ChPenalized(1) {
		t.Fatal("channel should be penalized at threshold")
	}
	// forced 时长直接生效（覆盖阶梯）
	p.ClearChan(1)
	for i := 0; i < failThreshold-1; i++ {
		p.FailChan(1, 0)
	}
	if d := p.FailChan(1, quotaPenalty); d != quotaPenalty {
		t.Fatalf("forced cooldown = %v, want %v", d, quotaPenalty)
	}
	if !p.ChPenalized(1) {
		t.Fatal("channel should be penalized with forced quota penalty")
	}
}

// 滑动窗口：相隔较久的孤立失败不应累计触发冷却。
func TestFailChanWindowReset(t *testing.T) {
	p := NewPenalizer()
	p.FailChan(1, 0)
	p.FailChan(1, 0)
	// 手动把最近失败时间拨远，模拟两次失败相隔超过窗口 → 重新计数
	p.mu.Lock()
	s := p.ch[1]
	s.last = time.Now().Add(-2 * failWindow)
	p.ch[1] = s
	p.mu.Unlock()
	if d := p.FailChan(1, 0); d != 0 {
		t.Fatalf("isolated failure after window expiry should not cool, got %v", d)
	}
	if p.ChPenalized(1) {
		t.Fatal("channel should not be penalized after stale failures reset")
	}
}

func TestFailModelThreshold(t *testing.T) {
	p := NewPenalizer()
	for i := 0; i < failThreshold-1; i++ {
		p.FailModel(7, "m", time.Minute)
		if p.ModelDenied(7, "m") {
			t.Fatalf("model must NOT be denied below threshold (call %d)", i+1)
		}
	}
	p.FailModel(7, "m", time.Minute)
	if !p.ModelDenied(7, "m") {
		t.Fatal("model should be denied at threshold")
	}
	if p.ModelDenied(7, "other") {
		t.Fatal("unrelated model should not be denied")
	}
	// 成功恢复即清除
	p.ClearModelDenied(7, "m")
	if p.ModelDenied(7, "m") {
		t.Fatal("model should be cleared after success")
	}
}

// 运行期调优：ApplyTuning 能把默认参数覆盖为 settings 指定值，并实际生效。
func TestApplyTuning(t *testing.T) {
	p := NewPenalizer()
	if p.QuotaPenalty() != quotaPenalty {
		t.Fatalf("default quota penalty = %v, want %v", p.QuotaPenalty(), quotaPenalty)
	}
	// 调低阈值到 2、改窗口与配额冷却
	p.ApplyTuning(Tuning{FailThreshold: 2, QuotaPenalty: 5 * time.Second})
	if p.QuotaPenalty() != 5*time.Second {
		t.Fatalf("quota penalty after tuning = %v, want 5s", p.QuotaPenalty())
	}
	// 阈值 2：第一次失败不冷却，第二次才冷却
	if d := p.FailChan(3, 0); d != 0 {
		t.Fatalf("first fail must not cool after tuning, got %v", d)
	}
	if p.ChPenalized(3) {
		t.Fatal("not penalized after one failure with threshold=2")
	}
	if d := p.FailChan(3, 0); d != penaltyLadder[0] {
		t.Fatalf("second fail should cool (threshold=2), got %v", d)
	}
	if !p.ChPenalized(3) {
		t.Fatal("channel should be penalized after reaching tuned threshold")
	}
	// 零值字段沿用当前值（不改动）
	p.ApplyTuning(Tuning{})
	if p.failThreshold != 2 {
		t.Fatalf("zero tuning must not reset threshold, got %d", p.failThreshold)
	}
}

func TestRecordStreamInterruptionTriggersCooldown(t *testing.T) {
	r := &Router{pen: NewPenalizer()}
	ch := &models.Channel{ID: 99}
	for i := 0; i < failThreshold-1; i++ {
		if r.RecordStreamInterruption(ch) {
			t.Fatalf("cooled down before threshold at %d", i+1)
		}
	}
	if !r.RecordStreamInterruption(ch) {
		t.Fatal("expected cooldown after threshold stream interruptions")
	}
	if !r.pen.ChPenalized(99) {
		t.Fatal("channel should be penalized after threshold")
	}
}

// 渠道冷却到期后自动回到可正常选路的健康候选，且后台探测失败会重新退避（不永久放弃）。
func TestExpiredChannelPenaltyRecoversForSelection(t *testing.T) {
	p := NewPenalizer()
	p.PenaliseChan(1, 5*time.Millisecond)
	cooldown, _ := p.ChannelStates("m")
	if _, ok := cooldown[1]; !ok {
		t.Fatal("cooling channel should be excluded before expiry")
	}
	time.Sleep(15 * time.Millisecond)
	if cooldown, _ := p.ChannelStates("m"); len(cooldown) != 0 {
		t.Fatalf("expired channel should be selectable again, cooldown=%v", cooldown)
	}
	// 探测失败后重新进入冷却，且退避有上限。
	p.PenaliseChan(2, 5*time.Millisecond)
	time.Sleep(10 * time.Millisecond)
	p.MarkChannelProbed(2, false)
	if !p.ChPenalized(2) {
		t.Fatal("failed channel probe should re-enter cooldown")
	}
	for i := 0; i < 20; i++ {
		p.MarkChannelProbed(2, false)
	}
	if d := probeBackoff(20); d > maxProbeBackoff || d <= 0 {
		t.Fatalf("probe backoff should be capped at %v, got %v", maxProbeBackoff, d)
	}
	p.MarkChannelProbed(2, true)
	if p.ChPenalized(2) {
		t.Fatal("successful probe should clear channel cooldown")
	}
}

// Key 冷却到期后重新参与选路；后台探测失败按指数退避（带上限），成功即清除。
func TestExpiredKeyPenaltyRecoversAndProbeBackoff(t *testing.T) {
	p := NewPenalizer()
	p.PenalizeKeyWithProbe(7, 5*time.Millisecond, 5*time.Millisecond)
	penalized, _ := p.KeyStates("m")
	if _, ok := penalized[7]; !ok {
		t.Fatal("cooling key should be excluded before expiry")
	}
	time.Sleep(15 * time.Millisecond)
	if penalized, _ := p.KeyStates("m"); len(penalized) != 0 {
		t.Fatalf("expired key should be selectable again, penalized=%v", penalized)
	}
	// 重新冷却并模拟探测失败：重排到未来且退避递增。
	p.PenalizeKeyWithProbe(8, time.Minute, 5*time.Millisecond)
	p.mu.Lock()
	st := p.key[8]
	st.nextProbe = time.Now().Add(-time.Second)
	p.key[8] = st
	p.mu.Unlock()
	p.MarkKeyProbed(8, 0)
	if !p.KeyPenalized(8) || p.KeyProbeDue(8) {
		t.Fatal("failed key probe should reschedule and keep cooldown")
	}
	if p.MarkKeySuccess(8) {
		t.Fatal("non-quota key should not report quota cleared")
	}
	if p.KeyPenalized(8) {
		t.Fatal("successful probe should clear key cooldown")
	}
}

// 模型级拒权到期后出现在探测队列中，探测成功清除，失败重新退避。
func TestExpiredModelDenialDueAndProbe(t *testing.T) {
	p := NewPenalizer()
	p.DenyModel(3, "m", 5*time.Millisecond)
	for i := 0; i < failThreshold; i++ {
		p.FailModelKey(9, "m", 5*time.Millisecond)
	}
	time.Sleep(15 * time.Millisecond)
	refs := p.DueModelRefs()
	if len(refs) != 2 {
		t.Fatalf("expected 2 due model refs, got %+v", refs)
	}
	var chanRef, keyRef modelRef
	for _, ref := range refs {
		if ref.Key {
			keyRef = ref
		} else {
			chanRef = ref
		}
	}
	if chanRef.ID != 3 || keyRef.ID != 9 {
		t.Fatalf("unexpected model refs: chan=%+v key=%+v", chanRef, keyRef)
	}
	// 过期后的拒权不再阻止选路（到期即允许重新尝试）。
	if p.ModelDenied(3, "m") {
		t.Fatal("expired channel model denial should not block routing")
	}
	if p.ModelDeniedKey(9, "m") {
		t.Fatal("expired key model denial should not block routing")
	}
	// 失败的探测应重新排到未来。
	p.MarkModelProbed(chanRef, false)
	if len(p.DueModelRefs()) != 1 || p.DueModelRefs()[0].ID != 9 {
		t.Fatalf("failed model probe should be rescheduled, due=%+v", p.DueModelRefs())
	}
	// Key 维度探测失败也按指数退避重排（不会永久放弃，也不会高频探测）。
	p.MarkModelProbed(keyRef, false)
	if len(p.DueModelRefs()) != 0 {
		t.Fatalf("failed key model probe should be rescheduled to the future, due=%+v", p.DueModelRefs())
	}
	// 成功的探测清除拒权。
	p.MarkModelProbed(keyRef, true)
	if p.ModelDeniedKey(9, "m") {
		t.Fatal("successful model probe should clear key model denial")
	}
}

// Key 维度模型拒权到期后即可重新参与选路；渠道/Key 冷却到期后也不再阻塞选路。
func TestExpiredDenialsAndCooldownsAllowRouting(t *testing.T) {
	r := &Router{pen: NewPenalizer()}
	cands := []Candidate{mkCandidate(1, 0, 1, 0, 1), mkCandidate(2, 1, 1, 1, 1)}
	// 渠道 1 被模型拒权 1ms；在冷却期内只应选渠道 2。
	r.pen.DenyModel(1, "m", 30*time.Millisecond)
	if p := r.pickByPriority(cands, map[int64]bool{}, "m"); p == nil || p.Channel.ID != 2 {
		t.Fatalf("channel 1 should be skipped while model is denied, got %+v", p)
	}
	time.Sleep(40 * time.Millisecond)
	// 到期后渠道 1 恢复可选（可能是 1 或 2，但被选中的集合应重新包含 1）。
	seen1 := false
	for i := 0; i < 50; i++ {
		if p := r.pickByPriority(cands, map[int64]bool{2: true}, "m"); p != nil && p.Channel.ID == 1 {
			seen1 = true
			break
		}
	}
	if !seen1 {
		t.Fatal("expired channel model denial should allow channel 1 to be routed again")
	}
	// Key 维度模型拒权到期后不再出现在 denied 集合。
	for i := 0; i < failThreshold; i++ {
		r.pen.FailModelKey(77, "m", 20*time.Millisecond)
	}
	if _, denied := r.pen.KeyStates("m"); !hasKey(denied, 77) {
		t.Fatal("precondition: key 77 should be denied before expiry")
	}
	time.Sleep(30 * time.Millisecond)
	if _, denied := r.pen.KeyStates("m"); hasKey(denied, 77) {
		t.Fatal("expired key model denial should allow routing again")
	}
	// 渠道冷却到期后不再出现在 cooldown 集合，Key 冷却到期后不再出现在 penalized 集合。
	r.pen.PenaliseChan(3, 20*time.Millisecond)
	r.pen.PenalizeKeyWithProbe(88, 20*time.Millisecond, 5*time.Millisecond)
	cooldown, _ := r.pen.ChannelStates("m")
	if !hasKey(cooldown, 3) {
		t.Fatal("precondition: channel 3 should be cooling before expiry")
	}
	penalized, _ := r.pen.KeyStates("m")
	if !hasKey(penalized, 88) {
		t.Fatal("precondition: key 88 should be penalized before expiry")
	}
	time.Sleep(30 * time.Millisecond)
	if cooldown, _ := r.pen.ChannelStates("m"); len(cooldown) != 0 {
		t.Fatalf("expired channel cooldown should be selectable, got %v", cooldown)
	}
	if penalized, _ := r.pen.KeyStates("m"); len(penalized) != 0 {
		t.Fatalf("expired key cooldown should be selectable, got %v", penalized)
	}
}

func hasKey(m map[int64]struct{}, id int64) bool {
	_, ok := m[id]
	return ok
}
