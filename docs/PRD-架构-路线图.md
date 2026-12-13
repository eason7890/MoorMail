# MoorMail V2 · 产品需求与技术架构设计（PRD）

> 定位：纯 Web、多账号聚合、单二进制、本地持久化的现代邮件客户端；复刻 Foxmail 核心易用体验；面向 **Docker 单容器** 与 **飞牛 fnOS `.fpk`** 的轻量化自托管方案。
>
> 版本：v2.0 设计稿 ｜ 角色视角：全栈架构师 + 邮件客户端产品经理

---

## 0. 一页纸结论（TL;DR）

- **后端**：Go 1.2x 单二进制，`embed.FS` 内嵌前端，1 个 HTTP 端口，无外置依赖。
- **存储**：单一 `/data` 卷，SQLite（WAL）+ 本地 `.eml` 归档 + 内容寻址附件库（CAS）+ 日志/配置。
- **搜索**：SQLite **FTS5**（首选 `trigram` 分词，零依赖、支持中文子串）；中文体验不足时 P1 接 gojieba 预分词，P2 可选 Bleve。
- **同步**：IMAP `IDLE` 实时推送 + `CONDSTORE/QRESYNC` 增量；SMTP 发信；OAuth2 XOAUTH2 自动刷新。
- **交付**：`Dockerfile`(buildx 多架构) + `docker-compose.yml` + 飞牛 `.fpk` 打包结构。
- **路线图**：P0 核心收发+本地归档 → P1 Foxmail 易用体验 → P2 规则自动化与进阶。

---

## 1. 产品概述

### 1.1 背景与目标
个人/小团队苦于公共邮箱客户端把邮件与凭据留在云端、数据不可控。本产品把「多账号聚合 + 本地永久归档 + 类 Foxmail 的顺手体验」装进一个可自托管的单容器里，一个卷拷走即完整备份。

### 1.2 目标用户
- NAS 玩家（飞牛/群晖/绿联/树莓派）：想在内网私有化邮件。
- 多邮箱重度用户：QQ/163/企业邮/Gmail/Outlook 一处管理。
- 隐私敏感用户：邮件原文、附件、备注全部本地留存。

### 1.3 核心价值
1. **数据自持**：所有邮件原文与附件落盘，云端删信本地仍在。
2. **部署极简**：单二进制 + 单卷 + 单端口，NAS/Docker 一键起。
3. **顺手体验**：三栏、聚合视图、会话聚合、本地备注、附件中心、写信防呆。

### 1.4 非目标（Out of Scope）
- 不做多人协作/共享邮箱/组织权限（单用户或少量本地账号即可）。
- 不内置反垃圾/反病毒引擎（可选接外部）。
- 不做邮件服务器的收件（MTA）能力，只做客户端（IMAP/SMTP）。
- 不追求企业级集群/多副本（明确单实例）。

---

## 2. 部署与架构硬约束 → 落地策略

| 约束 | 落地策略 |
|---|---|
| 单二进制、单端口、无外置 DB | Go 编译期 `embed.FS` 打包前端；SQLite 用纯 Go 驱动（`modernc.org/sqlite`，免 CGO）；不引入 Redis/ES/MySQL |
| 数据目录收敛到单一 `/data` | 所有产物落在 `MOORMAIL_DATA`（默认 `/data`）；Docker 只挂 1 个卷；fpk 升级只替换程序不动 `/data` |
| amd64 + arm64、常驻 <100MB | `CGO_ENABLED=0` 交叉编译；静态二进制；流式解析邮件；同步并发/内存缓冲设上限；GOGC 调优 |
| 内网直连 / 反代 / FN Connect / Tailscale | 支持 `BASE_PATH` 相对路径；SSE 需 `proxy_buffering off`；WebSocket 透传 Upgrade；支持 `X-Forwarded-*` 与 `Secure` Cookie 开关 |
| Docker + fpk 双交付 | 多阶段 Dockerfile + compose；`.fpk` 结构含 manifest + cmd 生命周期脚本 + 向导化端口/数据目录 |

---

## 3. 技术栈选型与架构

### 3.1 选型对比

