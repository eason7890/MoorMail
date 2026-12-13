# MoorMail

> v1.2 完善版：富文本写信、回复全部/转发/删除/未读、列表头像与悬停快捷、时间分组、全部已读、同步进度、安全响应头、登录限流、优雅退出、DB 一键备份。


一个**纯 Web、单二进制、数据完全自持**的多账号邮件聚合客户端。参照主流桌面邮箱客户端的产品形态从零重写：Go + SQLite 原生运行，通过 IMAP/SMTP 直连各家邮箱，浏览器里统一收发、搜索、管理。所有邮件与凭据都留在你自己的机器上。

> 适合私有 NAS / VPS / 飞牛 fnOS 部署；默认非 root 运行，密码落库前用 AES-256-GCM 加密。

---

## 界面预览

> 以下截图使用演示数据（示例账号 `team@northwind.dev` / `me@example.com`），不含任何真实邮箱或个人信息。

<table>
  <tr>
    <td width="50%"><img src="docs/screens-demo/desktop-inbox.png" alt="收件箱聚合"></td>
    <td width="50%"><img src="docs/screens-demo/desktop-read.png" alt="阅读邮件"></td>
  </tr>
  <tr>
    <td align="center">跨账号收件箱聚合</td>
    <td align="center">阅读邮件（富文本 / 一键翻译）</td>
  </tr>
  <tr>
    <td width="50%"><img src="docs/screens-demo/desktop-compose.png" alt="写邮件"></td>
    <td width="50%"><img src="docs/screens-demo/desktop-settings.png" alt="设置中心"></td>
  </tr>
  <tr>
    <td align="center">富文本写信 / 模板 / 签名</td>
    <td align="center">多账号与签名设置</td>
  </tr>
</table>

<p align="center"><img src="docs/screens-demo/mobile-inbox.png" alt="移动端收件箱" width="330"></p>
<p align="center">移动端自适应</p>

---

## 下载 / 安装

