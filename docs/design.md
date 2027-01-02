# LLMSTACK 设计文档

> LLM 套餐聚合网关：把多个上游大模型套餐聚合成一个 OpenAI 兼容接口，支持多用户、共享渠道/模型路由/上游 Key 池与每用户隔离的网关令牌/请求日志。

- 后端：Go + Gin
- 前端：Vue 3 + Vite + TypeScript + Element Plus
- 部署：单容器（后端 + 前端静态文件打成一个镜像），docker-compose 一键起，SQLite 单库

## 1. 定位与目标

### 核心目标
- 把多个「上游套餐」（渠道）统一聚合成一个 OpenAI 兼容的网关接口
- 模型名聚合：对外一个模型名可映射到多个上游渠道，自动路由与故障转移
- 可用性优先：主用渠道失败自动切换备用渠道，对调用方透明
- 多用户：邮箱验证码注册 + 邮箱密码登录（bcrypt 哈希、服务端会话 Cookie）；渠道、模型路由与上游 Key 池全局共享，所有登录用户均可管理并同步；Key 的明文/测试/修改/删除仅限录入者，网关令牌与请求日志按 `user_id` 隔离；管理员仍可用 `admin_token` / 管理员会话管理平台
- 共享 Key 池：所有用户录入的上游 Key 合并为渠道级共享池，网关在池内按权重轮换并故障转移；Key 元数据所有人可见，明文/测试/修改/删除仅限 Key 所有者

### 非目标（当前明确不做）
- 计费/充值/账单（请求日志只保留 token 用量，用于可观测性）
- 其他上游协议适配器（Claude/Gemini 原生协议）— 预留扩展点，目前仅 OpenAI 兼容适配器（含 Deepgram 兼容音频入口）
- 高可用多实例 / 分布式（单机社区版，SQLite）

## 2. 整体架构

```
你的工具/客户端 ──OpenAI协议(SSE)──▶ LLMSTACK (单个容器)
                                       │
              ┌────────────────────────┼─────────────────────────┐
              │  gateway  /v1/*        │  router 路由与故障转移  │
              │  鉴权/限流/SSE         │  model_routes → channels│
              └────────────────────────┴─────────────────────────┘
                                       │
                     OpenAI 兼容适配器 │
                                       ▼
                    [渠道A: 套餐1] [渠道B: 套餐2] [渠道C: 套餐3]
                        (各渠道有多 Key 池，权重轮换)

LLMSTACK 内部还提供 /api/admin/* 管理 API + Vue 管理后台(静态资源由同一进程托管)
```

## 3. 技术栈

 | 层       | 选型                                                                                                        |
 | ---      | ---                                                                                                         |
 | 后端     | Go 1.22+、Gin、`database/sql`（标准库原生 SQL）+ sqlite（modernc 纯 Go 驱动，免 CGO）、SSE 手写             |
 | 数据库   | SQLite（WAL 模式 + busy_timeout）；**全部走原生 SQL，不用 ORM**，DDL 由内嵌迁移脚本管理（启动时按版本执行） |
 | Key 加密 | AES-256-GCM，种子存 `settings` 表，可用环境变量覆盖                                                         |
 | 前端     | Vue 3 + Vite + TypeScript + Element Plus + ECharts + Pinia + Vue Router                                     |
 | 部署     | 单 Dockerfile 多阶段构建（前端产物 embed 进 Go 二进制或同一镜像 Nginx 托管），docker-compose 挂数据卷       |
 | 配置     | `config.yaml`（根目录，`-config` 可指定路径）：监听地址、SQLite 路径、管理员令牌、加密种子等（示例见 `config.example.yaml`） |

## 4. 目录结构

```
llmstack/
├── cmd/server/main.go          # 入口：HTTP server、路由挂载、启动任务
├── internal/
│   ├── models/                 # 表结构对应的 Go struct（不含数据库逻辑）
│   ├── store/                  # 数据访问层（database/sql + 原生 SQL 查询/事务）
│   │   └── migrations/         # 内嵌 SQL 迁移脚本（按版本号执行）
│   ├── adapter/                # 上游协议适配层（现仅 openai 兼容，接口化便于扩展）
│   │   ├── adapt.go            # Adapter 接口 + 注册
│   │   └── openai/             # chat/completions/embeddings 兼容实现
│   ├── router/                 # 核心：模型路由选择、健康状态、故障转移
│   ├── gateway/                # /v1/* 开放网关：鉴权、限流、转发、SSE
│   ├── apiv1/                  # /api/admin/* 管理端
│   └── web/                    # 内嵌前端静态资源
├── web/                        # Vue 前端源码
├── docs/design.md              # 本文档
└── docker-compose.yml
```