**后端语言**
| 方案 | 优点 | 缺点 | 结论 |
|---|---|---|---|
| **Go** | 单二进制、跨架构、标准库 IMAP/HTTP 生态成熟（go-imap/go-message/go-mail）、goroutine 适合 IDLE 并发、内存可控 | 语法啰嗦 | ✅ 首选 |
| Rust | 极致内存/性能、Tantivy 原生 | 开发慢、IMAP/MIME 生态弱于 Go、交叉编译链重 | 备选（性能极端场景） |

**嵌入式存储 / 全文检索**
| 方案 | 中文支持 | 依赖/内存 | 结论 |
|---|---|---|---|
| **SQLite + FTS5(trigram)** | 子串匹配，2 字查询退化为扫描但正确 | 纯 Go 驱动、零外部进程 | ✅ MVP 首选 |
| SQLite + FTS5 + **gojieba 预分词** | 词级匹配、2 字可索引 | 需内嵌词典（约 10-30MB），内存 +10~30MB | ✅ P1 增强 |
| Bleve（Go） | 有中文分析器、打分好 | 索引文件多、内存偏高 | P2 可选 |
| Tantivy（Rust） | 强 | 与 Go 单二进制集成成本高 | 不推荐 |

**邮件解析 / 发信**
- 收信：`emersion/go-imap`（支持 IDLE/CONDSTORE）、`emersion/go-message`（MIME/编码）。
- 发信：`wneessen/go-mail`（SSL/STARTTLS/XOAUTH2/附件）。
- 清洗：`microcosm-cc/bluemonday` 后端白名单 + 前端 `DOMPurify` 双保险 + `sandbox` iframe。

### 3.2 推荐架构（单体进程）

```mermaid
flowchart LR
  B[浏览器 / PWA] -->|HTTPS| RP[反代 Nginx/Caddy / FN Connect / Tailscale]
  RP --> APP["Go 单体进程 :8080"]
  subgraph APP
    H[HTTP API + embed.FS 静态资源]
    A[会话鉴权 / TOTP 2FA]
    S[同步引擎: IMAP IDLE/增量]
    M[发信队列: SMTP/OAuth2]
    R[规则引擎]
    F[搜索服务 FTS5]
    H --> A
    H --> F
    H --> M
    S --> R
  end
  APP --> D[(/data 单一卷)]
  D --- D1[(SQLite + FTS5)]
  D --- D2[.eml 归档]
  D --- D3[附件 CAS]
  D --- D4[配置/日志]
```

ASCII 备选：
```
[Browser]--HTTPS-->[ReverseProxy]-->[Go process :8080]
                                     ├─ HTTP API + embed static
                                     ├─ Auth(2FA) / Search(FTS5) / SendQueue
                                     ├─ Sync workers (IMAP IDLE)
                                     └─ Rule engine
                                          │
                                     [ /data ]
                                     ├─ app.db (SQLite+WAL+FTS5)
                                     ├─ eml/  (原始邮件)
                                     ├─ attach/ (hash 去重)
                                     └─ logs/ config/
```

### 3.3 进程内模块划分
- `httpapi`：REST + SSE（新邮件/同步进度）+ 静态资源。
- `auth`：密码(bcrypt/argon2) + TOTP + 会话 Cookie。
- `sync`：每账号一个 worker（goroutine），IMAP 连接池、IDLE 监听、增量游标（UIDVALIDITY+UID/HIGHESTMODSEQ）。
- `send`：发信队列（失败重试、延迟/定时、撤回窗口）。
- `rules`：入库后触发，打标签/归档/已读/待办/Webhook。
- `search`：FTS5 封装 + 查询 DSL。
- `store`：SQLite 访问层（单写连接 + 读连接池）。
- `parser`：MIME 解析、编码解码、cid 内联图、附件抽取。

### 3.4 中文分词最佳实践（单容器/单二进制重点）
1. **MVP：FTS5 `tokenize='trigram'`**
   - 索引时把主题/发件人/正文/备注/附件名写入 FTS 表；trigram 支持任意中文子串（含 2-3 字），无需外部分词器，零依赖。
   - 注意：查询 <3 字符时 FTS5 可能走全表扫描（结果正确、速度尚可，个人邮箱量级可接受）；可用 `LIKE` 作为短词兜底。
