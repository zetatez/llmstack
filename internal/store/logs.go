package store

import (
	"database/sql"
	"fmt"
	"strings"
	"time"

	"llmstack/internal/models"
)

// queryLogSelect 附带渠道名与所属用户邮箱（联表，仅查询用）
const queryLogSelect = `lg.id, lg.user_id, COALESCE(u.email,''), lg.display_model, lg.channel_id, lg.key_id, COALESCE(ch.name,''), lg.upstream_model, lg.prompt_tokens, lg.completion_tokens, lg.total_tokens, lg.latency_ms, lg.status, lg.error_code, COALESCE(lg.error_detail,''), COALESCE(lg.upstream_status,0), lg.stream, lg.created_at`

// logFromJoins 日志查询的联表部分（渠道 + 所属用户）。
const logFromJoins = `request_logs lg LEFT JOIN channels ch ON ch.id = lg.channel_id LEFT JOIN users u ON u.id = lg.user_id`

// insertLogCols 不含 id，交由 AUTOINCREMENT 分配。
const insertLogCols = `user_id, display_model, channel_id, key_id, upstream_model, prompt_tokens, completion_tokens, total_tokens, latency_ms, status, error_code, error_detail, upstream_status, stream, created_at, day_key, hour_key`

// LogFilter 请求日志查询条件。
type LogFilter struct {
	DisplayModel string
	Status       string
	ChannelID    int64
	From         int64 // unix 秒
	To           int64
	Offset       int
	Limit        int
	OwnerID      *int64 // 非空时只返回该用户的日志
	// UserID/Email 是管理员显式筛选条件（OwnerID 为空时生效）。
	// OwnerID 有值时忽略这两个字段，保证普通用户无法越权。
	UserID int64
	Email  string
}

// InsertLogs 批量写入请求日志（供异步 logbus 调用）。
func InsertLogs(db *sql.DB, logs []*models.RequestLog) error {
	if len(logs) == 0 {
		return nil
	}
	detailLimit := ConfiguredErrorDetailMaxBytes(db)
	var sb strings.Builder
	args := make([]any, 0, len(logs)*17)
	sb.WriteString(`INSERT INTO request_logs (` + insertLogCols + `) VALUES `)
	for i, l := range logs {
		if i > 0 {
			sb.WriteString(",")
		}
		sb.WriteString("(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)")
		day, hour := logBucketKeys(l.CreatedAt)
		args = append(args, l.UserID, l.DisplayModel, l.ChannelID, l.KeyID, l.UpstreamModel,
			l.PromptTokens, l.CompletionTokens, l.TotalTokens, l.LatencyMS,
			l.Status, l.ErrorCode, SanitizeErrorDetailWithLimit(l.ErrorDetail, detailLimit), l.UpstreamStatus, l.Stream, l.CreatedAt, day, hour)
	}
	_, err := db.Exec(sb.String(), args...)
	return err
}

// logBucketKeys 按进程本地时区生成日志的日/小时键，供统计查询走索引分组。
func logBucketKeys(createdAt int64) (day, hour string) {
	t := time.Unix(createdAt, 0).In(time.Local)
	return t.Format("2006-01-02"), t.Format("2006-01-02 15")
}

