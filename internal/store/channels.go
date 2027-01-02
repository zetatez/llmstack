package store

import (
	"database/sql"
	"fmt"
	"strings"

	"llmstack/internal/models"
)

// ---------------- 渠道（Channel） ----------------

const channelCols = `id, user_id, name, base_url, adapter, priority, weight, timeout_ms, enabled, health_state, cooldown_until, extra_headers, note, created_at, updated_at`

func scanChannel(row interface{ Scan(...any) error }) (*models.Channel, error) {
	c := &models.Channel{}
	err := row.Scan(&c.ID, &c.UserID, &c.Name, &c.BaseURL, &c.Adapter, &c.Priority, &c.Weight,
		&c.TimeoutMS, &c.Enabled, &c.HealthState, &c.CooldownUntil, &c.ExtraHeaders, &c.Note, &c.CreatedAt, &c.UpdatedAt)
	if err != nil {
		return nil, err
	}
	return c, nil
}

// ListChannels 返回全部渠道（优先级升序，同优先级按权重降序——权重大的排前面）。
func ListChannels(db *sql.DB) ([]*models.Channel, error) {
	return queryChannels(db, `SELECT `+channelCols+` FROM channels ORDER BY priority ASC, weight DESC, id ASC`)
}

// ListChannelsByUser 只返回归属指定用户的渠道。
func ListChannelsByUser(db *sql.DB, userID int64) ([]*models.Channel, error) {
	return queryChannels(db, `SELECT `+channelCols+` FROM channels WHERE user_id=? ORDER BY priority ASC, weight DESC, id ASC`, userID)
}

// ChannelFilter 渠道列表分页/搜索条件。
type ChannelFilter struct {
	Query  string
	Limit  int
	Offset int
}

func likePattern(q string) string {
	repl := strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`)
	return "%" + repl.Replace(q) + "%"
}

func channelWhere(f ChannelFilter) (string, []any) {
	where := []string{"1=1"}
	var args []any
	if q := strings.TrimSpace(f.Query); q != "" {
		where = append(where, `(name LIKE ? ESCAPE '\' OR base_url LIKE ? ESCAPE '\' OR note LIKE ? ESCAPE '\')`)
		pat := likePattern(q)
		args = append(args, pat, pat, pat)
	}
	return strings.Join(where, " AND "), args
}