2. **P1：gojieba 预分词**
   - 入库前把中文正文切词，空格拼接后写入 FTS5（`tokenize='unicode61'`）；查询同样先切词再 MATCH。词级索引能提升相关度与 2 字词召回。
   - 词典随二进制 `embed`，首次加载约 10-30MB；用单例 + 懒加载控制内存。
3. **P2：Bleve**
   - 需要更强打分/高亮/多字段权重时改用 Bleve（scorch 索引放 `/data/index`），但监控内存预算。
- **统一封装**：`search` 包对外只暴露 `IndexMessage()` / `Search(q, filters)`，底层可替换，避免业务耦合。

### 3.5 内存/性能预算（目标 <100MB 常驻）
- 基线（HTTP+SQLite）≈ 25-40MB；每个活跃 IMAP worker +8-20MB；建议 **活跃同步 worker ≤ 3**，其余排队。
- 邮件正文**流式解析**，单封 buffer 上限（如 1MB 正文 + 附件流式落盘），避免大邮件 OOM。
- 附件**懒抽取**：同步只存原始 `.eml`，附件在首次访问/后台任务时抽取到 CAS。
- 设 `GOGC=50`、`GOMEMLIMIT`（如 90MiB）让运行时主动回收。

### 3.6 可观测
- 结构化日志（access/sync/send）落 `/data/logs`，按天滚动；`/healthz`、`/metrics`（可选 Prometheus 文本）。

---

## 4. 存储与数据设计

### 4.1 `/data` 目录结构（单一卷）
```
/data
├── app.db                # SQLite 主库（WAL 模式）
├── app.db-wal / -shm
├── eml/                  # 原始邮件归档（永久）
│   └── <account_id>/<uidvalidity>/<uid>.eml
├── attach/               # 附件内容寻址存储（CAS，按内容哈希去重）
│   └── ab/cd/<sha256>    # 哈希前 2/2 位分桶
├── index/                # 可选：Bleve/额外索引（P2）
├── config/
│   ├── settings.json     # 全局配置（非敏感）
│   └── secret.key        # 主密钥（若未用环境变量）
└── logs/
    └── app-YYYYMMDD.log
```

### 4.2 SQLite 实践要点
- `PRAGMA journal_mode=WAL; PRAGMA synchronous=NORMAL; PRAGMA busy_timeout=5000;`
- **单写多读**：写用 1 个连接串行化；读用连接池（`SetMaxOpenConns(N)`）。避免 `database is locked`。
- 大批量同步用事务分批（如 200 封/事务）+ 定期 `wal_checkpoint(TRUNCATE)`。
- schema 版本表 `schema_migrations`，启动时自动迁移（只加列/建表，不丢数据）。

