-- 030: 清理历史已撤销的邀请码记录
-- 现在撤销邀请码会直接删除记录，不再保留 revoked 状态的记录。

DELETE FROM registration_invites WHERE revoked = 1;