## 5. 数据模型（SQLite）

### gateway_tokens（全局网关消费令牌）
 | 字段                         | 类型   | 说明                                                        |
 | ---                          | ---    | ---                                                         |
 | id                           | int    | PK                                                          |
 | name                         | string | 令牌名称（供管理员辨认）                                    |
 | token_hash / token_enc       | string | 网关消费令牌（sha256 鉴权 / AES 密文回显）                  |
 | enabled                      | bool   | 是否启用                                                    |
 | expires_at                   | int    | 过期时间（0 = 永不过期）                                    |
 | last_used_at                 | int    | 最近使用时间                                                |
 | created_at                   | int    | 创建时间                                                    |

> 令牌带有 `user_id` 归属：管理员/遗留数据为 0（或在配置管理员后回填给管理员），普通用户只能管理自己的令牌；网关使用共享渠道、共享路由与共享上游 Key 池，请求日志按令牌归属用户记录。

### admin_sessions（管理员登录会话，库内只存哈希）
 | 字段                    | 类型   | 说明                                        |
 | ---                     | ---    | ---                                         |
 | id                      | int    | PK                                          |
 | token_hash              | string | 随机会话令牌的 sha256                       |
 | created_at / expires_at | time   | 创建 / 过期（后台每小时清理，可服务端吊销） |

### channels（渠道 = 一个上游套餐）
 | 字段         | 类型   | 说明                                   |
 | ---          | ---    | ---                                    |
 | id           | int    | PK                                     |
 | name         | string | 渠道名，如 “DeepSeek 官方”             |
 | base_url     | string | 上游 base url                          |
 | adapter      | string | 协议类型，现固定 `openai`              |
 | priority     | int    | 路由优先级，越小越优先                 |
 | weight       | int    | 同优先级时的加权随机权重               |
 | timeout_ms   | int    | 单请求超时                             |
 | enabled      | bool   | 是否参与路由                           |
 | health_state | string | healthy / cooldown（连续失败自动冻结） |
 | note         | string | 备注                                   |

### channel_keys（一个渠道挂多个 Key）
 | 字段         | 类型 | 说明                            |
 | ---          | ---  | ---                             |
 | id           | int  | PK                              |
 | channel_id   | int  | FK → channels                   |
 | api_key_enc  | blob | AES-256-GCM 加密的 SK           |
 | ak_enc       | blob | AES-256-GCM 加密的 AK（可空）   |
 | secret_split | int  | 1 = AK/SK 已分开存；0 = 旧版合并 "AK:SK"（读取时按首个冒号拆分） |
 | enabled      | bool | 是否参与使用                    |
 | weight       | int  | 池内轮换权重                    |
 | last_used_at | time | 最近使用时间                    |

> Key 池全量可见，每条 Key 记录录入者；渠道下的所有启用 Key 合并为共享池，网关对任意调用用户均可在池内路由，Key 的明文/测试/修改/删除仅限录入者。
> 录入接口同时接受 `sk` + 可选 `ak`，以及旧版 `key`（`AK:SK` 或纯 SK）；启动时把 `secret_split=0`
> 的历史行幂等拆分回填，读取侧保留拆分回退，回填未完成也不影响取值。

### model_routes（对外模型名 → 渠道映射）
 | 字段           | 类型   | 说明                           |
 | ---            | ---    | ---                            |
 | id             | int    | PK                             |
 | display_name   | string | 对外模型名，如 `deepseek-chat` |
 | channel_id     | int    | FK → channels                  |
 | upstream_model | string | 上游真实模型名                 |
 | priority       | int    | 该映射在模型内的优先级         |
 | weight         | int    | 同优先级加权随机               |
 | enabled        | bool   | 是否参与路由                   |

> 索引：`(display_name)`；一个对外模型名可有 N 条映射记录（=N 个备用渠道）。