### 4.3 核心表结构（SQLite DDL 摘要）
```sql
-- 用户与鉴权
CREATE TABLE users(
  id INTEGER PRIMARY KEY, username TEXT UNIQUE NOT NULL,
  pw_hash TEXT NOT NULL, totp_secret TEXT, created_at INTEGER
);

-- 账号（凭据加密存储）
CREATE TABLE accounts(
  id INTEGER PRIMARY KEY, display_name TEXT, email TEXT NOT NULL,
  auth_type TEXT,                       -- basic | oauth2
  imap_host TEXT, imap_port INTEGER, imap_tls INTEGER,
  smtp_host TEXT, smtp_port INTEGER, smtp_tls INTEGER,
  username TEXT, secret_enc TEXT,       -- AES-GCM 密文
  oauth_access_enc TEXT, oauth_refresh_enc TEXT, oauth_expiry INTEGER,
  proxy TEXT, sync_interval INTEGER, fetch_limit INTEGER,
  sent_folder TEXT, drafts_folder TEXT, trash_folder TEXT, junk_folder TEXT,
  color TEXT, signature_new TEXT, signature_reply TEXT, created_at INTEGER
);

-- 文件夹
CREATE TABLE folders(
  id INTEGER PRIMARY KEY, account_id INTEGER NOT NULL,
  name TEXT, path TEXT, special TEXT,   -- sent|drafts|trash|junk|archive
  uidvalidity INTEGER, uidnext INTEGER, highestmodseq INTEGER,
  unread INTEGER DEFAULT 0, total INTEGER DEFAULT 0, last_synced_at INTEGER,
  UNIQUE(account_id, path)
);

-- 邮件（头 + 索引字段；正文可入 FTS）
CREATE TABLE messages(
  id INTEGER PRIMARY KEY, account_id INTEGER, folder_id INTEGER,
  uid INTEGER, modseq INTEGER, message_id TEXT, thread_id INTEGER,
  subject TEXT, from_name TEXT, from_addr TEXT,
  to_addrs TEXT, cc_addrs TEXT, bcc_addrs TEXT,
  date INTEGER, size INTEGER, flags TEXT,
  has_attach INTEGER DEFAULT 0, snippet TEXT, body_text TEXT,
  raw_path TEXT,                        -- .eml 路径
  seen INTEGER DEFAULT 0, starred INTEGER DEFAULT 0, deleted INTEGER DEFAULT 0,
  created_at INTEGER, UNIQUE(account_id, folder_id, uid)
);
CREATE INDEX idx_msg_list ON messages(account_id, folder_id, date DESC);
CREATE INDEX idx_msg_thread ON messages(thread_id, date);

-- 会话聚合
CREATE TABLE threads(
  id INTEGER PRIMARY KEY, account_id INTEGER,
  root_message_id TEXT, subject_norm TEXT, last_date INTEGER
);

-- 标签 & 关联
CREATE TABLE labels(id INTEGER PRIMARY KEY, name TEXT UNIQUE, color TEXT);
CREATE TABLE message_labels(message_id INTEGER, label_id INTEGER, PRIMARY KEY(message_id,label_id));

-- 本地私有备注（可搜索）
CREATE TABLE notes(message_id INTEGER PRIMARY KEY, body TEXT, updated_at INTEGER);

-- 附件元数据（内容去重存于 attach/，按哈希引用）
CREATE TABLE attachments(
  id INTEGER PRIMARY KEY, message_id INTEGER,
  filename TEXT, content_type TEXT, size INTEGER,
  hash TEXT, path TEXT, is_inline INTEGER DEFAULT 0, cid TEXT
);
CREATE INDEX idx_att_hash ON attachments(hash);
CREATE INDEX idx_att_msg ON attachments(message_id);

-- 联系人
CREATE TABLE contacts(
  id INTEGER PRIMARY KEY, account_id INTEGER,
  name TEXT, email TEXT, phone TEXT, org TEXT, note TEXT, source TEXT, updated_at INTEGER
);

-- 本地规则（条件/动作用 JSON 存，便于扩展）
CREATE TABLE rules(
  id INTEGER PRIMARY KEY, account_id INTEGER DEFAULT 0, name TEXT,
  enabled INTEGER DEFAULT 1, match_json TEXT, actions_json TEXT,
  stop INTEGER DEFAULT 0, created_at INTEGER
);

-- 草稿 / 定时 / 发信队列
CREATE TABLE drafts(
  id INTEGER PRIMARY KEY, account_id INTEGER,
  to_addrs TEXT, cc_addrs TEXT, bcc_addrs TEXT,
  subject TEXT, body_html TEXT, attachments_json TEXT, in_reply_to TEXT,
  scheduled_at INTEGER DEFAULT 0, status INTEGER DEFAULT 0,   -- 0草稿1已发2失败
  retry_count INTEGER DEFAULT 0, last_error TEXT, updated_at INTEGER
);

-- 全局设置
CREATE TABLE settings(k TEXT PRIMARY KEY, v TEXT);

-- 迁移记录
CREATE TABLE schema_migrations(version INTEGER PRIMARY KEY, applied_at INTEGER);
```

### 4.4 全文索引（FTS5，trigram 方案）
```sql
-- 内容外置：rowid = messages.id
CREATE VIRTUAL TABLE mail_fts USING fts5(
  subject, from_text, body, note, attach_names,
  content='', tokenize='trigram'
);
-- 入库后：INSERT INTO mail_fts(rowid, ...) VALUES(msg.id, ...)
-- 更新/删除：先 DELETE FROM mail_fts WHERE rowid=? 再重建
```
- 短词（<3 字符）用 `messages LIKE '%x%'` 兜底或 gojieba 词表匹配。
- P1 切换到 jieba 分词：`tokenize='unicode61'` + 入库前切词拼接。