- **飞牛 fnOS**：从 [Releases](https://github.com/eason7890/MoorMail/releases) 下载 `MoorMail_1.2.1_x86_64.fpk`，在 fnOS「应用中心 → 手动安装」上传即可。
- **Docker**：`docker compose up -d --build`（见 `docker-compose.yml`）。
- **单文件二进制**：`make build` 生成 `moormail`，`MOORMAIL_DATA=./data ./moormail` 运行。

默认监听 `:8080`；首次启动用 `ADMIN_USER` / `ADMIN_PASSWORD` 创建管理员，登录后请尽快改密。

---

## v1.2 完善清单（本轮新增）
- **安全/高可用**：CSP 等安全响应头、登录防爆破限流、**优雅退出**、`/api/health`、`/api/backup`、**每日自动 DB 备份(保留7份)**、访问日志。
- **会话持久化**：登录状态入库，重启不掉线。
- **写信**：富文本编辑器（加粗/斜体/下划线/列表/链接）、发送 HTML+纯文本、模板、签名、草稿再编辑、联系人自动补全、遗漏附件提醒、延迟撤回、定时发送。
- **邮件翻译（Gmail 式）**：阅读页「🌐」一键翻译，自动检测外文并提示「翻译成中文」，可在原文/译文间切换；支持多目标语言。默认走 Google，失败自动回退 MyMemory；可配置自建 **LibreTranslate**（更隐私）或 **DeepL**。默认 `TRANSLATE_PROVIDER=google`，可配 `TRANSLATE_PROXY=http://127.0.0.1:7890` 让翻译走代理（访问 Google，全语种、更快）；无代理时会自动回退 `aa1`（中英）/MyMemory（容器内可达的免费中英互译，开箱即用）；可用 `google`，隐私敏感可自建 `libre`，隐私敏感可自建 `TRANSLATE_PROVIDER=libre` + `TRANSLATE_URL`。
- **收发体验**：回复全部/转发（引用原文）、删除入垃圾箱、标未读、移动文件夹、`cid:` 内联图、**默认拦截远程图片（一键显示）**、列表头像/悬停快捷、时间分组、滚动加载、失败队列重试。
- **部署**：多架构 Docker + 飞牛 `.fpk`；`deploy/` 提供 Nginx / Caddy 反代样例（含 SSE/子路径）。

## 一、已实现的功能

- **全量拉取**：默认不再截断，按文件夹分批(200/批)拉取全部历史，避免大邮箱内存爆；可调 `FETCH_LIMIT`。
- **多账号聚合**：一个账号一条连接，侧边栏按账号分组列出全部文件夹。
- **账号可编辑 + 连接测试**：添加/编辑邮箱时先测试 IMAP 登录（错误密码会明确报错，可强制保存），保存后可随时修改服务器/授权码/用户名/代理，无需删号重加。
- **账号折叠 / 删除**：侧栏点账号前 ▾ 折叠其文件夹；悬停账号可 🗑 删除（连带本地邮件/文件夹/附件记录）。
- **收件箱聚合**：侧栏顶部「所有收件箱 / 所有未读 / 星标邮件」跨账号聚合，列表带账号色标。
- **列表按时间分组**：今天 / 昨天 / 本周 / 更早 分组展示。
- **一键全部已读**：按当前视图（账号/文件夹/聚合/搜索）批量标为已读。
- **同步进度**：大文件夹分批拉取，列表上方实时显示「正在同步 账号·文件夹 done/total」。
- **21 个服务商预设**：163/126/yeah/QQ/Foxmail/Gmail/Outlook/新浪/搜狐/139/189/阿里云/Yahoo/iCloud/Zoho/Yandex/21CN + 自定义，填邮箱地址自动带出 IMAP/SMTP 参数。
- **IMAP 增量同步**：按 UIDVALIDITY + 最后 UID 增量拉取，首次只抓最近 N 封；后台定时同步。
- **Web 三栏界面**：账号/文件夹 & 邮件列表 & 阅读区，亮/暗双主题。
- **HTML 沙箱渲染**：来信 HTML 经 bluemonday 白名单清洗后，放进 `sandbox` 的 iframe 渲染，脚本/事件/危险协议全部拦截。
- **跨账号 / 全文搜索**：主题、发件人、摘要、正文模糊匹配。
- **写邮件 / 回复**：支持收件人、抄送、密送、附件；SMTP 支持 SSL 与 STARTTLS。
- **Outlook OAuth2**：微软设备码授权流程（需自备 `MS_CLIENT_ID`），并对 IMAP/SMTP 走 XOAUTH2。
- **出站代理**：IMAP/SMTP/OAuth 全部支持代理，全局 `OUTBOUND_PROXY` + 单账号独立代理（socks5/http），海外邮箱（Gmail/Outlook 等）可单独走代理，国内邮箱直连互不影响。
- **附件管理**：附件落盘 + 下载。
- **通讯录**：内置联系人增删查（CardDAV 同步见 Roadmap）。
- **登录鉴权 + 改密码**：bcrypt 校验，HttpOnly 会话 Cookie。
- **本地全文检索**：SQLite **FTS5(trigram)** 跨账号搜索，中文 ≥3 字走 FTS 索引，2 字用 LIKE 兜底。
- **原始邮件归档**：同步时保存 RFC822 `.eml` 到 `/data/eml/<账号>/<文件夹>/<uid>.eml`，云端删信本地仍在。
- **附件内容去重**：按 sha256 内容寻址存储（CAS）到 `/data/attach/<ab>/<cd>/<hash>`，相同附件只存一份。
- **多架构镜像**：Dockerfile 支持 amd64 / arm64（buildx 多平台构建）。
- **会话聚合 & 往来邮件**：按 `In-Reply-To / References` 归并会话，阅读页可展开同会话全部邮件；一键查看与该联系人的所有往来。
- **本地私有备注**：任意邮件加仅本地可见备注，参与全文搜索。
- **附件中心**：按类型/文件名检索全部本地附件，图片在线预览、多选一键打包 ZIP 下载。
- **写信防呆 & 延迟撤回**：正文提到「附件」却未加附件会二次确认；无附件发送进入 10 秒延迟队列可撤回；定时发送到点自动发（后台每 5 秒轮询）。
- **键盘快捷键**：`j/k` 切换邮件、`r` 回复、`s` 星标、`e` 归档、`/` 搜索、`Esc` 关闭。
- **移动端响应式**：窄屏单栏抽屉式布局 + 全屏阅读 + 返回。

## 二、技术架构

| 层 | 选型 |
| --- | --- |
| 语言/运行时 | Go 1.26（静态编译，无 CGO） |
| 存储 | SQLite（`modernc.org/sqlite`，纯 Go），WAL 模式 |
| 收信 | `emersion/go-imap` v1 + `emersion/go-message` 解析 MIME |
| 发信 | `wneessen/go-mail`（SSL / STARTTLS / XOAUTH2） |
| HTML 清洗 | `microcosm-cc/bluemonday` 白名单 |
| 前端 | 原生 HTML/CSS/JS，`go:embed` 打进二进制 |
| OAuth2 | 微软 identity platform 设备码流程 |

单文件二进制，自带前端，无需 Node、无需外部数据库。

## 三、目录结构

```
.
├── main.go                     # 入口：初始化 DB、管理员、启动 HTTP 与后台同步
├── internal/
│   ├── config/config.go        # 环境变量配置
│   ├── store/                  # SQLite：schema、账号/邮件/联系人 CRUD、AES-GCM 加解密
│   ├── mail/                   # 预设、IMAP 同步、SMTP 发信、OAuth2、HTML 清洗
│   └── api/                    # HTTP 路由、会话鉴权、各 REST 处理器
│       └── web/                # 前端（index.html / app.js / style.css，embed 打包）
├── Dockerfile
├── docker-compose.yml
├── Makefile
└── fnos/                       # 飞牛 fnOS 打包：manifest + cmd 生命周期脚本 + build-fpk.sh
```

## 四、快速开始

### 方式 A：Docker Compose（推荐）

```bash
# 1) 先改 docker-compose.yml 里的 ADMIN_PASSWORD 和 MOORMAIL_SECRET
docker compose up -d --build
# 2) 打开 http://<你的IP>:8080 ，用 admin / 你设置的密码 登录
```

数据落在 `./data`（SQLite、附件、密钥文件）。

### 方式 B：直接跑二进制

```bash
make build
MOORMAIL_DATA=./data ADMIN_PASSWORD=你的密码 ./moormail
```

### 方式 C：飞牛 fnOS 的 .fpk

```bash
# 需要本机具备 Go 与 python3
./fnos/build-fpk.sh
# 生成 moormail_1.2.1_x86_64.fpk，在 fnOS 应用中心手动安装
```

> fnOS 官方新版本可能要求用 `fnpack` 打包：`fnos/build-fpk.sh` 已经生成标准 `build/` 目录（manifest、cmd、app），可直接交给 `fnpack pack`。manifest 字段以你当前 fnOS SDK 文档为准，可自行微调。

## 五、环境变量

| 变量 | 默认 | 说明 |
| --- | --- | --- |
| `MOORMAIL_ADDR` | `:8080` | HTTP 监听地址 |
| `MOORMAIL_DATA` | `./data` | 数据目录（DB、附件、密钥） |
| `MOORMAIL_SECRET` | 自动生成 `.secret` | **加密账号密码的主密钥，务必固定**；换了旧密码/令牌将无法解密 |
| `ADMIN_USER` | `admin` | 首个管理员用户名 |
| `ADMIN_PASSWORD` | `admin` | 首个管理员密码（仅首次初始化） |
| `MS_CLIENT_ID` | 空 | 微软 OAuth2 应用 Client ID（Outlook 必填） |
| `MS_TENANT` | `common` | 微软租户 |
| `OUTBOUND_PROXY` | 空 | 全局出站代理，如 `socks5://127.0.0.1:1080` 或 `http://127.0.0.1:7890`；账号内可覆盖 |
| `BASE_PATH` | 空 | 反代子路径，如 `/mail`（配合 `location /mail/` 反代） |
| `MEM_LIMIT_MB` | 0 | 软内存上限（MB），0 不限制；NAS 建议 90 |
| `ALLOW_PRIVATE_MAIL_HOST` | 空 | 设为 `true` 才允许连接内网/回环邮局（默认拦截内网地址防 SSRF；局域网自建邮局需开启） |
| `TRUST_PROXY` | 空 | 设为 `true` 时信任反代的 `X-Real-IP`/`X-Forwarded-For`（登录限流按真实客户端 IP） |
| `GOGC` | 50 | Go GC 百分比，降低可省内存 |
| `SYNC_INTERVAL` | `300` | 后台同步间隔（秒） |
| `FETCH_LIMIT` | `0` | 每个文件夹首次同步抓取条数，**0=不限制(全量)**；大邮箱按批次(200/批)拉取避免内存爆 |
| `PAGE_SIZE` | `50` | 列表分页大小 |

> **设置入口**：出站代理、翻译引擎（Google/MyMemory/LibreTranslate/DeepL/aa1）、翻译专用代理、同步间隔、抓取条数、分页大小、备份保留、是否放行内网邮件服务器，均可直接在「设置 → 🌐 网络与翻译」修改并保存到数据库，**优先于 .env 生效、无需改环境变量**，改完即时生效（同步间隔自下一轮起调整）。

> **Docker 权限**：挂载宿主机目录 `./data` 时需先 `chown -R 10001:10001 ./data`（容器内以 UID 10001 运行），或改用命名卷避免权限问题。

## 六、首次使用要点

1. 登录后点左下「🔑 修改密码」把默认密码改掉。
2. 「＋ 添加邮箱」→ 选邮箱类型 → 填地址。绝大多数国内邮箱需要先到网页端**开启 IMAP/SMTP** 并生成**授权码**（不是登录密码），把授权码填到「密码/授权码」。
3. **Outlook / Hotmail**：微软已停用基础认证，必须走 OAuth2。你需要到 Azure 应用注册里建一个应用、开启「允许公共客户端流」、添加 IMAP/SMTP 委托权限，再把 Client ID 填进 `MS_CLIENT_ID`，然后在「添加邮箱」里点「使用 Microsoft 账号授权登录」按提示输入设备码。
4. 公网部署请在前面挂 Nginx/Caddy 反向代理并配置 HTTPS。

## 七、数据与安全

- 数据库：`$MOORMAIL_DATA/moormail.db`；附件：`$MOORMAIL_DATA/attach/`（哈希去重）；原始邮件：`$MOORMAIL_DATA/eml/`；主密钥文件：`$MOORMAIL_DATA/.secret`。
- 账号密码 / OAuth 令牌用 AES-256-GCM 加密后入库，密钥由 `MOORMAIL_SECRET`（或生成的 `.secret`）派生。
- 服务默认纯 HTTP、非 root 运行；请勿把 8080 直接暴露到公网。
- 备份：整个数据目录拷走即可；**务必连同 `.secret` / `MOORMAIL_SECRET` 一起备份**，否则密码解不开。

## 八、REST API 概览

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| POST | `/api/login` | 登录 `{username, pass}` |
| POST | `/api/logout` | 退出 |
| GET | `/api/presets` | 服务商预设 |
| GET/POST | `/api/accounts` | 列出 / 新增账号 |
| DELETE | `/api/accounts/{id}` | 删除账号 |
| POST | `/api/accounts/{id}/sync` | 立即同步 |
| GET | `/api/accounts/{id}/folders` | 文件夹 |
| GET | `/api/messages?account=&folder=&q=&page=` | 邮件列表 / 搜索 |
| GET | `/api/messages/{id}` | 邮件详情（自动标记已读） |
| GET | `/api/attachments/{id}` | 下载附件 |
| POST | `/api/send` | 发信（multipart） |
| GET/POST/DELETE | `/api/contacts` | 通讯录 |
| POST | `/api/oauth/devicecode` | 发起微软设备码授权 |
| POST | `/api/oauth/token` | 轮询授权结果 |
| POST | `/api/change-pass` | 修改密码 |
| GET/POST/DELETE | `/api/rules` | 邮件规则（自动分拣） |
| GET/POST/DELETE | `/api/templates` | 邮件模板 |
| GET/POST/DELETE | `/api/drafts` | 草稿 / 定时发送 |
| POST | `/api/drafts/{id}/send` | 立即发送草稿 |
| POST | `/api/accounts/{id}/signature` | 设置账号签名 |
| POST | `/api/messages/{id}/meta` | 设置邮件标签 / 星标 |

## 九、Foxmail 复刻功能（客户端效率套件）

- **邮件规则 / 过滤器**：按 发件人 / 主题 / 收件人 / 正文 的「包含 / 等于 / 开头是」匹配，自动执行「打标签 / 星标 / 标记已读 / 移动到文件夹 / 删除」；可对「所有账号」或指定账号生效，每次同步入库后自动执行。
- **标签 + 星标**：阅读区可加自定义标签、点星标；列表显示标签与星标。
- **按账号签名**：每个账号单独设置签名，写信自动附带。
- **邮件模板**：保存常用主题+正文，写信一键插入。
- **草稿箱 + 定时发送**：写信可「存草稿」或「定时发送」，后台每 5 秒检查到期邮件自动发送。
- 入口：左下「🧰 规则 / 模板 / 草稿」。

## 十、已知边界 / Roadmap

- **CardDAV 同步**：当前通讯录为手工维护；CardDAV 协议同步为下一步。
- **内联图片(cid:)**：外部图片按邮箱原文加载，部分邮件的内嵌图暂时显示为附件。
- **附件为落盘存储**：大附件多时注意磁盘占用；未做定时清理。
- **多用户**：表结构已按 user_id 预留，界面目前按单管理员使用。
- **Gmail**：需在 Google 账号开启两步验证后用「应用专用密码」（OAuth2 亦可扩展）。
- **后续**：自动回复（假期回复）、日历/日程、阅读回执、CardDAV 同步。

---

MIT 风格的内部自用实现，随意改。核心目标只有一个：**邮箱这东西，攥在自己手里。**

## 许可证

本项目基于 [MIT License](LICENSE) 开源。
