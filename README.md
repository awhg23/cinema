# 双人观影记录

两个人一起看电影的记录空间：先到的人创建共享空间并生成一次性邀请码，另一人凭码加入；双方权限完全对等，可以加电影、写短评、编辑记录、软删除与恢复。

- Go 1.26+（`modernc.org/sqlite`、`x/crypto`、`x/image` 的 go.mod 要求 1.26；Go 1.25 环境下可设 `GOTOOLCHAIN=auto` 自动拉取工具链）/ SQLite（WAL），服务端模板 + 少量原生 JS，单静态二进制（`CGO_ENABLED=0`）。
- 无外网运行时依赖：CSS/JS/图标/演示海报全部 `go:embed` 进二进制，字体使用系统字体栈，服务端运行期不发起任何外网请求。
- 手机单列、桌面左列表右详情；仿微信双人聊天气泡；底部固定「写短评 / 加电影」输入条。
- 部署：Linux 为 Nginx + systemd；Windows 为 `sc.exe` 原生服务（程序自带 SCM 支持，不需要 NSSM），详见 [Windows 部署](#windows-部署scexe-原生托管无-nssm)。

## 快速开始（本地）

```bash
# 1) 构建
CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o bin/cinema ./cmd/cinema
# 或：make build

# 2) 运行（数据目录可自定义；TMDB Key 留空即使用离线假数据）
CINEMA_DATA_DIR=./data \
CINEMA_ADDR=127.0.0.1:8080 \
CINEMA_SECURE_COOKIE=false \
./bin/cinema
```

访问 <http://127.0.0.1:8080/>。

首次注册请用浏览器打开 `/register`：先注册的人拿到邀请码，第二个人注册时填码加入。演示数据目录与本地测试账号仅存在于开发机，不入库。

测试：

```bash
go test ./...        # 单元测试 + httptest 端到端（注册/邀请/加片/短评/软删除/CSRF/限流/图片管线）
go vet ./...
```

## 功能与页面

| 页面 | 路径 | 说明 |
| --- | --- | --- |
| 首页 | `GET /` | 玻璃顶栏「已经一起看 N 场电影」；当前电影海报、片名、观看日期；两人短评聊天（自己右侧、对方左侧）；底部固定输入条 |
| 加电影 | 底栏「加电影」或 `GET /movies/new` | 输入片名 → 候选（海报/年份/导演）→ 选中确认 → 落库并跳回详情 |
| 历史 | `GET /history` | 按观看日期倒序、按 ISO 周分组；行内可进入编辑；`?trash=1` 为回收站 |
| 编辑 | `GET /movies/{id}/edit` | 改片名/年份/导演/观看日期/海报；逐条编辑、软删除、恢复短评；软删除整条记录 |
| 邀请 | `GET /invite` | 展示一次性邀请码（仅生成后显示一次）、有效期、成员状态、重新生成 |
| 登录/注册 | `/login`、`/register` | 注册时填邀请码即加入，留空则创建新空间并拿到邀请码 |

### 添加流程（浏览器直连 TMDB）

1. 浏览器调用 `https://api.themoviedb.org/3/search/movie` 拿候选，并额外调用 `credits` 补导演；结果缓存在内存。
2. 选中后浏览器 `fetch` 海报（`image.tmdb.org`），转成 `File` 随表单上传。
3. 服务端校验图片类型/尺寸后转码为 **WebP 400px / 800px** 两档，写入 `media/<随机目录>/400.webp`、`800.webp`。
4. 若抓图被 CORS/网络拦截，自动降级：把 `https://image.tmdb.org/...` 地址提交给服务端保存，页面 `<img>` 直接引用远程地址（仅此路径会让浏览器访问外网）。

配置项 `CINEMA_TMDB_API_KEY` 为占位符（默认 `YOUR_TMDB_API_KEY`）或留空时，搜索自动切到内置离线候选（`internal/web/static/demo/*.jpg` 作为海报），上传链路与正式流程完全一致，便于无外网自测。

> TMDB v3 Key 会被渲染进页面供浏览器使用，因此对空间内的两位成员可见；服务端不接触该 Key 的外网请求。若后续要隐藏 Key，需要另加一台可出网的反向代理，这不在本次范围内。

## 配置项（环境变量）

| 变量 | 默认 | 说明 |
| --- | --- | --- |
| `CINEMA_ADDR` | `127.0.0.1:8080` | 监听地址，生产上只监听回环由 Nginx 反代 |
| `CINEMA_BASE_URL` | `http://127.0.0.1:8080` | 对外地址（日志/文档用） |
| `CINEMA_DATA_DIR` | `./data` | 数据根目录 |
| `CINEMA_DB_PATH` | `<data>/cinema.db` | SQLite 文件 |
| `CINEMA_MEDIA_DIR` | `<data>/media` | 海报目录 |
| `CINEMA_TMDB_API_KEY` | `YOUR_TMDB_API_KEY` | 浏览器侧 TMDB Key，占位时启用离线假数据 |
| `CINEMA_SECURE_COOKIE` | `true` | HTTPS 下保持 true；本地 HTTP 调试设 false |
| `CINEMA_TRUST_PROXY` | `true` | 信任 Nginx 的 `X-Forwarded-For` |
| `CINEMA_SESSION_TTL` | `720h` | 会话有效期 |
| `CINEMA_INVITE_TTL` | `168h` | 邀请码有效期 |
| `CINEMA_MAX_UPLOAD_BYTES` | `8388608` | 海报上传上限 |
| `CINEMA_POSTER_FORMAT` | `webp` | `webp` 或 `jpeg`；webp 编码失败会自动落 JPEG |
| `CINEMA_RATE_BURST` / `CINEMA_RATE_EVERY` | `180` / `50ms` | 通用按 IP 令牌桶 |
| `CINEMA_AUTH_BURST` / `CINEMA_AUTH_EVERY` | `10` / `90s` | 登录、注册专用限流（约 10 次/15 分钟） |
| `CINEMA_TIMEZONE` | `Asia/Shanghai` | 「今天」与周分组使用的时区 |
| `CINEMA_CONFIG` | 空 | 指向 KEY=VALUE 配置文件（Windows 用；真实环境变量优先）；为空时自动查找 `<exe目录>/cinema.env` 与 `<exe目录>/../config/cinema.env` |
| `CINEMA_LOG_FILE` | 空（写 stdout） | 日志文件路径；设置后改为写文件并按大小轮转 |
| `CINEMA_LOG_MAX_BYTES` | `8388608` | 单个日志文件大小上限（8 MiB） |
| `CINEMA_LOG_BACKUPS` | `5` | 轮转保留份数（总占用 ≈ (N+1) × 上限） |

样例文件：[deploy/cinema.env.example](file:///workspace/deploy/cinema.env.example)（Linux）、[deploy/windows/cinema.env.example](file:///workspace/deploy/windows/cinema.env.example)（Windows）。

## 部署（Nginx + systemd + 每日备份）

```bash
# 0) 在构建机/服务器上编译（产物是静态二进制，不需要 libc）
make build                 # 或 CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o bin/cinema ./cmd/cinema

# 1) 一键安装（root）
sudo deploy/install.sh bin/cinema cinema.example.com
# 脚本会：建 cinema 用户；装 /usr/local/bin/cinema 与备份脚本；
#         准备 /etc/cinema/cinema.env（不覆盖已存在）；安装 systemd 单元；
#         安装 Nginx 站点（不覆盖已存在）；启用 cinema.service 与备份 timer。

# 2) 修改配置（务必改 BASE_URL 与 TMDB Key）
sudo editor /etc/cinema/cinema.env

# 3) TLS 证书（示例用 certbot）
sudo certbot --nginx -d cinema.example.com

# 4) 启动
sudo systemctl restart cinema
sudo systemctl status cinema
curl -fsS http://127.0.0.1:8080/healthz
```

手工部署步骤与文件对应关系：

| 文件 | 目标位置 | 说明 |
| --- | --- | --- |
| `bin/cinema` | `/usr/local/bin/cinema` | 单一静态二进制 |
| `deploy/cinema.env.example` | `/etc/cinema/cinema.env` | `0640 root:cinema` |
| `deploy/cinema.service` | `/etc/systemd/system/cinema.service` | 只监听回环，`ProtectSystem=strict`、`StateDirectory=cinema` |
| `deploy/nginx.conf` | `/etc/nginx/sites-available/cinema` | TLS、限体积 10m、透传 `X-Forwarded-For`；CSP 由应用自己发 |
| `deploy/cinema-backup.sh` | `/usr/local/bin/cinema-backup` | `sqlite3 .backup` + `media/` 打包 + 校验和 + 保留 14 天 |
| `deploy/cinema-backup.service` / `.timer` | `/etc/systemd/system/` | 每天 03:30（带 10 分钟抖动） |

```bash
sudo systemctl enable --now cinema-backup.timer
sudo systemctl list-timers cinema-backup.timer
sudo /usr/local/bin/cinema-backup     # 手动验证
```

恢复数据：停服务 → 解压备份的 `media-*.tar.gz` 到 `/var/lib/cinema/`，把 `cinema-*.db` 复制为 `/var/lib/cinema/cinema.db` → 删掉残留 `cinema.db-wal`/`-shm` → 启动服务。

## Windows 部署（sc.exe 原生托管，无 NSSM）

目标机假设：Windows Server 2022 x64、2 vCPU / 2GB 内存、仅 C 盘、无外网、PowerShell 5.1，已装 Git/curl/tar，未装 Go/NSSM，IIS 未安装，22 端口为 sshd，80 空闲，443 被现有 Caddy 占用（**不动 Caddy**），8099 空闲。

### 产物

- `dist/windows-amd64/cinema.exe`：`GOOS=windows GOARCH=amd64 CGO_ENABLED=0` 交叉编译产物（约 13.6 MiB），同目录带 `cinema.exe.sha256`。
- `dist/cinema-windows-amd64-<版本>.zip`：exe + `deploy/windows/*.ps1` + `cinema.env.example` + 本 README，解压即用。
- 构建命令：`make build-windows`（产物）、`make package-windows`（产物 + zip）。

### 目录结构（安装脚本负责创建）

```
C:\cinema\
  bin\        cinema.exe（+ 回滚备份 cinema.exe.bak、backup.ps1）
  config\     cinema.env（唯一配置入口）
  data\       cinema.db / cinema.db-wal / cinema.db-shm
  media\      海报 400.webp / 800.webp
  logs\       cinema.log（8MB × 5 轮转）、backup.log
  backup\     backup-yyyyMMdd-HHmmss\（db + media.tar.gz + SHA256SUMS）
```

### 安装 / 升级

在解压后的发布目录中，以**管理员身份**运行 PowerShell 5.1：

```powershell
# 首次安装（端口默认 8099；同时注册每日 03:30 备份任务）
.\install-service.ps1 -Port 8099 -RegisterBackupTask

# 仅安装、先不启动
.\install-service.ps1 -SkipStart
```

脚本行为：

1. 建目录；`icacls` 授予服务账户对 `data/media/logs/config` 的修改权限；
2. 旧的 `cinema.exe` 先复制为 `cinema.exe.bak`，再替换（升级即重复执行本脚本）；
3. 首次生成 `config\cinema.env`，端口取自 `-Port`；
4. 设置机器级环境变量 `CINEMA_CONFIG=C:\cinema\config\cinema.env`；即使该变量尚未生效，程序也会自动读取 `<exe目录>\..\config\cinema.env`（即 `C:\cinema\config\cinema.env`）作为兜底；
5. `sc.exe create ... start= auto obj= "NT AUTHORITY\LocalService" depend= Tcpip` 注册自启动服务；
6. 恢复策略：`sc.exe failure Cinema reset= 86400 actions= restart/5000/restart/15000/restart/60000`；
7. 启动并做一次 `/healthz` 检查（失败只告警，日志在 `logs\cinema.log`）。

服务账户与服务控制：

- 默认 **`NT AUTHORITY\LocalService`**：无密码、无管理员权限、不能访问网络共享；应用运行期不需要外网，够用。
- 服务名固定为 `Cinema`（二进制内 `svc.Run` 使用该名称），改名前需要修改 `cmd/cinema/service_windows.go` 并重新编译。
- 若以后需要访问网络路径，改成自定义低权限账户：`.\install-service.ps1 -ServiceAccount "SERVER\svc-cinema"`，然后在 `services.msc` 里补密码（sc.exe 无法安全地传密码）。
- 常用命令：`sc.exe query Cinema`、`sc.exe qc Cinema`、`.\start-service.ps1`、`.\stop-service.ps1`。
- 卸载：`.\uninstall-service.ps1`（保留数据）或 `.\uninstall-service.ps1 -Purge -Force`（连数据一起删）。卸载会删除服务、机器级 `CINEMA_CONFIG` 与备份计划任务。

日志：

- 位置 `C:\cinema\logs\cinema.log`；由应用自身按大小轮转：`CINEMA_LOG_MAX_BYTES=8388608`、`CINEMA_LOG_BACKUPS=5`，即当前文件 + 5 份历史，**总上限约 48 MB**，在 9GB 磁盘上可以忽略。
- 备份任务自身写 `C:\cinema\logs\backup.log`（每次几十行），不参与轮转但对磁盘无压力。
- 服务模式没有控制台输出，必须保留 `CINEMA_LOG_FILE` 配置，否则日志会丢失。

### 备份与恢复

```powershell
# 手动跑一次（默认保留 7 份 / 总量 2GB）
.\backup.ps1 -KeepCount 7 -MaxTotalGB 2

# 注册/更新每日 03:30 计划任务（SYSTEM 身份，无需登录）
.\register-backup-task.ps1 -DailyAt 03:30 -KeepCount 7 -MaxTotalGB 2 -RunNow

# 查看任务
Get-ScheduledTask -TaskName CinemaBackup | Get-ScheduledTaskInfo
```

- 数据库快照用 `cinema.exe -backup-dest <目标>`，内部是 SQLite `VACUUM INTO`：**服务运行中也一致**，且不需要在目标机安装 sqlite3。
- 海报用系统自带 `tar.exe` 打包成 `media.tar.gz`（缺失时退回 `Compress-Archive`）。
- 每次备份一个目录，内含 `SHA256SUMS`。
- 保留策略双重上限：先按份数（默认 7），再按总大小（默认 2GB）；超出时删除最旧的，**不会写满 C 盘**。

恢复步骤：

```powershell
.\stop-service.ps1
# 1) 数据库（保留旧库以备回退）
Move-Item C:\cinema\data\cinema.db C:\cinema\data\cinema.db.broken -Force -ErrorAction SilentlyContinue
Remove-Item C:\cinema\data\cinema.db-wal, C:\cinema\data\cinema.db-shm -Force -ErrorAction SilentlyContinue
Copy-Item C:\cinema\backup\backup-20261215-033000\cinema.db C:\cinema\data\cinema.db
# 2) 海报
Remove-Item C:\cinema\media -Recurse -Force -ErrorAction SilentlyContinue
tar.exe -xzf C:\cinema\backup\backup-20261215-033000\media.tar.gz -C C:\cinema
# 3) 启动并验证
.\start-service.ps1
Invoke-WebRequest http://127.0.0.1:8099/healthz -UseBasicParsing
```

### 升级与回滚

```powershell
# 升级（发布包里替换了新版 cinema.exe 后）
.\install-service.ps1 -SkipStart      # 会停服务、备份旧 exe、替换、注册并启动
# 或手动：.\stop-service.ps1 → 覆盖 bin\cinema.exe → .\start-service.ps1

# 回滚到上一个二进制
.\stop-service.ps1
Copy-Item C:\cinema\bin\cinema.exe.bak C:\cinema\bin\cinema.exe -Force
.\start-service.ps1
```

回滚只换二进制；数据库是向前兼容的增量迁移（当前 schema v1），恢复到旧版前建议先用 `backup.ps1` 留一份快照。

### 端口与 TLS（未定，先不动）

- 当前：只监听 `127.0.0.1:8099`（HTTP），不对外暴露；`CINEMA_SECURE_COOKIE=false`。
- 80 端口空闲、443 被 Caddy 占用且**不要修改 Caddy**。等对外路线确认后，只改配置不改代码：
  - 若走 Caddy：由 Caddy 反代到 `127.0.0.1:8099`，然后 `CINEMA_SECURE_COOKIE=true`、`CINEMA_TRUST_PROXY=true`；
  - 若走 80 端口：把 `CINEMA_ADDR` 改为 `127.0.0.1:8099` + 另加反代（推荐），或在确认风险后改为 `0.0.0.0:80` 并手动放行防火墙；
  - `CINEMA_BASE_URL` 与端口同步修改，改完重启服务。
- 因此安装脚本默认不监听公网、也不改防火墙。

### 防火墙（脚本不自动修改）

需要手动放行时（仅当确定要直连，而不是走反向代理）：

```powershell
New-NetFirewallRule -DisplayName "Cinema 8099" -Direction Inbound -Protocol TCP -LocalPort 8099 -Action Allow
# 删除：Remove-NetFirewallRule -DisplayName "Cinema 8099"
```

若只通过本机 Caddy 反代，则**无需**任何入站规则（Caddy 与 cinema 都只走回环）。

### Windows 侧本地校验（无外网、无 Go）

- 发布包含 `cinema.exe.sha256`，可用 `Get-FileHash .\cinema.exe -Algorithm SHA256` 对比。
- `.\cinema.exe -version` 可直接确认二进制可运行（不依赖 Go 环境）。
- `.\install-service.ps1 -SkipStart` 后可先手动前台运行排查：
  `$env:CINEMA_CONFIG='C:\cinema\config\cinema.env'; & C:\cinema\bin\cinema.exe`

## 数据模型与索引

```
users(id, username, username_key, display_name, password_hash, space_id, created_at, updated_at, deleted_at)
spaces(id, name, invite_code_hash, invite_expires_at, invite_used_at, invite_used_by, created_at, updated_at, deleted_at)
movies(id, space_id, title, year, director, tmdb_id, poster_400, poster_800, poster_remote, watched_on,
       created_by, created_at, updated_at, deleted_at)
comments(id, movie_id, user_id, body, created_at, updated_at, deleted_at)
sessions(id, token_hash UNIQUE, user_id, ip, user_agent, created_at, expires_at)
```

- 所有业务表都有 `deleted_at`（软删除），查询一律带 `deleted_at IS NULL`；回收站与恢复只翻转该字段。
- 覆盖索引：
  - `idx_movies_space_watched (space_id, watched_on DESC, id DESC, title, year, director, poster_400, poster_800, poster_remote) WHERE deleted_at IS NULL` —— 历史列表排序、周分组取数、首页计数都走它。
  - `idx_movies_space_deleted (space_id, deleted_at, watched_on DESC, id DESC) WHERE deleted_at IS NOT NULL`。
  - `idx_comments_movie_created (movie_id, created_at, id, user_id, body) WHERE deleted_at IS NULL` —— 单部电影的聊天按时间正序。
  - `idx_users_username_key`、`idx_users_space`、`idx_sessions_expires`。
- SQLite 开启 `journal_mode=WAL`、`synchronous=NORMAL`、`busy_timeout=5000`、`foreign_keys=ON`；进程优雅退出时做一次 `wal_checkpoint(TRUNCATE)`。

## 安全设计

- **密码**：argon2id（m=64MiB, t=2, p=min(CPU,4)），PHC 字符串存库；校验用常量时间比较；未知用户也会跑一次等价的哈希，减少用户名枚举的时序差异。
- **会话**：Cookie 里是 32 字节随机 token，库中只存 `sha256(token)`；`HttpOnly` + `SameSite=Lax` +（生产）`Secure`，默认 30 天；服务端每小时清理过期会话。
- **邀请码**：8 位字符（去掉易混淆字符）、只存哈希、一次性（`invite_used_at`）、有有效期；兑换在 `_txlock=immediate` 事务中完成，避免并发重复使用；空间人数上限 2 在事务内校验。
- **CSRF**：双提交 Cookie（`cinema_csrf`，HttpOnly）+ 表单隐藏字段或 `X-CSRF-Token` 头，所有非 GET 请求统一校验（multipart 在中间件里受限解析后取字段）。
- **XSS**：全部走 `html/template` 自动转义；前端只使用 `textContent` 构造来自 TMDB 的文案；CSP 为 `default-src 'self'`，仅放行 `api.themoviedb.org`（connect）与 `image.tmdb.org`（img）。
- **上传**：`MaxBytesReader` 限体积 → 魔数嗅探只允许 JPEG/PNG/WebP/GIF → `image.DecodeConfig` 限制 60–8000px、≤40MP → 重新编码（去除隐藏元数据）。文件按随机目录存放，`media.Abs()` 拒绝任何越界路径；媒体响应要求已登录。
- **限流**：按 IP 的令牌桶，登录/注册额度更严；超限返回 429 + `Retry-After`。
- **响应头**：CSP、`X-Content-Type-Options: nosniff`、`X-Frame-Options: DENY`、`Referrer-Policy: no-referrer`、`Permissions-Policy`、`COOP`；HSTS 由 Nginx 负责。
- **systemd**：专用用户、`ProtectSystem=strict`、`PrivateTmp`、`NoNewPrivileges`、`CapabilityBoundingSet=`、`SystemCallFilter=@system-service` 等。

## 性能

- 首屏 HTML 约 5–6 KB（未压缩），服务端模板一次性预解析，静态资源启动时预压缩并计算 ETag。
- 前端 JS：`app.js` 原始 ~16 KB，**gzip 约 4.9 KB**（预算 60 KB）；CSS gzip 约 4.6 KB。测试里有一条断言守这个预算。
- 本地 300 次 `GET /`（含 DB 查询与模板渲染）实测 **P50 ≈ 1.2 ms，P95 ≈ 1.7 ms**，远低于 100 ms 预算。
- 海报 `<img>` 固定 `aspect-ratio: 2/3` + `width/height` 属性避免布局抖动，列表与历史缩略图 `loading="lazy"`；图片 URL 带 `?v=<updated_at>`，可 `immutable` 缓存一年。

## 图片管线与 WebP 说明

Go 标准库只能解码 WebP，不能编码。本项目没有引入 cgo/libwebp，而是使用纯 Go 的
[`github.com/HugoSmits86/nativewebp`](https://github.com/HugoSmits86/nativewebp)（MIT，VP8L 无损编码），因此：

- `CGO_ENABLED=0` 即可构建真正的静态二进制，部署不需要 gcc 或 libwebp；
- 编码失败（极端输入）自动回退到标准库 JPEG（`CINEMA_POSTER_FORMAT=jpeg` 可强制走 JPEG）；
- 无损 WebP 的文件体积略大于有损 WebP；对 800×1200 的剧照通常在数百 KB 量级，若更在意体积可切到 JPEG 兜底。

## 目录结构

```
cmd/cinema/            程序入口（配置加载、Windows 服务托管、日志、备份子命令、优雅退出）
internal/config/       环境变量 + CINEMA_CONFIG 文件配置与校验
internal/logging/      按大小轮转的日志写入器
internal/store/        SQLite 打开/迁移、VACUUM INTO 备份、users/spaces/movies/comments/sessions
internal/auth/         argon2id、token/邀请码、CSRF 常量时间比较、限流器
internal/media/        图片校验 → 400/800 WebP（JPEG 兜底）、路径安全
internal/web/          HTTP 路由、中间件、模板、视图模型、表单校验
internal/web/templates/ 布局 + 首页/历史/编辑/邀请/登录/注册/错误页
internal/web/static/    app.css、app.js、favicon、离线演示海报
tools/genposters/      生成离线演示海报的构建期小工具
deploy/                env 样例、systemd 单元、Nginx、备份脚本、安装脚本
deploy/windows/        Windows：sc.exe 安装/卸载/启停、备份计划任务、配置样例
```

运行时模式：

- Linux：systemd 直接托管 `bin/cinema`，日志写 journald（或 `CINEMA_LOG_FILE`）。
- Windows：`sc.exe` 注册为服务，程序内部通过 `golang.org/x/sys/windows/svc` 与 SCM 通信；控制台方式也能直接运行，便于排障。
- `cinema -backup-dest <path>`：一次性生成一致性数据库快照（Windows 备份脚本使用，Linux 也可用）。

## 已知限制 / 需要你准备的东西

1. **TMDB API Key**：在 `CINEMA_TMDB_API_KEY` 填入（或让成员在浏览器侧使用同一份配置）。没有 Key 时只能使用内置离线候选，无法搜索真实片库。
2. **CORS 降级**：TMDB 图片 CDN 若不允许跨域读取，海报会以远程 URL 形式保存，浏览器直接加载；此时页面会访问 `image.tmdb.org`（服务端仍零外网请求）。
3. **无 JS 环境**：加电影依赖浏览器端搜索，因此该功能需要 JS；登录、历史、编辑、删除等表单在无 JS 时仍可用。
4. **两人上限**：空间固定两人，第三个人即使拿到新邀请码也会被拒绝（服务端在事务内校验人数）。
5. **备份恢复**沿用 SQLite 文件级恢复，未做 PITR；如需历史任意时间点恢复请配合文件系统快照。

## 许可证提示

引入的依赖：`modernc.org/sqlite`（BSD-3-Clause）、`golang.org/x/crypto`、`golang.org/x/image`（BSD-3-Clause）、`github.com/HugoSmits86/nativewebp`（MIT）。均为宽松许可证，可商用；发布二进制时请保留相应的版权与许可声明。

## Contributing

Contributions are welcome. Please open an issue to discuss major changes before submitting a pull request.