### 4.5 附件去重与懒加载
- 哈希 `sha256(内容)`；路径 `attach/<h[0:2]>/<h[2:4]>/<h>`；同内容多邮件共享一份。
- 同步阶段**只存 `.eml`**（内含全部附件），附件元数据（名/类型/大小/cid）解析后入表；**字节在首次下载/预览时**抽取到 CAS（懒加载），减少首次同步 IO。
- 引用计数或启动时 GC：扫描 `attachments` 引用集合，清理无引用的 CAS 文件。

### 4.6 原始 `.eml` 归档
- 路径 `/data/eml/<account>/<uidvalidity>/<uid>.eml`；`UIDVALIDITY` 变更时新建子目录避免覆盖。
- 导出：单封导出 `.eml`、批量导出 `.mbox`、整账号打包 ZIP。

---

## 5. 功能需求规格（PRD 细则，MoSCoW）

> 标注：M=MUST(必做) / S=SHOULD(应做) / C=COULD(可做)。每条给验收要点。

### 5.1 多账号接入与同步引擎
- **M｜协议接入**：IMAP/SMTP，SSL/TLS 与 STARTTLS；普通密码/授权码；OAuth2(XOAUTH2) 自动刷新。验收：QQ/163/企业邮/Gmail/Outlook 各成功收发 1 封。
- **M｜增量同步**：`UIDVALIDITY+UID` 游标；支持 `CONDSTORE/QRESYNC` 时按 `HIGHESTMODSEQ` 增量。验收：二次同步不重复拉全量。
- **M｜IDLE 实时推送**：独立 IDLE 连接，断线指数退避重连。验收：外部来信 10s 内列表更新。
- **S｜账号级配置**：同步频率、历史范围（近 N 天/N 封/全部）、并发限流、特殊文件夹映射。验收：不同账号不同频率生效。
- **M｜本地永久归档**：原文 `.eml` + 附件落盘；云端删除后本地仍在。验收：服务器删信后本地可读原文。
- **S｜去重/懒加载/导入导出**：附件哈希去重、大附件懒加载、`.eml/.mbox` 导入导出。

### 5.2 复刻 Foxmail 的三栏体验
- **M｜三栏布局**：左侧聚合入口+账号文件夹树+未读角标；中间分组列表（今天/昨天/本周/更早）+悬停快捷操作；右侧正文预览，支持左右/上下切换与全屏。验收：交互顺畅、无刷新切换。
- **M｜聚合视图**：所有收件箱 / 所有未读 / 星标 / 待办 / 附件中心 常驻侧栏顶部。验收：聚合计数实时准确。
- **S｜键盘快捷键**：j/k 切换、r 回复、e 归档、s 星标、Delete 删除、/ 搜索。验收：不看鼠标可完成主要操作。
- **S｜响应式**：移动端单栏抽屉式。验收：手机浏览器可用。

### 5.3 会话聚合与往来邮件
- **M｜会话聚合**：基于 `Message-ID / In-Reply-To / References` 归并 Thread。验收：同一话题折叠成一条会话。
- **S｜往来邮件**：按联系人聚合全部历史往来。验收：一键查看某联系人的所有邮件。

### 5.4 本地备注 / 标签 / 附件中心
- **M｜本地私有备注**：任意邮件加备注，仅本地可见，参与全文搜索。
- **M｜标签**：自定义标签、多标签、颜色，可筛选。
- **S｜附件中心**：按类型/大小/发件人检索；图片/PDF 在线预览；多附件打包 ZIP 下载。验收：能筛出所有 PDF 并批量下载。

### 5.5 写信效率与防呆
- **M｜富文本/Markdown 编辑**：所见即所得或 Markdown；可切换纯文本。
- **M｜签名**：按账号、区分「新写/回复」自动附带。
- **S｜模板**：常用主题+正文一键插入。
- **S｜联系人自动补全**：从通讯录与历史收件人补全 To/Cc。
- **M｜遗漏附件提醒**：正文出现「附件/见附件/attach」等词但未加附件时提醒。
- **S｜延迟发送/撤回**：发送后 N 秒内可撤回（排队期内取消）。
- **M｜定时发送**：指定时间发送，后台调度。
- **M｜草稿自动保存 + 发信失败队列**：离线自动存草稿；发送失败自动重试（指数退避，上限后进入失败队列人工重发）。