// ListChannelsPage 返回所有用户可见的渠道分页/搜索列表及总数。
func ListChannelsPage(db *sql.DB, f ChannelFilter) ([]*models.Channel, int64, error) {
	if f.Limit <= 0 {
		f.Limit = 50
	}
	if f.Limit > 500 {
		f.Limit = 500
	}
	if f.Offset < 0 {
		f.Offset = 0
	}
	where, args := channelWhere(f)
	list, err := queryChannels(db, `SELECT `+channelCols+` FROM channels WHERE `+where+` ORDER BY priority ASC, weight DESC, id ASC LIMIT ? OFFSET ?`,
		append(append([]any{}, args...), f.Limit, f.Offset)...)
	if err != nil {
		return nil, 0, err
	}
	var total int64
	if err := db.QueryRow(`SELECT COUNT(*) FROM channels WHERE `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	return list, total, nil
}

func queryChannels(db *sql.DB, q string, args ...any) ([]*models.Channel, error) {
	rows, err := db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*models.Channel
	for rows.Next() {
		c, err := scanChannel(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// GetChannelForUser 按 id 获取渠道并校验归属（不存在或跨用户均返回 nil）。
func GetChannelForUser(db *sql.DB, id, userID int64) (*models.Channel, error) {
	row := db.QueryRow(`SELECT `+channelCols+` FROM channels WHERE id = ? AND user_id = ?`, id, userID)
	c, err := scanChannel(row)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return c, err
}

// GetChannel 按 id 获取渠道。
func GetChannel(db *sql.DB, id int64) (*models.Channel, error) {
	row := db.QueryRow(`SELECT `+channelCols+` FROM channels WHERE id = ?`, id)
	c, err := scanChannel(row)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return c, err
}

// CreateChannel 插入渠道并返回新 id。
func CreateChannel(db *sql.DB, c *models.Channel) (int64, error) {
	res, err := db.Exec(`
		INSERT INTO channels (user_id, name, base_url, adapter, priority, weight, timeout_ms,
			enabled, health_state, extra_headers, note, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		c.UserID, c.Name, c.BaseURL, c.Adapter, c.Priority, c.Weight, c.TimeoutMS,
		c.Enabled, c.HealthState, c.ExtraHeaders, c.Note, models.Now(), models.Now())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// UpdateChannel 更新渠道字段（name/base_url/priority/weight/timeout/enabled/note/extra_headers）。
func UpdateChannel(db *sql.DB, c *models.Channel) error {
	res, err := db.Exec(`
		UPDATE channels SET name=?, base_url=?, adapter=?, priority=?, weight=?,
			timeout_ms=?, enabled=?, note=?, extra_headers=?, updated_at=? WHERE id=?`,
		c.Name, c.BaseURL, c.Adapter, c.Priority, c.Weight, c.TimeoutMS,
		c.Enabled, c.Note, c.ExtraHeaders, models.Now(), c.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("channel %d not found", c.ID)
	}
	return nil
}

// DeleteChannel 删除渠道（channel_keys/model_routes 级联删除）。
func DeleteChannel(db *sql.DB, id int64) error {
	res, err := db.Exec(`DELETE FROM channels WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("%w: DeleteChannel(id=%d)", ErrNotFound, id)
	}
	return nil
}

// UpdateChannelForUser 带归属校验更新渠道。
func UpdateChannelForUser(db *sql.DB, c *models.Channel) error {
	res, err := db.Exec(`
		UPDATE channels SET name=?, base_url=?, adapter=?, priority=?, weight=?,
			timeout_ms=?, enabled=?, note=?, extra_headers=?, updated_at=? WHERE id=? AND user_id=?`,
		c.Name, c.BaseURL, c.Adapter, c.Priority, c.Weight, c.TimeoutMS,
		c.Enabled, c.Note, c.ExtraHeaders, models.Now(), c.ID, c.UserID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("%w: UpdateChannel(id=%d)", ErrNotFound, c.ID)
	}
	return nil
}

// DeleteChannelForUser 带归属校验删除渠道。
func DeleteChannelForUser(db *sql.DB, id, userID int64) error {
	res, err := db.Exec(`DELETE FROM channels WHERE id = ? AND user_id = ?`, id, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("%w: DeleteChannel(id=%d)", ErrNotFound, id)
	}
	return nil
}

// SetChannelCooldown 将渠道置为冷却并写入截止时间（熔断持久化）。
func SetChannelCooldown(db *sql.DB, id int64, until int64) error {
	_, err := db.Exec(`UPDATE channels SET health_state='cooldown', cooldown_until=?, updated_at=? WHERE id=?`, until, models.Now(), id)
	return err
}

// SetChannelHealthy 恢复渠道健康（清冷却标记）。
func SetChannelHealthy(db *sql.DB, id int64) error {
	_, err := db.Exec(`UPDATE channels SET health_state='healthy', cooldown_until=0, updated_at=? WHERE id=?`, models.Now(), id)
	return err
}

// ListCooldownChannels 返回冷却中且已到期的渠道（供探活任务尝试恢复）。
func ListCooldownChannels(db *sql.DB, dueAt int64) ([]*models.Channel, error) {
	rows, err := db.Query(`SELECT `+channelCols+` FROM channels WHERE health_state='cooldown' AND cooldown_until <= ?`, dueAt)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*models.Channel
	for rows.Next() {
		c, err := scanChannel(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// ---------------- 渠道 Key 池 ----------------

const keyCols = `id, channel_id, user_id, name, source, remark, api_key_enc, ak_enc, secret_split, enabled, weight, last_used_at, created_at, quota_exhausted, quota_exhausted_at`

// KeyInput 新增 Key 时的输入（调用方已加密）。
// Encrypted 是 SK 密文；AKEncrypted 是可选的 AK 密文（空串 = 无 AK）。
type KeyInput struct {
	Name        string
	Source      string
	Remark      string
	Encrypted   string
	AKEncrypted string
	UserID      int64
}

func scanKey(row interface{ Scan(...any) error }) (*models.ChannelKey, error) {
	k := &models.ChannelKey{}
	err := row.Scan(&k.ID, &k.ChannelID, &k.UserID, &k.Name, &k.Source, &k.Remark, &k.APIKeyEnc, &k.AKEnc, &k.SecretSplit, &k.Enabled, &k.Weight, &k.LastUsedAt, &k.CreatedAt, &k.QuotaExhausted, &k.QuotaExhaustedAt)
	if err != nil {
		return nil, err
	}
	return k, nil
}

// ListChannelKeys 返回渠道下全部 Key（含名称，不含明文）。
func ListChannelKeys(db *sql.DB, channelID int64) ([]*models.ChannelKey, error) {
	return queryKeys(db, `SELECT `+keyCols+` FROM channel_keys WHERE channel_id=? ORDER BY id ASC`, channelID)
}

// ListChannelKeysByUser 只返回归属指定用户的渠道 Key。
func ListChannelKeysByUser(db *sql.DB, channelID, userID int64) ([]*models.ChannelKey, error) {
	return queryKeys(db, `SELECT `+keyCols+` FROM channel_keys WHERE channel_id=? AND user_id=? ORDER BY id ASC`, channelID, userID)
}

// ListEnabledChannelKeys 只返回渠道下已启用的 Key（路由选 Key 时避免载入/扫描禁用项）。
func ListEnabledChannelKeys(db *sql.DB, channelID int64) ([]*models.ChannelKey, error) {
	return queryKeys(db, `SELECT `+keyCols+` FROM channel_keys WHERE channel_id=? AND enabled=1 ORDER BY id ASC`, channelID)
}

// ListEnabledChannelKeysByUser 只返回归属指定用户且已启用的渠道 Key。
func ListEnabledChannelKeysByUser(db *sql.DB, channelID, userID int64) ([]*models.ChannelKey, error) {
	return queryKeys(db, `SELECT `+keyCols+` FROM channel_keys WHERE channel_id=? AND user_id=? AND enabled=1 ORDER BY id ASC`, channelID, userID)
}

// ChannelKeyFilter Key 池列表分页/搜索/状态过滤条件。
type ChannelKeyFilter struct {
	ChannelID int64
	Query     string
	Status    string // all（默认）| enabled | disabled
	Limit     int
	Offset    int
}

func channelKeyWhere(f ChannelKeyFilter) (string, []any) {
	where := []string{"channel_id = ?"}
	args := []any{f.ChannelID}
	switch strings.ToLower(strings.TrimSpace(f.Status)) {
	case "enabled":
		where = append(where, "enabled = 1")
	case "disabled":
		where = append(where, "enabled = 0")
	}
	if q := strings.TrimSpace(f.Query); q != "" {
		where = append(where, `(name LIKE ? ESCAPE '\' OR remark LIKE ? ESCAPE '\' OR source LIKE ? ESCAPE '\')`)
		pat := likePattern(q)
		args = append(args, pat, pat, pat)
	}
	return strings.Join(where, " AND "), args
}

// ListChannelKeysPage 返回渠道下全部用户可见、可分页/搜索/过滤的 Key 列表及过滤后总数。
func ListChannelKeysPage(db *sql.DB, f ChannelKeyFilter) ([]*models.ChannelKey, int64, error) {
	if f.Limit <= 0 {
		f.Limit = 50
	}
	if f.Limit > 500 {
		f.Limit = 500
	}
	if f.Offset < 0 {
		f.Offset = 0
	}
	where, args := channelKeyWhere(f)
	list, err := queryKeys(db, `SELECT `+keyCols+` FROM channel_keys WHERE `+where+` ORDER BY id ASC LIMIT ? OFFSET ?`,
		append(append([]any{}, args...), f.Limit, f.Offset)...)
	if err != nil {
		return nil, 0, err
	}
	var total int64
	if err := db.QueryRow(`SELECT COUNT(*) FROM channel_keys WHERE `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	return list, total, nil
}

// ChannelKeyStats 返回渠道 Key 池的全部/启用数量（不受列表筛选影响）。
func ChannelKeyStats(db *sql.DB, channelID int64) (total, enabled, quotaExhausted int, err error) {
	err = db.QueryRow(`SELECT COUNT(*), COALESCE(SUM(CASE WHEN enabled=1 THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN quota_exhausted=1 THEN 1 ELSE 0 END), 0)
		FROM channel_keys WHERE channel_id=?`, channelID).Scan(&total, &enabled, &quotaExhausted)
	return total, enabled, quotaExhausted, err
}

// SetChannelKeyQuotaExhausted records or clears an upstream quota/balance exhaustion flag.
func SetChannelKeyQuotaExhausted(db *sql.DB, id int64, exhausted bool) error {
	if exhausted {
		_, err := db.Exec(`UPDATE channel_keys SET quota_exhausted=1, quota_exhausted_at=? WHERE id=? AND quota_exhausted=0`, models.Now(), id)
		return err
	}
	_, err := db.Exec(`UPDATE channel_keys SET quota_exhausted=0, quota_exhausted_at=0 WHERE id=? AND quota_exhausted=1`, id)
	return err
}

// ClearAllChannelKeyQuotaExhausted clears all quota flags (manual penalty reset).
func ClearAllChannelKeyQuotaExhausted(db *sql.DB) error {
	_, err := db.Exec(`UPDATE channel_keys SET quota_exhausted=0, quota_exhausted_at=0 WHERE quota_exhausted=1`)
	return err
}

// ListQuotaExhaustedKeys 返回仍带持久化额度耗尽标记的启用 Key（供后台探测恢复）。
func ListQuotaExhaustedKeys(db *sql.DB) ([]*models.ChannelKey, error) {
	return queryKeys(db, `SELECT `+keyCols+` FROM channel_keys WHERE quota_exhausted=1 AND enabled=1 ORDER BY quota_exhausted_at ASC, id ASC`)
}

// ListChannelKeysLegacySecret 返回仍是旧版合并密文的 Key（secret_split=0）。
// 启动回填只处理这些行，已拆分过的行不会重复处理。
func ListChannelKeysLegacySecret(db *sql.DB) ([]*models.ChannelKey, error) {
	return queryKeys(db, `SELECT `+keyCols+` FROM channel_keys WHERE secret_split=0 ORDER BY id ASC`)
}

func queryKeys(db *sql.DB, q string, args ...any) ([]*models.ChannelKey, error) {
	rows, err := db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*models.ChannelKey
	for rows.Next() {
		k, err := scanKey(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

// AddChannelKeys 批量插入渠道 Key（调用方已加密，可带名称）。
func AddChannelKeys(db *sql.DB, channelID int64, items []KeyInput) error {
	if len(items) == 0 {
		return nil
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	stmt, err := tx.Prepare(`INSERT INTO channel_keys (channel_id, user_id, name, source, remark, api_key_enc, ak_enc, secret_split, enabled, weight, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, 1, 1, 1, ?)`)
	if err != nil {
		tx.Rollback()
		return err
	}
	defer stmt.Close()
	now := models.Now()
	for _, it := range items {
		if _, err := stmt.Exec(channelID, it.UserID, it.Name, it.Source, it.Remark, it.Encrypted, it.AKEncrypted, now); err != nil {
			tx.Rollback()
			return err
		}
	}
	return tx.Commit()
}

// GetChannelKey 获取单个 Key。
func GetChannelKeyForUser(db *sql.DB, id, userID int64) (*models.ChannelKey, error) {
	row := db.QueryRow(`SELECT `+keyCols+` FROM channel_keys WHERE id=? AND user_id=?`, id, userID)
	k, err := scanKey(row)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return k, err
}

func GetChannelKey(db *sql.DB, id int64) (*models.ChannelKey, error) {
	row := db.QueryRow(`SELECT `+keyCols+` FROM channel_keys WHERE id=?`, id)
	k, err := scanKey(row)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return k, err
}

// UpdateChannelKey 更新 Key 的名称、来源、备注、启用状态与权重。
func UpdateChannelKey(db *sql.DB, k *models.ChannelKey) error {
	res, err := db.Exec(`UPDATE channel_keys SET name=?, source=?, remark=?, enabled=?, weight=? WHERE id=?`,
		k.Name, k.Source, k.Remark, k.Enabled, k.Weight, k.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("key %d not found", k.ID)
	}
	return nil
}

// UpdateChannelKeySecret 更换 Key 的密文（调用方已加密）：SK 存 api_key_enc，AK 存 ak_enc。
// akEncrypted 为空串表示该 Key 没有 AK；写入即标记为已拆分（secret_split=1）。
func UpdateChannelKeySecret(db *sql.DB, id int64, skEncrypted, akEncrypted string) error {
	res, err := db.Exec(`UPDATE channel_keys SET api_key_enc=?, ak_enc=?, secret_split=1, quota_exhausted=0, quota_exhausted_at=0 WHERE id=?`, skEncrypted, akEncrypted, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("key %d not found", id)
	}
	return nil
}

// SplitLegacySecret 按首个冒号拆分旧版合并密文；无冒号时整体视为 SK，AK 为空。
// 与 apiv1.splitKeySecret 语义一致，供启动回填使用。
func SplitLegacySecret(full string) (ak, sk string) {
	full = strings.TrimSpace(full)
	if i := strings.IndexByte(full, ':'); i >= 0 {
		return strings.TrimSpace(full[:i]), strings.TrimSpace(full[i+1:])
	}
	return "", full
}

// JoinSecret 组合回显/上游使用的明文：AK 非空时返回 "AK:SK"，否则只返回 SK。
func JoinSecret(ak, sk string) string {
	ak = strings.TrimSpace(ak)
	sk = strings.TrimSpace(sk)
	if ak == "" {
		return sk
	}
	return ak + ":" + sk
}

// DeleteChannelKey 删除某个 Key。
func DeleteChannelKeyForUser(db *sql.DB, id, userID int64) error {
	res, err := db.Exec(`DELETE FROM channel_keys WHERE id=? AND user_id=?`, id, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("%w: DeleteChannelKey(id=%d)", ErrNotFound, id)
	}
	return nil
}

func DeleteChannelKey(db *sql.DB, id int64) error {
	res, err := db.Exec(`DELETE FROM channel_keys WHERE id=?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("key %d not found", id)
	}
	return nil
}

// TouchChannelKey 更新 Key 最近使用时间。
func TouchChannelKey(db *sql.DB, id int64) error {
	_, err := db.Exec(`UPDATE channel_keys SET last_used_at=? WHERE id=?`, models.Now(), id)
	return err
}
