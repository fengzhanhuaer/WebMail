# ThunderWeb — 类 Thunderbird Docker 版多账号 Web 邮件客户端

**ThunderWeb** 是一款基于 **Go + React + SQLite** 打造的轻量级、单二进制自托管 Web 邮件客户端，界面与交互借鉴 Mozilla Thunderbird（经典三栏视图 + 统一收件箱），支持 Docker 一键部署，开箱兼容 **Outlook / Microsoft 365、Gmail、QQ 邮箱、网易 163/126 邮箱** 以及任意标准 IMAP/SMTP 邮箱。

## 核心特性

- **Thunderbird 经典三栏布局 & 统一收件箱（Unified Inbox）**：所有账号的收件箱、星标、已发送、草稿、垃圾邮件、已删除统一聚合，同时保留单账号可折叠文件夹树。
- **混合认证协议，真正兼容四大邮箱**：
  - **Outlook / Microsoft 365**：内置 Microsoft Entra ID **OAuth 2.0 (`XOAUTH2`)** 接入与自动 Token 刷新（兼容微软禁用基础密码登录后的新规）。
  - **Gmail**：同时支持 **OAuth 2.0 (`XOAUTH2`)** 与 **Google 应用专用密码（App Password）**。
  - **QQ 邮箱 / Foxmail**：SSL/TLS 993/465 预设 + UTF-7 文件夹名自动解码 + 16 位授权码登录。
  - **网易 163 / 126 / yeah.net**：自动发送 **RFC 2971 IMAP `ID`** 握手指令（彻底解决 `Unsafe Login` 报错），内置 **GB18030 / GBK / Big5** 解码告别中文乱码，发信后自动追加至「已发送」文件夹。
- **主库 + 分账号独立分库存储（单库上限 2GB，天然易迁移）**：
  - `master.db`：仅存系统登录账号密码、OAuth 配置与邮箱账号注册表。
  - `accounts/<邮箱目录>/`：每个邮箱账号拥有独立目录（含 `meta.db`、自动分库的 `mail_0001.db` / `mail_0002.db`… 及相对路径存储的 `attachments/`），单邮件分库默认上限 **2 GB**（`MAX_MAIL_DB_MB=2048`），达到上限自动封存旧库并切分新库，单账号打包拷贝即可完整迁移。
- **本地 SQLite 缓存 + FTS5 全文搜索 + 后台增量同步**：零 CGO 纯 Go SQLite（WAL 模式），跨账号/跨分库中英文全文秒搜，SSE 实时推送同步状态与新邮件通知。
- **安全与隐私**：
  - 单用户主密码登录锁（bcrypt + HttpOnly 签名 Cookie）。
  - 所有邮箱授权码与 OAuth Refresh Token 均使用 **AES-256-GCM** 加密存储。
  - 邮件 HTML 经净化后运行在沙箱 `iframe` 中，默认拦截远程追踪图片（点击「显示远程图片」按需加载）。
- **极致轻量化 Docker 部署**：多阶段构建，前端静态资源直接通过 `go:embed` 打包进单个 Go 二进制文件，运行时镜像仅约 25 MB，内存占用极低。

---

## 快速启动（Docker Compose）

```bash
cp .env.example .env
# 建议先编辑 .env 或 docker-compose.yml 修改 AUTH_USERNAME / AUTH_PASSWORD
docker compose up -d --build
```

> 若已推送至 GitHub，仓库内置的 GitHub Actions 会自动构建并发布 `linux/amd64` 与 `linux/arm64` 多架构镜像到 GHCR：
> `ghcr.io/fengzhanhuaer/webmail:latest`（可在 `docker-compose.yml` 中取消注释 `image:` 直接拉取使用）。