### 5.6 本地自动化规则
- **S｜过滤规则**：按发件人/主题/正文（可选附件名）组合条件，动作：打标签/归档/标已读/设待办/触发 Webhook。跨账号配置。验收：新邮件命中即自动处理并可在日志追溯。

### 5.7 检索、安全与底线
- **M｜全文搜索**：跨账号，毫秒级；字段：发件人/主题/正文/备注/附件名 + 时间范围组合。验收：中文 2 字词也能搜到（trigram 或 jieba）。
- **M｜安全渲染**：HTML 走 bluemonday + DOMPurify + `sandbox` iframe + CSP；**默认拦截远程图片/追踪像素**，可按发件人放行；正确处理 GBK/GB18030/UTF-8 与 `cid:` 内联图。
- **M｜加密存储**：邮箱密码与 OAuth Token 用 AES-256-GCM 本地加密，密钥来自环境变量或 `secret.key`。
- **S｜2FA**：密码 + TOTP 登录。
- **S｜反代友好**：`BASE_PATH` 相对路径、SSE `proxy_buffering off`、WebSocket 透传、`X-Forwarded-*`。

---

## 6. 部署与打包蓝图

### 6.1 Dockerfile（多阶段 + 多架构）
```dockerfile
# syntax=docker/dockerfile:1
FROM --platform=$BUILDPLATFORM golang:1.24-bookworm AS build
WORKDIR /src
ENV CGO_ENABLED=0
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG TARGETOS TARGETARCH
RUN GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags "-s -w" -o /out/mailhub .

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/mailhub /usr/local/bin/mailhub
VOLUME ["/data"]
EXPOSE 8080
ENV MOORMAIL_DATA=/data MOORMAIL_ADDR=:8080
USER nonroot:nonroot
HEALTHCHECK CMD ["/usr/local/bin/mailhub","-healthcheck"]
ENTRYPOINT ["/usr/local/bin/mailhub"]
```
- 构建多架构：`docker buildx build --platform linux/amd64,linux/arm64 -t you/mailhub:1.0 --push .`
- distroless/static 自带 CA（用于 TLS）；如更看重体积可用 `scratch` + 手动放 ca-certificates。

### 6.2 docker-compose.yml 模板
```yaml
services:
  mailhub:
    image: you/mailhub:1.0        # 或 build: .
    container_name: mailhub
    restart: unless-stopped
    ports:
      - "8080:8080"
    environment:
      MOORMAIL_DATA: /data
      MOORMAIL_ADDR: ":8080"
      MOORMAIL_SECRET: "换成你的长随机串"   # 加密主密钥，必须固定
      ADMIN_USER: admin
      ADMIN_PASSWORD: "首次登录密码"
      BASE_PATH: ""                        # 反代到子路径时如 /mail
      TRUST_PROXY: "true"                  # 反代后取 X-Forwarded-*
      TZ: Asia/Shanghai
    volumes:
      - ./data:/data
    # 反代 + SSE 建议在本服务前置 Nginx/Caddy
```

### 6.3 反向代理 / FN Connect / Tailscale 注意事项
- **SSE/WebSocket**：Nginx 需 `proxy_buffering off; proxy_read_timeout 3600s;` 并对 WebSocket 透传 `Upgrade`/`Connection` 头。
- **子路径部署**：设 `BASE_PATH=/mail`，前端所有资源用相对路径；反代 `location /mail/ { proxy_pass http://127.0.0.1:8080/; }`。
- **上传体积**：发信带附件时放宽 `client_max_body_size`（如 50m）。
- **HTTPS/Cookie**：反代终结 TLS 时开 `TRUST_PROXY`，会话 Cookie 设 `Secure`。
- **Tailscale/FN Connect**：容器绑定 `0.0.0.0:8080`，由隧道/网关暴露；注意 Host 校验与 `X-Forwarded-Proto`。

