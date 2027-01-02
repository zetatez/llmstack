# 部署指南

LLMSTACK 是一个**单容器**应用（Go 后端 + 内嵌 Vue 前端），部署极简。推荐 Docker Compose 方式，适合 VPS / NAS / 家宽小主机。

## 一、Docker Compose 部署（推荐）

### 前置条件
- Linux 服务器，已安装 Docker Engine + Compose v2（`docker compose version` 有输出即可）
- git

### 第 1 步：获取代码
```bash
git clone <你的仓库地址> llmstack
cd llmstack
```

### 第 2 步：生成 `config.yaml`
```bash
cp config.example.yaml config.yaml
# 生成随机值并填入 config.yaml：
#   admin_token: $(openssl rand -hex 24)    # 管理后台登录用
#   encrypt_seed: $(openssl rand -hex 32)   # API Key 加密种子；一旦使用请妥善保存
#   admin_password: $(openssl rand -hex 16) # 首次启动创建管理员账户（同时填写 admin_email）
```
```bash
vim config.yaml          # 至少填 admin_token、encrypt_seed、admin_email/admin_password、SMTP 与 proxy
chmod 640 config.yaml && chown root:10001 config.yaml   # 容器内 uid 10001 只读可访问，且不向其他用户开放
```
`config.yaml` 已被 `.gitignore` 忽略，**不要提交到 Git**；若曾经提交或泄露，请立即轮换其中的 SMTP 密码、admin_token、会话密钥等（`encrypt_seed` 更换需重新加密库内 Key）。

配置键：`http_addr`、`db_path`、`admin_token`、`encrypt_seed`、`gateway_prefix`、`log_level`、`tz`、`proxy`、`trusted_proxies`、`session_ttl_hours`、`session_secret`、`cookie_secure`、`admin_email`、`admin_password`、`smtp`、`shutdown_grace`。容器启动命令为 `-config /app/config.yaml`，compose 将 `./config.yaml` 只读挂载到该路径；改完配置后执行 `make restart` 生效。

### 第 3 步：构建并启动
```bash
make docker          # = docker compose up -d --build
# 首次构建较慢（node + go 编译），之后增量很快
```

### 第 4 步：验证
```bash
curl http://<服务器IP>:9876/healthz        # → {"status":"ok"}
curl -o /dev/null -w '%{http_code}\n' http://<服务器IP>:9876/   # → 200（管理后台）
```

### 第 5 步：初始化使用
1. 浏览器打开 `http://<服务器IP>:9876`，用 `config.yaml` 中的 `admin_token` 登录管理后台
2. **Channels**：新建上游渠道（Base URL + 适配器），在渠道下录入上游 API Key
3. **Model Routes**：把对外模型名绑定渠道（也可点 **Sync All Routes** 自动拉取）
4. **API Key**：创建 `sk-` 网关令牌（可建多个供不同客户端使用，支持过期与轮换）
5. 在任意 OpenAI 兼容客户端中配置：
   - **Base URL**: `http://<服务器IP>:9876/v1`
   - **API Key**: 在 **API Key** 页面创建的 `sk-xxx`

> 渠道、模型路由与上游 Key 池为全局共享资源，所有登录用户均可管理并同步；Key 明文/测试/修改/删除仅限录入者，网关令牌与请求日志按用户隔离。

### 多用户认证与遗留数据迁移

- 用户通过 `POST /api/auth/send-code` 获取邮箱 6 位验证码，`POST /api/auth/register` 携带邮箱+验证码+密码完成注册，再以 `POST /api/auth/login` 登录；`POST /api/auth/logout` 与 `GET /api/auth/me` 管理会话。密码用 bcrypt 哈希保存，验证码与会话令牌均只存哈希（验证码 10 分钟有效，最多尝试 5 次），Cookie 为 httpOnly + SameSite=Lax，HTTPS 下带 Secure。
- 发送验证码需在 `config.yaml` 配置 `smtp.host`、`smtp.port`、`smtp.username`、`smtp.password`、`smtp.from`、`smtp.tls`（465 端口为隐式 TLS，其余默认 STARTTLS；未配置时发送接口返回 503）。
- 配置 `admin_email` + `admin_password`（也可用环境变量 `LLMSTACK_ADMIN_EMAIL` / `LLMSTACK_ADMIN_PASSWORD`）后，首次启动会创建管理员账户（密码只存哈希）并将旧单用户数据（渠道、Key、路由、网关令牌、日志）归属回填给该管理员；管理员已存在时不会覆盖其密码。代码在 YAML 未提供这两项时内置回退默认值 `admin` / `AAaa00__`（生产环境务必在 `config.yaml` 里改成强随机密码）；示例模板默认两项留空，此时不创建管理员，旧数据保持 `user_id=0`。渠道、路由与共享 Key 池对所有登录用户可见；Key 明文/测试/修改/删除仅限录入用户或管理员，管理员可代为管理任意用户的 Key。
- 可选环境变量：`LLMSTACK_DB_PATH`、`LLMSTACK_SESSION_SECRET`（会话令牌 HMAC 密钥）、`LLMSTACK_SESSION_TTL_HOURS`（会话有效期，默认 720）、`LLMSTACK_COOKIE_SECURE`（true/false）。