// QueryLogs 查询请求日志。
func QueryLogs(db *sql.DB, f LogFilter) ([]*models.RequestLog, error) {
	where := []string{"1=1"}
	args := []any{}
	if f.DisplayModel != "" {
		where = append(where, "lg.display_model = ?")
		args = append(args, f.DisplayModel)
	}
	if f.Status != "" {
		where = append(where, "lg.status = ?")
		args = append(args, f.Status)
	}
	if f.ChannelID > 0 {
		where = append(where, "lg.channel_id = ?")
		args = append(args, f.ChannelID)
	}
	if f.From > 0 {
		where = append(where, "lg.created_at >= ?")
		args = append(args, f.From)
	}
	if f.To > 0 {
		where = append(where, "lg.created_at <= ?")
		args = append(args, f.To)
	}
	if f.OwnerID != nil {
		where = append(where, "lg.user_id = ?")
		args = append(args, *f.OwnerID)
	} else if f.UserID > 0 {
		where = append(where, "lg.user_id = ?")
		args = append(args, f.UserID)
	} else if email := strings.ToLower(strings.TrimSpace(f.Email)); email != "" {
		where = append(where, "u.email = ?")
		args = append(args, email)
	}
	limit := f.Limit
	if limit <= 0 || limit > 500 {
		limit = 50
	}
	q := fmt.Sprintf(`SELECT %s FROM %s WHERE %s ORDER BY lg.id DESC LIMIT ? OFFSET ?`,
		queryLogSelect, logFromJoins, strings.Join(where, " AND "))
	args = append(args, limit, f.Offset)
	rows, err := db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*models.RequestLog
	for rows.Next() {
		l := &models.RequestLog{}
		if err := rows.Scan(&l.ID, &l.UserID, &l.UserEmail, &l.DisplayModel, &l.ChannelID, &l.KeyID, &l.ChannelName, &l.UpstreamModel,
			&l.PromptTokens, &l.CompletionTokens, &l.TotalTokens, &l.LatencyMS,
			&l.Status, &l.ErrorCode, &l.ErrorDetail, &l.UpstreamStatus, &l.Stream, &l.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// CountLogs 返回满足条件（不含分页）的日志总数，供前端分页。
func CountLogs(db *sql.DB, f LogFilter) (int64, error) {
	where := []string{"1=1"}
	args := []any{}
	if f.DisplayModel != "" {
		where = append(where, "lg.display_model = ?")
		args = append(args, f.DisplayModel)
	}
	if f.Status != "" {
		where = append(where, "lg.status = ?")
		args = append(args, f.Status)
	}
	if f.ChannelID > 0 {
		where = append(where, "lg.channel_id = ?")
		args = append(args, f.ChannelID)
	}
	if f.From > 0 {
		where = append(where, "lg.created_at >= ?")
		args = append(args, f.From)
	}
	if f.To > 0 {
		where = append(where, "lg.created_at <= ?")
		args = append(args, f.To)
	}
	if f.OwnerID != nil {
		where = append(where, "lg.user_id = ?")
		args = append(args, *f.OwnerID)
	} else if f.UserID > 0 {
		where = append(where, "lg.user_id = ?")
		args = append(args, f.UserID)
	} else if email := strings.ToLower(strings.TrimSpace(f.Email)); email != "" {
		where = append(where, "u.email = ?")
		args = append(args, email)
	}
	var n int64
	err := db.QueryRow(`SELECT COUNT(*) FROM request_logs lg LEFT JOIN users u ON u.id = lg.user_id WHERE `+strings.Join(where, " AND "), args...).Scan(&n)
	return n, err
}

// UsageHourPoint 每小时的用量。
type UsageHourPoint struct {
	Hour     string `json:"hour"` // HH:00
	Requests int64  `json:"requests"`
	Tokens   int64  `json:"tokens"`
}

// UsageByHour 返回最近 hours 小时（含当前小时）按小时聚合，缺失补零。
func UsageByHour(db *sql.DB, hours int) ([]UsageHourPoint, error) {
	return UsageByHourFor(db, hours, -1)
}

// UsageByHourFor 同 UsageByHour；ownerID >= 0 时只统计该用户的日志。
func UsageByHourFor(db *sql.DB, hours int, ownerID int64) ([]UsageHourPoint, error) {
	if hours <= 0 {
		hours = 24
	}
	now := time.Now()
	start := now.Add(time.Duration(-(hours - 1)) * time.Hour)
	startHour := time.Date(start.Year(), start.Month(), start.Day(), start.Hour(), 0, 0, 0, start.Location())
	q := `
		SELECT hour_key AS hr, COUNT(*), SUM(total_tokens)
		FROM request_logs WHERE created_at >= ?`
	args := []any{startHour.Unix()}
	if ownerID >= 0 {
		q += ` AND user_id = ?`
		args = append(args, ownerID)
	}
	q += ` GROUP BY hour_key`
	rows, err := db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	m := map[string]UsageHourPoint{}
	for rows.Next() {
		var hr string
		var req, tok sql.NullInt64
		if err := rows.Scan(&hr, &req, &tok); err != nil {
			return nil, err
		}
		m[hr] = UsageHourPoint{Requests: req.Int64, Tokens: tok.Int64}
	}
	out := make([]UsageHourPoint, 0, hours)
	for i := 0; i < hours; i++ {
		t := startHour.Add(time.Duration(i) * time.Hour)
		p := m[t.Format("2006-01-02 15")]
		p.Hour = t.Format("15:00")
		out = append(out, p)
	}
	return out, rows.Err()
}

// UsagePoint 按天聚合的用量。
type UsagePoint struct {
	Date         string `json:"date"` // YYYY-MM-DD
	Requests     int64  `json:"requests"`
	Success      int64  `json:"success"`
	Errors       int64  `json:"errors"`
	TotalTokens  int64  `json:"total_tokens"`
	PromptTokens int64  `json:"prompt_tokens"`
}

// UsageModelPoint 每日×模型用量（用于仪表盘堆叠占比图）。
type UsageModelPoint struct {
	Date     string `json:"date"` // YYYY-MM-DD
	Model    string `json:"model"`
	Requests int64  `json:"requests"`
	Tokens   int64  `json:"tokens"`
}

// UsageModelByDay 返回最近 days 天按「日期 × 模型」拆分的用量，按日期升序、模型名升序。
func UsageModelByDay(db *sql.DB, days int) ([]UsageModelPoint, error) {
	return UsageModelByDayFor(db, days, -1)
}

// UsageModelByDayFor 同 UsageModelByDay；ownerID >= 0 时只统计该用户的日志。
func UsageModelByDayFor(db *sql.DB, days int, ownerID int64) ([]UsageModelPoint, error) {
	if days <= 0 {
		days = 7
	}
	q := `
		SELECT day_key AS day,
			COALESCE(display_model, 'unknown'),
			COUNT(*), SUM(total_tokens)
		FROM request_logs
		WHERE created_at >= ?`
	args := []any{unixDayStart(days - 1)}
	if ownerID >= 0 {
		q += ` AND user_id = ?`
		args = append(args, ownerID)
	}
	q += `
		GROUP BY day_key, display_model
		ORDER BY day_key ASC, display_model ASC`
	rows, err := db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []UsageModelPoint{}
	for rows.Next() {
		var p UsageModelPoint
		var reqs, tok sql.NullInt64
		if err := rows.Scan(&p.Date, &p.Model, &reqs, &tok); err != nil {
			return nil, err
		}
		p.Requests, p.Tokens = reqs.Int64, tok.Int64
		out = append(out, p)
	}
	return out, rows.Err()
}

// UsageByDay 返回最近 days 天（含今天）每天聚合，不足的日期补零。
func UsageByDay(db *sql.DB, days int) ([]UsagePoint, error) {
	return UsageByDayFor(db, days, -1)
}

// UsageByDayFor 同 UsageByDay；ownerID >= 0 时只统计该用户的日志。
func UsageByDayFor(db *sql.DB, days int, ownerID int64) ([]UsagePoint, error) {
	if days <= 0 {
		days = 7
	}
	q := `
		SELECT day_key AS day,
			COUNT(*),
			SUM(CASE WHEN status='success' THEN 1 ELSE 0 END),
			SUM(CASE WHEN status!='success' THEN 1 ELSE 0 END),
			SUM(total_tokens),
			SUM(prompt_tokens)
		FROM request_logs
		WHERE created_at >= ?`
	args := []any{unixDayStart(days - 1)}
	if ownerID >= 0 {
		q += ` AND user_id = ?`
		args = append(args, ownerID)
	}
	q += `
		GROUP BY day_key
		ORDER BY day_key ASC`
	rows, err := db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	m := map[string]UsagePoint{}
	for rows.Next() {
		var p UsagePoint
		var req, suc, errs, tok, ptok sql.NullInt64
		if err := rows.Scan(&p.Date, &req, &suc, &errs, &tok, &ptok); err != nil {
			return nil, err
		}
		p.Requests, p.Success, p.Errors, p.TotalTokens, p.PromptTokens = req.Int64, suc.Int64, errs.Int64, tok.Int64, ptok.Int64
		m[p.Date] = p
	}
	// 补齐缺日期
	out := make([]UsagePoint, 0, days)
	now := time.Now()
	for i := days - 1; i >= 0; i-- {
		d := now.AddDate(0, 0, -i).Format("2006-01-02")
		if p, ok := m[d]; ok {
			out = append(out, p)
		} else {
			out = append(out, UsagePoint{Date: d})
		}
	}
	return out, rows.Err()
}

// UsageSummary 汇总统计。
type UsageSummary struct {
	TotalRequests    int64 `json:"total_requests"`
	Success          int64 `json:"success"`
	Errors           int64 `json:"errors"`
	TotalTokens      int64 `json:"total_tokens"`
	PromptTokens     int64 `json:"prompt_tokens"`
	CompletionTokens int64 `json:"completion_tokens"`
}

// UsageSummaryRange 返回 [from,to] 区间汇总；from<=0 则统计全部。
func UsageSummaryRange(db *sql.DB, from int64) (UsageSummary, error) {
	return UsageSummaryRangeFor(db, from, -1)
}

// UsageSummaryRangeFor 同 UsageSummaryRange；ownerID >= 0 时只统计该用户的日志。
func UsageSummaryRangeFor(db *sql.DB, from, ownerID int64) (UsageSummary, error) {
	var s UsageSummary
	q := `
		SELECT COUNT(*),
			SUM(CASE WHEN status='success' THEN 1 ELSE 0 END),
			SUM(CASE WHEN status!='success' THEN 1 ELSE 0 END),
			SUM(total_tokens),
			SUM(prompt_tokens),
			SUM(completion_tokens)
		FROM request_logs`
	args := []any{}
	clauses := []string{}
	if from > 0 {
		clauses = append(clauses, "created_at >= ?")
		args = append(args, from)
	}
	if ownerID >= 0 {
		clauses = append(clauses, "user_id = ?")
		args = append(args, ownerID)
	}
	if len(clauses) > 0 {
		q += ` WHERE ` + strings.Join(clauses, " AND ")
	}
	// 无日志时 SUM 返回 NULL，需用 Null 类型承接
	var req, suc, errs, tok, ptok, ctok sql.NullInt64
	err := db.QueryRow(q, args...).Scan(&req, &suc, &errs, &tok, &ptok, &ctok)
	if err != nil && err != sql.ErrNoRows {
		return s, err
	}
	s.TotalRequests, s.Success, s.Errors = req.Int64, suc.Int64, errs.Int64
	s.TotalTokens, s.PromptTokens, s.CompletionTokens = tok.Int64, ptok.Int64, ctok.Int64
	return s, nil
}

// ModelUsage 单模型在区间内的聚合。
type ModelUsage struct {
	Model          string `json:"model"`
	Requests       int64  `json:"requests"`
	TotalTokens    int64  `json:"total_tokens"`
	PromptTokens   int64  `json:"prompt_tokens"`
	CompletionToks int64  `json:"completion_tokens"`
}

// UsageByModel 按模型聚合区间 [from,to) 的用量，返回各模型降序。
func UsageByModel(db *sql.DB, from, to int64) ([]ModelUsage, error) {
	return UsageByModelFor(db, from, to, -1)
}

// UsageByModelFor 同 UsageByModel；ownerID >= 0 时只统计该用户的日志。
func UsageByModelFor(db *sql.DB, from, to, ownerID int64) ([]ModelUsage, error) {
	args := []any{}
	q := `
		SELECT display_model,
			COUNT(*),
			SUM(CASE WHEN status='success' THEN total_tokens ELSE 0 END),
			SUM(CASE WHEN status='success' THEN prompt_tokens ELSE 0 END),
			SUM(CASE WHEN status='success' THEN completion_tokens ELSE 0 END)
		FROM request_logs WHERE 1=1`
	if from > 0 {
		q += ` AND created_at >= ?`
		args = append(args, from)
	}
	if to > 0 {
		q += ` AND created_at < ?`
		args = append(args, to)
	}
	if ownerID >= 0 {
		q += ` AND user_id = ?`
		args = append(args, ownerID)
	}
	q += ` GROUP BY display_model ORDER BY SUM(CASE WHEN status='success' THEN total_tokens ELSE 0 END) DESC`

	rows, err := db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ModelUsage
	for rows.Next() {
		var m ModelUsage
		var req, tok, ptok, ctok sql.NullInt64
		if err := rows.Scan(&m.Model, &req, &tok, &ptok, &ctok); err != nil {
			return nil, err
		}
		m.Requests, m.TotalTokens = req.Int64, tok.Int64
		m.PromptTokens, m.CompletionToks = ptok.Int64, ctok.Int64
		out = append(out, m)
	}
	return out, rows.Err()
}

// ChannelDayStats 各渠道当日请求/错误数（用于健康卡片）。
type ChannelDayStats struct {
	ChannelID int64  `json:"channel_id"`
	Name      string `json:"name"`
	Health    string `json:"health"`
	TodayReq  int64  `json:"today_requests"`
	TodayErr  int64  `json:"today_errors"`
}

// ChannelStatsToday 返回各渠道今日请求统计（含未发生请求的渠道）。
func ChannelStatsToday(db *sql.DB) ([]ChannelDayStats, error) {
	return ChannelStatsTodayFor(db, -1)
}

// ChannelStatsTodayFor 同 ChannelStatsToday；ownerID >= 0 时只统计该用户的渠道与请求。
func ChannelStatsTodayFor(db *sql.DB, ownerID int64) ([]ChannelDayStats, error) {
	q := `
		SELECT ch.id, ch.name, ch.health_state,
			SUM(CASE WHEN lg.created_at >= ? THEN 1 ELSE 0 END),
			SUM(CASE WHEN lg.created_at >= ? AND lg.status != 'success' THEN 1 ELSE 0 END)
		FROM channels ch
		LEFT JOIN request_logs lg ON lg.channel_id = ch.id`
	args := []any{dayStart(), dayStart()}
	if ownerID >= 0 {
		q += ` AND lg.user_id = ? WHERE ch.user_id = ?`
		args = append(args, ownerID, ownerID)
	}
	q += `
		GROUP BY ch.id
		ORDER BY ch.id ASC`
	rows, err := db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ChannelDayStats
	for rows.Next() {
		var s ChannelDayStats
		var req, errs sql.NullInt64
		if err := rows.Scan(&s.ChannelID, &s.Name, &s.Health, &req, &errs); err != nil {
			return nil, err
		}
		s.TodayReq, s.TodayErr = req.Int64, errs.Int64
		out = append(out, s)
	}
	return out, rows.Err()
}

// DeleteOldLogs 删除创建时间早于 cutoff 的请求日志，返回删除条数（日志保留清理任务）。
func DeleteOldLogs(db *sql.DB, cutoff int64) (int64, error) {
	res, err := db.Exec(`DELETE FROM request_logs WHERE created_at < ?`, cutoff)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// PruneOldErrorDetails 分批清空创建时间早于 cutoff 的历史日志 error_detail（保留日志行与其他字段）。
// 每批单独 UPDATE，避免长事务长时间占用 SQLite 写锁；返回清空的详情条数。
func PruneOldErrorDetails(db *sql.DB, cutoff int64, batchSize int) (int64, error) {
	if batchSize <= 0 {
		batchSize = 500
	}
	var total int64
	for {
		res, err := db.Exec(`
			UPDATE request_logs SET error_detail=''
			WHERE id IN (
				SELECT id FROM request_logs
				WHERE created_at < ? AND error_detail <> ''
				ORDER BY id LIMIT ?
			)`, cutoff, batchSize)
		if err != nil {
			return total, err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return total, err
		}
		total += n
		if n < int64(batchSize) {
			return total, nil
		}
	}
}

// CheckpointWAL 在清理/裁剪真正修改数据后截断 WAL 文件，回收磁盘空间。
func CheckpointWAL(db *sql.DB) error {
	var busy, logFrames, checkpointed int
	return db.QueryRow(`PRAGMA wal_checkpoint(TRUNCATE)`).Scan(&busy, &logFrames, &checkpointed)
}

// RecentFailures 最近 N 条失败日志。
func RecentFailures(db *sql.DB, n int) ([]*models.RequestLog, error) {
	return RecentFailuresFor(db, n, -1)
}

// RecentFailuresFor 同 RecentFailures；ownerID >= 0 时只返回该用户的失败日志。
func RecentFailuresFor(db *sql.DB, n int, ownerID int64) ([]*models.RequestLog, error) {
	if n <= 0 || n > 50 {
		n = 10
	}
	q := `SELECT ` + queryLogSelect + ` FROM ` + logFromJoins + `
		WHERE lg.status != 'success'`
	args := []any{}
	if ownerID >= 0 {
		q += ` AND lg.user_id = ?`
		args = append(args, ownerID)
	}
	q += ` ORDER BY lg.id DESC LIMIT ?`
	args = append(args, n)
	rows, err := db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*models.RequestLog
	for rows.Next() {
		l := &models.RequestLog{}
		if err := rows.Scan(&l.ID, &l.UserID, &l.UserEmail, &l.DisplayModel, &l.ChannelID, &l.KeyID, &l.ChannelName, &l.UpstreamModel,
			&l.PromptTokens, &l.CompletionTokens, &l.TotalTokens, &l.LatencyMS,
			&l.Status, &l.ErrorCode, &l.ErrorDetail, &l.UpstreamStatus, &l.Stream, &l.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// dayStart 返回今天 0 点的 unix 秒（本地时区）。
func dayStart() int64 {
	now := time.Now()
	return time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location()).Unix()
}

// unixDayStart 返回 N 天前 0 点的 unix 秒。
func unixDayStart(n int) int64 {
	now := time.Now().AddDate(0, 0, -n)
	return time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location()).Unix()
}