### 6.4 飞牛 fnOS `.fpk` 打包结构
```
moormail.fpk (tar.gz)
├── manifest                 # appname/version/arch/display_name/desc/service_port...
├── ICON.PNG / ICON_256.PNG
├── cmd/
│   ├── install              # 建数据目录、设权限
│   ├── upgrade              # 仅替换程序，保留 /data
│   ├── start / stop / status
│   ├── config               # 向导：端口、数据目录
│   └── uninstall            # 停止（默认保留数据）
├── app/
│   ├── mailhub              # 静态二进制（linux/amd64 或 arm64）
│   └── web/                 # 兜底静态（若未 embed）
└── wizard/                  # 图形化安装向导字段（端口、数据目录、管理员密码）
```
- **数据目录**：建议 `/vol1/@appdata/mailhub` 或用户可选；**升级脚本绝不 `rm -rf` 数据目录**，仅 `cp` 新二进制 + 重启；schema 迁移由程序启动时自动执行。
- **权限**：以专用非 root 用户运行；数据目录属主为运行用户；`chmod 700` 存密钥文件。
- **端口**：通过 `app/env` 或向导写 `MOORMAIL_ADDR`；manifest 声明 `service_port` 供 fnOS 反代/图标面板识别。
- **架构**：分别产出 `amd64`/`arm64` 两个 fpk，manifest 的 `arch` 对应。
- **平滑升级**：先 `stop`→替换→`start`；启动失败自动回滚旧二进制（保留 `.bak`）。

### 6.5 交付矩阵
| 产物 | 受众 | 说明 |
|---|---|---|
| Docker 镜像（amd64/arm64） | 通用 NAS/VPS | compose 一键起 |
| `docker-compose.yml` | 通用 | 单卷挂载 |
| `.fpk`（amd64/arm64） | 飞牛 fnOS | 图形化安装、向导配置 |
| 裸二进制 | 高级用户 | systemd/自启 |

---

## 7. 避坑清单（Top 15）

| # | 坑 | 现象 | 对策 |
|---|---|---|---|
| 1 | **中文/多编码乱码** | 主题/正文出现 `=?GBK?B?...` 或乱码 | 用 `mime.WordDecoder` 带 `CharsetReader`（GBK/GB18030 转 UTF-8）；正文按 `Content-Type charset` 解码；统一以 UTF-8 入库 |
| 2 | **大邮箱首次同步卡死** | 首次拉全量几十万封卡住/OOM | 首同步只拉「近 N 天/最新 N 封」，其余后台分批；流式解析、单封 buffer 上限、事务分批 |
| 3 | **OAuth 个人部署配置复杂** | Gmail/Outlook 无法登录 | Outlook 用设备码流程 + 自建 Azure 应用（公共客户端流 + IMAP/SMTP 权限）；Gmail 建议先应用专用密码，OAuth 需自建 GCP OAuth 客户端；把「Client ID 填哪」写进界面引导 |
| 4 | **SQLite 并发写锁** | `database is locked` | WAL + busy_timeout；**单写连接**串行化写、读用池；批量事务分批；避免长事务 |
| 5 | **IMAP IDLE 连接数超限** | 登录被拒/踢线 | 每账号仅 1 个 IDLE 连接；Gmail 等有并发上限，重连退避；批量同步与 IDLE 分连接 |
| 6 | **UIDVALIDITY 变化** | 同步错乱/重复 | 检测 `UIDVALIDITY` 变化即重置该文件夹游标并重建；按 uidvalidity 分目录归档 `.eml` |
| 7 | **附件重复占空间** | 磁盘暴涨 | 内容哈希去重（CAS）+ 启动 GC 无引用文件 |
| 8 | **cid 内联图裂图** | 正文图片不显示 | 把 `cid:` 映射到本地附件，重写 `src`；或将内联图作为 data/blob 注入沙箱 |
| 9 | **远程图片泄露隐私** | 打开即被追踪 | 默认阻止远程图片，按发件人放行；用 CSP/preview 代理 |
| 10 | **HTML 邮件 XSS** | 脚本执行 | bluemonday 白名单 + DOMPurify + `sandbox` iframe + CSP 多重防护 |
| 11 | **时区错乱** | 列表时间偏移 | 全库存 UTC 时间戳；展示按用户时区（TZ）格式化 |
| 12 | **大附件内存爆** | 服务 OOM | 附件流式写盘、懒加载、大小上限与超限提示 |
| 13 | **反代后 SSE/WS 断** | 新邮件不实时 | 关缓冲、放大超时、透传 Upgrade；必要时降级轮询 |
| 14 | **fpk 升级丢数据** | 升级后邮件没了 | 升级脚本只换二进制、绝不删数据目录；迁移在程序内做且幂等 |
| 15 | **发信失败静默** | 用户以为已发 | 发信队列 + 失败重试 + 明确失败提示与重发入口 |