## 二、常用运维

| 操作 | 命令 |
|---|---|
| 查看状态 | `docker compose ps` / `docker compose logs -f --tail=100` |
| 停止 | `make down` |
| 升级（拉代码后重建） | `git pull && make docker` |
| 手动重启 / 改完 config.yaml 后生效 | `make restart` |

### 数据备份（重要）
所有数据都在宿主机 `./data/llmstack.db`（SQLite 单文件，WAL 模式）。
**不要在运行中直接 `cp` 单个 `llmstack.db`**：WAL 模式下最近的提交可能仍在 `-wal` 中，单拷主文件会丢失数据或得到不一致快照。推荐：

```bash
# 冷备份（最稳妥）：先停服务，再复制整组数据库文件
make down
mkdir -p ~/llmstack-backups
cp -a data/llmstack.db* ~/llmstack-backups/llmstack-$(date +%F-%H%M%S)/
make up

# 如果宿主机安装了 sqlite3 CLI，也可在线安全备份（会合并 WAL）：
sqlite3 data/llmstack.db ".backup "$HOME/llmstack-backups/llmstack-$(date +%F-%H%M%S).db""
```

### 自动备份（systemd timer）

仓库自带 `scripts/backup-db.py`：使用 python3 内置 `sqlite3` 的在线 `backup()` API（WAL 模式下无需停服务、不依赖 `sqlite3` CLI），备份完成后执行 `PRAGMA integrity_check`，仅在校验 `ok` 时保留。

```bash
# 手动试跑（参数可省略，默认 /opt/llmstack/data/llmstack.db -> /opt/llmstack/backups）
python3 scripts/backup-db.py \
  --db /opt/llmstack/data/llmstack.db \
  --backup-dir /opt/llmstack/backups \
  --keep-count 14 --keep-days 14
```

- 产物布局：成功备份写入 `<backup-dir>/auto/<时间戳>/llmstack.db`（单文件、回滚日志模式，无 `-wal/-shm` 侧车文件）；`integrity_check` 失败时移到 `<backup-dir>/failed/<时间戳>/` 并返回非零退出码；备份 API 本身失败返回非零且不保留半成品。
- 保留策略：`--keep-count`（默认 14 份）与 `--keep-days`（默认 14 天）取并集保留——新于 N 天或位于最新 N 份内的 `auto/` 备份保留，其余 `auto/` 目录清理。**只清理 `<backup-dir>/auto/` 内的自动备份目录，不会触碰 `<backup-dir>/` 下的手工备份**（如 `20261228-233900-before-deploy/` 等）。
- 日志输出到 stdout，systemd 下自动进入 journal。

裸二进制 / systemd 部署时安装定时任务（每日 03:30，带随机延迟，开机补跑）：

```bash
sudo install -d -m 0755 /opt/llmstack/scripts
sudo install -m 0755 scripts/backup-db.py /opt/llmstack/scripts/backup-db.py
sudo install -d -o llmstack -g llmstack -m 0700 \
  /opt/llmstack/backups/auto /opt/llmstack/backups/failed

sudo cp scripts/llmstack-backup.service /etc/systemd/system/
sudo cp scripts/llmstack-backup.timer   /etc/systemd/system/
sudo systemctl daemon-reload
sudo systemctl enable --now llmstack-backup.timer

# 立即验证一次
sudo systemctl start llmstack-backup.service
systemctl list-timers --all | grep llmstack-backup
journalctl -u llmstack-backup.service --no-pager -n 30
```

`llmstack-backup.service` 以 `llmstack` 用户运行（`ProtectSystem=strict` + `ReadWritePaths=/opt/llmstack/backups`），调用 `/usr/bin/python3 /opt/llmstack/scripts/backup-db.py`。修改定时表达式可编辑 `/etc/systemd/system/llmstack-backup.timer` 后 `systemctl daemon-reload && systemctl restart llmstack-backup.timer`。

### 从备份恢复

```bash
sudo systemctl stop llmstack
# 选用校验通过的备份（auto/ 或 failed/ 以外的可信备份）
sudo -u llmstack cp /opt/llmstack/backups/auto/<时间戳>/llmstack.db /opt/llmstack/data/llmstack.db
# 清理遗留的 WAL/SHM 侧车文件，避免与旧库混用
sudo rm -f /opt/llmstack/data/llmstack.db-wal /opt/llmstack/data/llmstack.db-shm
sudo chown llmstack:llmstack /opt/llmstack/data/llmstack.db
sudo systemctl start llmstack

# 启动前可用 python3 校验：
python3 -c 'import sqlite3,sys; print(sqlite3.connect("file:"+sys.argv[1]+"?mode=ro", uri=True).execute("PRAGMA integrity_check").fetchone()[0])' \
  /opt/llmstack/data/llmstack.db
```