### request_logs（每次转发记录）
 | 字段                                             | 类型   | 说明                                           |
 | ---                                              | ---    | ---                                            |
 | id                                               | int    | PK                                             |
 | user_id                                          | int    | 令牌归属用户 id（0 = 管理员/遗留）              |
 | display_model                                    | string | 对外模型名                                     |
 | channel_id / key_id                              | int    | 实际使用的渠道与 Key                           |
 | upstream_model                                   | string | 上游真实模型                                   |
 | prompt_tokens / completion_tokens / total_tokens | int    | 用量（转发的响应里解析，流式按 finish 后上报） |
 | latency_ms                                       | int    | 总耗时（含重试）                               |
 | status                                           | string | success / error                                |
 | error_code                                       | string | 失败原因摘要（timeout / 429 / 5xx / auth_failed / stream_interrupted…） |
 | error_detail                                     | string | 脱敏后的完整错误详情（上游非 2xx 响应体、路由/网络/流中断上下文；上限可配置，默认 64KB，超限保留前部并标注截断） |
 | upstream_status                                  | int    | 上游/网关错误对应的 HTTP 状态码（无则 0）      |
 | stream                                           | bool   | 是否流式请求                                   |
 | created_at                                       | time   | 索引：`(created_at)`、`(display_model)`        |

> 写入策略：请求日志**批量异步落盘**（内存缓冲 + 定时/定量 flush + WAL），避免高频写阻塞网关请求；建库时启用 `PRAGMA journal_mode=WAL`、`PRAGMA busy_timeout=5000` 缓解写锁竞争。
> 错误详情：`error_detail` 在落库前统一脱敏（Authorization/Cookie/API key/token/password/URL userinfo → `[REDACTED]`），二进制响应体仅记录大小占位；存储上限由 settings `log_error_detail_max_bytes` 控制（默认 65536 字节，允许 256–65536，非法值回退默认），超过上限时保留 UTF-8 安全前缀并追加 `[truncated: ...]` 标记。迁移 `032_log_error_detail.sql` 为旧库补列，历史记录默认空/0；`033_log_error_detail_prune_index.sql` 为老旧详情裁剪补部分索引。
>
> 保留与裁剪策略：后台 `puller` 在启动时执行一次并在之后每小时执行日志维护：
> - `log_retain_days`（默认 30，0 = 保留不删）：删除早于该天数的整条 `request_logs` 记录。
> - `log_error_detail_retain_days`（默认 7，0 = 禁用详情裁剪）：对早于该天数但仍保留的历史日志，只清空 `error_detail`（保留日志行、`error_code`、`upstream_status` 等所有其他字段）；按 500 条一批更新，避免长事务占用 SQLite 写锁。
> - 仅当本轮确实删除日志或裁剪详情时执行 `PRAGMA wal_checkpoint(TRUNCATE)` 回收 WAL 空间，避免每轮做重操作；日志输出删除条数、裁剪条数与 DB 文件大小。

### settings（全局配置 KV）
 | 字段  | 类型   | 说明                                                        |
 | ---   | ---    | ---                                                         |
 | key   | string | 如 `encrypt_seed`、`default_timeout_ms`、`admin_token_hash` |
 | value | string | 值                                                          |

## 6. 路由与故障转移（核心流程）

### 路由选择
1. 网关收到 `chat/completions`，取出 `model` 字段
2. 查 `model_routes[display_name]` 中 `enabled` 且渠道 `health_state=healthy` 的候选
3. 按 `priority` 升序分组；同组内按 `weight` 加权随机选渠道
4. 该渠道内再按 `channel_keys` 的 `weight` 加权随机选一个 Key
5. 无可用候选 → 返回 404 `model_not_found`

### 故障转移
- 触发条件：网络错误、连接超时、上游 5xx、429、以及可解析的错误响应
- 动作：将该渠道标记为失败候选，记录日志，**立即重试下一个候选渠道**，最多 N 次（默认 3）
- 429 附加动作：对应 Key 权重临时降低（惩罚期）
- 连续失败达到阈值（默认 6 次 / 30s 窗口）→ 渠道进入 `cooldown`，不再参与路由；由后台探活任务周期性调用该渠道任一模型的轻量请求，成功后自动恢复 `healthy`