---

## 8. 分阶段开发路线图（MVP → 完整版）

> 估算以 1-2 名全栈为基准，单位「人周」，含自测联调。

### P0 · MVP（核心收发 + 本地归档）≈ 4-6 周
**目标**：能自托管登录、加多个账号、稳定收发、本地永久归档、可搜。
- 后端：SQLite schema + 迁移；账号 CRUD（AES-GCM 加密凭据）；IMAP 增量同步 + 原始 `.eml` 落盘；SMTP 发信（SSL/STARTTLS）；OAuth2(XOAUTH2) 刷新；附件 CAS 去重。
- 前端：登录；三栏布局；账号/文件夹树 + 未读角标；邮件列表 + 阅读（HTML 沙箱、图片默认拦截）；写邮件（签名、附件、草稿）。
- 检索：FTS5 trigram 全文搜索（主题/发件人/正文）。
- 交付：Dockerfile(amd64/arm64) + compose + 数据目录约定。
- **验收**：QQ/163/企业邮/Gmail/Outlook 各绑定并收发 1 封；断网重连后增量同步正确；服务器删信后本地仍可读原文；搜索中文 2 字词可命中。

### P1 · Foxmail 易用体验 ≈ 4-6 周
- 聚合视图（所有收件箱/未读/星标/待办/附件中心）；分组列表 + 悬停快捷操作；会话聚合（Threading）；往来邮件视图。
- 本地备注 + 标签（参与搜索）；附件中心（类型/大小/发件人筛选、图片/PDF 预览、打包 ZIP）。
- 写信增强：Markdown/富文本、模板、联系人补全、遗漏附件提醒、延迟发送/撤回、定时发送、失败队列重试。
- 键盘快捷键（j/k/r/e/s 等）+ 响应式移动端。
- 搜索增强：P1 可选 gojieba 预分词；附件名/备注纳入检索。
- **验收**：会话正确归并；附件中心可筛可批量下载；定时/延迟发送准时；快捷键可用；手机端可用。

### P2 · 规则自动化与进阶 ≈ 4-6 周
- 本地规则引擎（多条件 + 动作：标签/归档/已读/待办/Webhook）+ 规则命中日志。
- 2FA(TOTP) 登录；反代/子路径完善（BASE_PATH/SSE/WS）；可观测（metrics/日志滚动）。
- 导入导出（`.eml/.mbox`、整账号 ZIP）；附件 GC；可选 Bleve 检索升级。
- 多语言 UI、深色主题打磨、性能与内存优化（GOMEMLIMIT/并发调优）。
- **验收**：规则命中可追溯；2FA 生效；子路径反代下 SSE 正常；内存常驻 <100MB。

### 里程碑校验（Gate）
- P0 结束：可用性>稳定性>功能；必须过「5 家邮箱绑定 + 增量 + 归档」硬验收。
- P1 结束：核心易用体验对齐 Foxmail 80% 高频操作。
- P2 结束：自动化与安全达标，具备正式发布条件。

---

## 9. 风险与开放问题
- **内存 <100MB vs 搜索/多 worker**：靠限并发、懒加载、GOMEMLIMIT；如仍超，考虑 P2 降低 worker 或引入轻量离线索引。
- **OAuth 个人部署门槛**：需自建 Azure/GCP 应用；界面要给逐步引导，甚至提供「一键生成授权」小工具（P2）。
- **多架构分发包体积**：ffmpeg/词典等大资源需按需裁剪。
- **反代多样化**：提供官方 Nginx/Caddy 示例片段与自检页 `/diag`。

## 10. 附录
- 关键库：`emersion/go-imap`、`emersion/go-message`、`wneessen/go-mail`、`microcosm-cc/bluemonday`、`modernc.org/sqlite`、`yanyiwu/gojieba`（P1）。
- 参考标准：RFC 3501(IMAP)、RFC 5322(消息)、RFC 2045-2047(MIME/编码)、RFC 6851(QRESYNC)、RFC 7162(CONDSTORE)、RFC 6749(OAuth2)。
