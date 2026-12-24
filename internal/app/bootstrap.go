package app

import (
	"fmt"

	"llmstack/internal/auth"
	"llmstack/internal/models"
	"llmstack/internal/store"
)

// bootstrapAdminAndLegacy 处理多用户迁移：
//   - 配置了 AdminEmail + AdminPassword 时创建/确保管理员账户，并把 user_id=0 的遗留数据归属给它；
//   - 管理员已存在时不覆盖密码哈希（避免每次启动盲目重置）；
//   - 未配置时保持旧数据 user_id=0（普通用户不可见），并打印一次安全提示。
func (a *App) bootstrapAdminAndLegacy() (int64, error) {
	email := a.Cfg.AdminEmail
	password := a.Cfg.AdminPassword
	if email == "" || password == "" {
		n, err := store.CountUnownedLegacyRows(a.DB)
		if err != nil {
			return 0, err
		}
		if n > 0 {
			fmt.Printf("[migration] 发现 %d 条未归属的遗留数据；未配置 admin_email/admin_password，这些数据仅管理员可见，不会暴露给新注册用户\n", n)
		}
		return 0, nil
	}
	u, err := store.GetUserByEmail(a.DB, email)
	if err != nil {
		return 0, err
	}
	if u == nil {
		hash, herr := auth.HashPassword(password)
		if herr != nil {
			return 0, herr
		}
		now := models.Now()
		u = &models.User{Email: email, Name: email, PasswordHash: hash, Status: 1, CreatedAt: now, UpdatedAt: now}
		id, cerr := store.CreateUser(a.DB, u)
		if cerr != nil {
			return 0, cerr
		}
		u.ID = id
		fmt.Printf("[migration] 已创建管理员账户 %s（密码仅以哈希保存）\n", email)
	} else {
		// 已存在：不覆盖密码哈希，仅在禁用时恢复启用，保证迁移后的数据可用。
		if u.Status != 1 {
			u.Status = 1
			if err := store.UpdateUser(a.DB, u); err != nil {
				return 0, err
			}
		}
	}
	moved, err := store.BackfillLegacyOwner(a.DB, u.ID)
	if err != nil {
		return 0, err
	}
	if moved > 0 {
		fmt.Printf("[migration] 已将 %d 条遗留数据归属回填给管理员 %s\n", moved, email)
	}
	return u.ID, nil
}