### 自动恢复（冷却到期后半开探测）
- 冷却/拒权不是永久拉黑：到期后自动重新参与选路，并由后台 `puller` 主动探测恢复：
  - **渠道**：每 15s 检查 `health_state='cooldown' AND cooldown_until <= now` 的渠道，用真实 chat 最小请求探活；成功清内存熔断 + 写回 `healthy`，失败按 `circuit_probe_backoff_s`（默认 10s）指数退避，上限 `circuit_probe_max_backoff_s`（默认 300s）。
  - **Key**：每 5s 探测到期的冷却 Key（每轮最多 4 个，失败按 5s 起指数退避、上限 5 分钟，带 ±20% 抖动）；成功清内存冷却与持久化 `quota_exhausted` 标记，恢复参与选路。
  - **Key + 模型拒权**（如 403 `access_denied`）：到期后按 30s 间隔后台探测，成功清除；失败按指数退避重排，上限 5 分钟。
  - **渠道 + 模型拒权**（如 `ModelProtocolUnsupported` 400）：默认拒权 5 分钟；到期后由后台重新探测，成功清除拒权，失败继续退避（不会永久拒绝，也不会无限高频探测）。
  - **持久化 quota_exhausted**：进程重启后没有内存冷却的 Key 也会被后台按配额探测节流（10s 起指数退避，上限 5 分钟）探测，成功清除持久化标记。
  - **禁用/关闭的渠道或 Key**：视为人工配置，不自动启用；后台探测会清理其内存冷却但保留禁用状态。
- 探测频率保护：渠道探活 15s 一轮、Key/模型探测 5s 一轮且每轮限量 4 个、失败指数退避 + 抖动，避免放大上游请求；正常用户请求仍优先健康候选。

### 流式（SSE）处理
- 转发上游 SSE，透传 `text/event-stream` 数据块
- 中途上游断流/报错：无法无缝续传，向客户端发送标准 `event: error` + `message: xxx` 事件后结束；该请求计为失败并覆盖日志
- 首个字节发出后不做渠道切换（避免客户端收到拼接的多路响应）

## 7. API 设计

### 网关 `/{prefix}/v1/*`（prefix 可配，默认 `/`）
 | 方法 | 路径                   | 说明                             |
 | ---  | ---                    | ---                              |
 | POST | `/v1/chat/completions` | 对话补全，支持 `stream=true` SSE |
 | POST | `/v1/completions`      | 文本补全                         |
 | POST | `/v1/embeddings`       | 向量化                           |
 | GET  | `/v1/models`           | 返回所有 enabled 的对外模型名    |

鉴权：`Authorization: Bearer sk-xxx`（对 `gateway_tokens.token_hash` 校验）；
所有令牌共享同一 Key 池，无可用候选时返回 404 `model_not_found`。

### 管理端 `/api/admin/*`
 | 方法    | 路径                           | 说明                                           |
 | ---     | ---                            | ---                                            |
 | CRUD    | `/api/admin/channels`          | 渠道管理，含 `POST /:id/test`（测试连通性）    |
 | CRUD    | `/api/admin/channels/:id/keys` | 渠道 Key 池（全局共享）                        |
 | CRUD    | `/api/admin/model-routes`      | 模型路由映射                                   |
 | CRUD    | `/api/admin/tokens`            | 全局网关令牌（创建/回显/轮换/启停/删除）       |
 | GET     | `/api/admin/logs` `/logs/count`| 请求日志（时间/模型/渠道/状态筛选 + 分页）；管理员全局视图并可用 `user_id`/`email` 筛选，普通用户仅本人 |
 | GET     | `/api/admin/logs/usage/*`      | 聚合统计（按天/模型/渠道）                     |
 | GET/PUT | `/api/admin/settings`          | 全局设置（超时、熔断、拉取等）                 |

### 认证 API `/api/auth/*`
 | 方法 | 路径 | 说明 |
 | --- | --- | --- |
 | POST | `/api/auth/send-code` | 发送 6 位注册验证码（10 分钟有效，60 秒冷却）；重复邮箱 409；SMTP 未配置 503 |
 | POST | `/api/auth/register` | 邮箱+验证码+密码注册，201 返回 user 并设置会话 Cookie；验证码错误/过期 400；重复 409 |
 | POST | `/api/auth/login` | 登录，200 返回 user 并轮换会话；失败 401 统一错误 |
 | POST | `/api/auth/logout` | 204，撤销会话并清 Cookie |
 | GET | `/api/auth/me` | 已登录 200 user，未登录 401 |

所有 `/api/admin/*` 与业务 API 要求有效用户会话或管理员凭据；跨用户资源访问返回 404。系统设置仅管理员可改。

管理端鉴权：`admin_token`（`config.yaml` 提供 / 留空时首次启动打印）换服务端会话（httpOnly Cookie，可吊销）。

