package store

import (
	"database/sql"

	"llmstack/internal/models"
)

// CountUnownedLegacyRows 统计尚未归属任何用户的遗留业务数据行数。
func CountUnownedLegacyRows(db *sql.DB) (int64, error) {
	var n int64
	q := `SELECT
		(SELECT COUNT(*) FROM channels WHERE user_id=0) +
		(SELECT COUNT(*) FROM channel_keys WHERE user_id=0) +
		(SELECT COUNT(*) FROM model_routes WHERE user_id=0) +
		(SELECT COUNT(*) FROM gateway_tokens WHERE user_id=0)`
	if err := db.QueryRow(q).Scan(&n); err != nil {
		return 0, err
	}
	return n, nil
}

// BackfillLegacyOwner 将 user_id=0 的遗留数据归属回填给指定管理员用户，返回受影响行数。
func BackfillLegacyOwner(db *sql.DB, adminID int64) (int64, error) {
	if adminID <= 0 {
		return 0, nil
	}
	return backfillOwnerTx(db, adminID)
}

func backfillOwnerTx(db *sql.DB, adminID int64) (int64, error) {
	var moved int64
	err := withTx(db, func(tx *sql.Tx) error {
		for _, table := range []string{"channels", "channel_keys", "model_routes", "gateway_tokens"} {
			res, err := tx.Exec(`UPDATE `+table+` SET user_id=? WHERE user_id=0`, adminID)
			if err != nil {
				return err
			}
			n, _ := res.RowsAffected()
			moved += n
		}
		// 请求日志按发起令牌归属回填：user_id=0 且令牌已归属该管理员时补上。
		if _, err := tx.Exec(`UPDATE request_logs SET user_id=? WHERE user_id=0
			AND (key_id IN (SELECT id FROM channel_keys WHERE user_id=?)
			     OR channel_id IN (SELECT id FROM channels WHERE user_id=?))`, adminID, adminID, adminID); err != nil {
			return err
		}
		return nil
	})
	return moved, err
}

// Ensure bootstrap 使用的 models 引用（保留给调用方）。
var _ = models.Now