Docker Compose 部署可把上述 timer 的 `ExecStart` 路径对应到挂载的 `./data/llmstack.db` 与 `./backups`；恢复时同样先 `make down`，替换 `data/llmstack.db` 并清理 `-wal/-shm` 后再 `make up`。

> ⚠️ `encrypt_seed` 一旦有数据就不可更换（换了既有渠道 Key 无法解密）；历史库若把种子持久化在 DB 的 `settings` 表里，**备份 DB 即等于备份了种子**。不要只备份 `data/` 而丢失 `config.yaml`。

## 三、可选：Nginx 反向代理 + HTTPS

不想直接暴露 9876 端口时，用 Nginx + Let's Encrypt 挂 HTTPS：

```nginx
server {
    listen 443 ssl;
    server_name llm.example.com;
    ssl_certificate     /etc/letsencrypt/live/llm.example.com/fullchain.pem;
    ssl_certificate_key /etc/letsencrypt/live/llm.example.com/privkey.pem;

    client_max_body_size 16m;

    location / {
        proxy_pass http://127.0.0.1:9876;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        # SSE 流式代理需要关闭缓冲并放宽读超时
        proxy_buffering off;
        proxy_read_timeout 3600s;
    }
}
```
之后客户端 Base URL 改为 `https://llm.example.com/v1`。

> 反代场景请在 `config.yaml` 设置 `trusted_proxies: ["127.0.0.1"]`（或代理地址），以便按真实客户端 IP 统计登录限速；
> 会话 Cookie 的 `Secure` 已识别 `X-Forwarded-Proto: https`。留空时默认不信任 `X-Forwarded-For`。
>
> **公网部署务必启用 HTTPS**：在管理后台 Settings 把 `public_url` 设为 `https://你的域名`，并在 `config.yaml` 设置 `cookie_secure: true`（或确保反代传递 `X-Forwarded-Proto: https`）。明文 HTTP 会暴露登录 Cookie 与网关 API Key。`/healthz` 检查进程存活，`/readyz` 额外检查数据库连通性，可用于负载均衡/监控探针。

### 防火墙
只需放行你实际对外服务的端口（默认映射 `TCP 9876`，或用 Nginx 时只放行 80/443）。

## 四、备选：裸二进制 + systemd（不依赖 Docker）

适合已有机器不想装 Docker 的情况：

```bash
# 在一台有 Go 1.27+ 的机器上构建（或 CI 产物）
sh scripts/build-web.sh && CGO_ENABLED=0 go build -tags embedweb -o llmstack ./cmd/server

# 拷贝二进制到服务器，创建运行用户与目录
sudo useradd -r -s /sbin/nologin llmstack
sudo mkdir -p /opt/llmstack/data && sudo chown -R llmstack:llmstack /opt/llmstack

# systemd 服务 /etc/systemd/system/llmstack.service
[Unit]
Description=llmstack LLM gateway
After=network.target

[Service]
User=llmstack
ExecStart=/opt/llmstack/llmstack -config /opt/llmstack/config.yaml
WorkingDirectory=/opt/llmstack

[Install]
WantedBy=multi-user.target
```

`/opt/llmstack/config.yaml` 参考 `config.example.yaml` 编写（`db_path` 可设为 `/opt/llmstack/data/llmstack.db`，`http_addr` 设为 `:9876`），文件须对运行用户 `llmstack` 可读。

```bash
sudo systemctl daemon-reload && sudo systemctl enable --now llmstack
```

随后按上文「自动备份（systemd timer）」安装 `llmstack-backup.service` / `llmstack-backup.timer`，即可每日自动在线备份并做完整性校验。

## 五、常见问题

| 现象 | 处理 |
|---|---|
| 忘记管理后台令牌 | 看 `docker compose logs` 中首次启动打印的令牌；或改 `config.yaml` 的 `admin_token` 后清空 settings 的 `admin_token_hash`（首次启动种子未变时直接删掉 `data/llmstack.db` 会同时丢所有配置，慎用） |
| 端口被占用 | 改 `config.yaml` 的 `http_addr` 与 compose 的 `ports` 映射保持一致 |
| 容器反复重启/日志报 DB 权限 | entrypoint 会自动 chown `/data`；若用了其余挂载方式，确保运行用户可写 |
| 网关返回 404 | 该模型没有启用且健康的模型路由，先到后台「模型路由 + 渠道状态」检查 |
| 客户端连不上 | 确认防火墙放行、`config.yaml` 的 `gateway_prefix` 是否为默认 `/`（客户端 Base URL 需含 `/v1`） |