认证接口限流（内存固定窗口，单实例；超限返回 `429 {"error":"too many requests"}` 并带 `Retry-After` 秒数；按规范化邮箱计数、不泄露账号是否存在）：
- `POST /api/auth/login`：按 IP 限制总尝试（默认 20 次/分钟），按邮箱限制失败次数（默认 10 次/分钟，登录成功后清除该邮箱失败计数）；错误响应统一 `invalid email or password`。
- `POST /api/auth/send-code`：按 IP（默认 10 次/15 分钟）、按邮箱（默认 3 次/15 分钟）与按邮箱每日（默认 10 次/天）限流，并保留既有 60 秒重发冷却与验证码 10 分钟/最多 5 次尝试；超限 429。
- `POST /api/auth/register`：按 IP 限流（默认 10 次/15 分钟），超限 429。
- 限流状态仅存内存（并发安全），后台每分钟清理过期条目；阈值可在管理端 Settings（`Auth limit` 分类）热改：`auth_login_ip_per_min`、`auth_login_email_per_min`、`auth_send_code_ip_per_15min`、`auth_send_code_email_per_15min`、`auth_send_code_email_per_day`、`auth_register_ip_per_15min`（`0` 表示关闭该维度）。

## 8. 前端页面

### 管理端（Admin）
 | 页面     | 内容                                                                                |
 | ---      | ---                                                                                 |
 | 登录     | Admin token 登录；会话为 httpOnly Cookie                                             |
 | 仪表盘   | 今日调用量/Token 卡片，近 7/30 天趋势图（ECharts），渠道健康状态，最近失败列表 |
 | 渠道管理 | 渠道表格 + 新增/编辑弹窗（BaseURL、优先级、权重、Key 池批量添加）、测试连接、启停 |
 | 模型路由 | 对外模型名视图，展开显示映射的各渠道与权重，编辑映射                                |
 | API 令牌 | 全局 `sk-` 令牌列表：创建/回显/复制/轮换/启停/删除                                  |
 | 请求日志 | 表格 + 时间/模型/状态筛选 + 分页                                                    |
 | 系统设置 | 默认超时、日志保留天数、熔断/拉取参数等                                             |

## 9. 部署（docker-compose）

```yaml
services:
  llmstack:
    build: .
    network_mode: host          # 直接监听 config.yaml 的 http_addr（默认 :9876）
    volumes:
      - ./config.yaml:/app/config.yaml:ro
      - ./data:/data
    restart: unless-stopped
```

配置全部来自挂载的 `config.yaml`（容器以 `-config /app/config.yaml` 启动，镜像内不打包真实配置）；文件须对容器内 uid 10001 可读（如 `chmod 644 config.yaml`）。改配置后用 `make restart` 生效。

## 10. 实施路线

### Phase 1 —— MVP（先跑通闭环）
1. 项目骨架：`cmd/server` + `internal/*` 分层 + Vue 工程初始化
2. 建库：内嵌迁移脚本建表 + 首次启动初始化（admin token、默认设置、WAL pragma）
3. adapter/openai：非流式 `chat/completions` 转发
4. router：模型路由选择 + Key 池权重 + 失败重试（非流式）
5. gateway：Bearer 鉴权、`/v1/models`，补齐 `completions` / `embeddings`
6. 管理 API：channels / model-routes / logs / usage / settings
7. 前端：登录 + 仪表盘 + 渠道管理 + 模型路由 + 请求日志
8. Dockerfile + docker-compose，`make dev` / `make build`

### Phase 2 —— 增强（已完成）
- SSE 流式转发 + 首事件前故障转移 + 流中断错误事件与渠道失败计数
- 健康探活任务 + cooldown 自动恢复
- 429 惩罚机制、Key 池动态权重与共享池跨用户路由
- 多用户认证、邀请码、管理员审批、共享渠道/路由/Key 池与按用户隔离的令牌/日志

### Phase 3 —— 扩展（按需）
- 上游协议适配器扩展（Anthropic / Gemini）
- 请求日志 Prometheus metrics 导出
- 响应缓存（相同请求 hash 命中）
- Webhook/邮件告警（渠道健康、用量告警）

## 11. 约定与说明
- 请求日志只记录 token 用量，不涉及金额换算
- 日志保留天数可配置，超期清理（后台定时任务）
- API Key 一律加密存储，接口返回一律掩码（`sk-****ab12`）
- 前端只展示统计与配置，不触碰原始密钥