启动后访问 `http://localhost:8080`：
1. 使用在 `docker-compose.yml`（或 `.env`）中设置的 `AUTH_USERNAME` / `AUTH_PASSWORD` 登录（默认账号 `admin`，默认密码 `admin123`）。
2. 后续如修改了 `docker-compose.yml` 中的 `AUTH_USERNAME` / `AUTH_PASSWORD`，重启容器后会自动同步生效。
3. 点击左侧 **添加账号**，选择对应邮箱服务商即可开始同步。

---

## 四大邮箱接入指南

### 1. QQ 邮箱 / Foxmail（最简单，约 1 分钟）
1. 登录网页版 [QQ 邮箱](https://mail.qq.com) → **设置** → **账号与安全** → **安全设置**。
2. 开启 **IMAP/SMTP 服务**，短信验证后复制生成的 **16 位授权码**。
3. 在 ThunderWeb 选择「QQ 邮箱」，填写邮箱地址与授权码，点击「添加并同步邮箱」。

### 2. 网易 163 / 126 邮箱（约 1 分钟）
1. 登录网页版 [163 邮箱](https://mail.163.com) → **设置** → **POP3/SMTP/IMAP**。
2. 开启 **IMAP/SMTP 服务**，复制生成的 **16 位客户端授权密码**。
3. 在 ThunderWeb 选择「网易 163」，输入邮箱地址与授权密码即可（系统会自动识别 `@126.com` / `@yeah.net` 并自动发送 IMAP ID 握手）。

### 3. Gmail（支持两种方式）
- **方式 A（应用专用密码，无需配置 OAuth 应用）**：
  1. 开启 Google 账号「两步验证」。
  2. 前往 [Google 应用专用密码](https://myaccount.google.com/apppasswords) 生成 16 位专用密码。
  3. 在 ThunderWeb 选择「Gmail → 应用专用密码」直接填入即可。
- **方式 B（OAuth 2.0 一键授权）**：
  1. 前往 [Google Cloud Console](https://console.cloud.google.com/) 创建 OAuth 2.0 客户端（类型选择 **Web 应用**）。
  2. 添加重定向 URI：`{PUBLIC_URL}/api/oauth/gmail/callback`（例如 `http://localhost:8080/api/oauth/gmail/callback`）。
  3. 在 ThunderWeb 网页端左下角 **设置 → OAuth 2.0 配置** 填入 Client ID 与 Client Secret（或通过环境变量传入），即可一键授权。

### 4. Outlook / Hotmail / Microsoft 365（推荐 OAuth 2.0）
微软已禁用个人与组织账户的基础密码认证，推荐使用内置 OAuth 2.0：
1. 前往 [Azure Portal → 应用注册](https://portal.azure.com/#view/Microsoft_AAD_RegisteredApps/ApplicationsListBlade) 点击「新注册」。
2. 受支持的账户类型选择：**任何组织目录中的账户和个人 Microsoft 账户**（Tenant ID 保持 `common`）。
3. 重定向 URI 平台选 **Web**，填入：`{PUBLIC_URL}/api/oauth/outlook/callback`（可在 ThunderWeb 设置页一键复制）。
4. 在「API 权限」中添加委派权限：`IMAP.AccessAsUser.All`、`SMTP.Send`、`offline_access`、`openid`、`email`、`profile`。
5. 在「证书和密码」中创建客户端密码（Client Secret），然后将 **Application (Client) ID** 与 **Client Secret** 填入 ThunderWeb **设置 → OAuth 2.0 配置** 即可一键登录 Outlook。

---

## 本地开发

```bash
# 1. 构建前端（输出至 web/dist，会被 Go embed 嵌入）
cd web
npm install
npm run build
cd ..

# 2. 启动 Go 服务（默认监听 :8080）
go run ./cmd/thunderweb
```

前端热更新开发模式：在一个终端运行 `go run ./cmd/thunderweb`，另一个终端在 `web/` 中运行 `npm run dev`（Vite 自动代理 `/api` 至 `localhost:8080`）。

## 快捷键

- `c`：快速写邮件
- `/`：聚焦全文搜索框
- `j` / `↓`：下一封邮件
- `k` / `↑`：上一封邮件
