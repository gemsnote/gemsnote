# 安装和部署指南

当前服务端使用 PostgreSQL。数据库中的附件记录不包含文件实体，备份和恢复时也要保留 `files/`。开发中的 AI 扩展由后续版本发布。

## 容器日志

当前源码构建镜像只将运行日志保存到文件，不向容器标准输出复制。Compose 默认将宿主机 `./logs` 挂载到 `/opt/gemsnote/logs`；运行时可用 `GEMSNOTE_LOGS_DIR=/absolute/path/logs` 指定目录。服务端为 `server/server.log`，统一 worker 为 `worker/worker.log`，日志追加写入，重建容器不清空。启动异常和进程标准错误也进入对应文件。入口脚本使用 exec，容器终止信号可正常传递。

使用 `tail -F logs/server/server.log logs/worker/worker.log` 查看，`docker logs` 不再提供程序日志。挂载目录需可写；默认入口会为 worker 日志子目录设置 worker 用户权限。自行指定容器 UID 时需预先安排目录权限。日志尚不自动轮转，应配置宿主机日志轮转（例如 copytruncate）和保留周期。历史 1.x 发布镜像仍按其自身入口脚本处理日志，挂载新日志卷不会自动改变旧镜像行为。

## 配置文件

- `conf/app.conf-default`：统一的 PostgreSQL 默认模板，含会话、登录限流等公共设置。
- 源码中的 `conf/app.conf` 是指向 `app.conf-default` 的相对符号链接，编辑任一文件会修改同一份内容。需要本地私有配置时先将链接替换为普通副本；不支持符号链接的 checkout 也可复制模板作为 `app.conf`。
- `conf/app.conf-docker`：模板的普通副本，PostgreSQL 主机为 `postgres`、Redis 主机为 `redis`，并启用 AI（运行前配置密钥），由 Compose 挂载到容器内 `conf/app.conf`。

Docker 构建不需要本地 `app.conf`，该路径不进入构建上下文；Dockerfile 会从默认模板生成容器内的实际配置。Release 打包同样从模板生成普通的 `app.conf`，避免 Windows 解压后的符号链接兼容问题。实际部署时修改密码、密钥和站点地址；模板与 Docker 副本需同步维护公共设置。

MCP 默认启用，复用现有 AI 加密主密钥及 Redis。服务地址由管理员在网页中直接配置，支持 HTTP/HTTPS，使用系统 DNS 和代理设置，不另设地址白名单或 DNS/IP 过滤。具体步骤、公共／个人凭据流程和限制见 [MCP 配置与接口](development/MCP.md)。

## 部署前准备

1. 备份数据库、`files/` 和 `public/upload/`，升级期间停止旧服务写入。
2. 修改 `app.secret`，并设置真实的 `site.url`、数据库密码和 HTTPS。
3. 确保运行账号对 `files/` 有读写权限。

Gemsnote 在 PostgreSQL 的 `gemsnote_schema_migrations` 表记录数据库迁移版本。

## 一、使用 Release 包部署

Release 包包含服务端、Web 前端、数据库文件和文档。包名为：

```text
gemsnote-linux-amd64-v<version>.tar.gz
gemsnote-linux-arm64-v<version>.tar.gz
gemsnote-darwin-amd64-v<version>.tar.gz
gemsnote-darwin-arm64-v<version>.tar.gz
gemsnote-windows-amd64-v<version>.zip
```

### Linux 和 macOS

```bash
tar -xzf gemsnote-<os>-<arch>-v<version>.tar.gz
cd gemsnote
mkdir -p files public/upload
```

macOS 首次运行若被系统拦截，在“系统设置 → 隐私与安全性”中允许该程序。

### Windows

解压 ZIP 后进入 `gemsnote` 目录：

```bat
mkdir files
mkdir public\upload
```

`run.bat` 首次运行使用 `mklink /J` 创建运行时目录联接。若失败，请以管理员身份运行一次或启用 Windows 开发人员模式。

完成下方 PostgreSQL 配置后再启动服务。Linux/macOS 执行
`./run.sh`，Windows 执行 `run.bat`。

Release 默认 `http.addr=0.0.0.0`、`http.port=9000`，会监听所有 IPv4 网卡。
`http://127.0.0.1:9000` 只是本机访问地址，不表示仅本机可连接。
仅本机使用或同机反向代理部署时将 `http.addr` 设为 `127.0.0.1`；远程访问需配置
防火墙和 HTTPS。此处与 Compose 将宿主机端口绑定到 `127.0.0.1` 的默认行为不同。

### Release + PostgreSQL

创建用户和空数据库：

```sql
CREATE USER gemsnote WITH PASSWORD '请替换为强密码';
CREATE DATABASE gemsnote OWNER gemsnote;
```

编辑 `conf/app.conf`：

```ini
db.type=postgresql
db.host=127.0.0.1
db.port=5432
db.dbname=gemsnote
db.username=gemsnote
db.password=请替换为强密码
```

也可使用 `db.url` 配置 PostgreSQL URL 或参数式 DSN。按实际访问地址修改
`site.url`。仓库默认 `app.secret` 技术上可以启动，但正式或生产使用必须在首次
启动前将它改为随机长字符串。

配置完成后直接运行 `run.sh` 或 `run.bat`。Gemsnote 首次连接真正的空数据库时
会自动执行 Release 包中的 `database/schema.sql` 和 `database/seed.sql`。如果已有
schema，但 `public` 下所有业务基础表仍为空，也会补做初始化（忽略版本记录表）。
只要其中任意业务表已有数据，就不会自动导入 seed。普通新安装无需手工导入 SQL；
已有业务数据的数据库不会导入 seed。

## 二、使用 Docker Compose 部署

仓库当前提供：

- `docker-compose.yml`：直接使用 GHCR 发布镜像 + PostgreSQL 18，无本地构建；
- `docker-compose.build.yml`：当前源码构建 + PostgreSQL 18，默认启动邮件及 AI 的统一 worker；

Web 默认只发布到宿主机 `127.0.0.1:9000`。
镜像构建不会带入本地 `conf/app.conf`、Compose 专用配置、`files/` 或 `public/upload/` 中的数据；镜像内的 `conf/app.conf` 来自 `conf/app.conf-default`。Compose 在运行时挂载对应配置及文件目录，因此部署前仍需编辑宿主机上的配置并备份持久化数据。

### 使用 GHCR 发布镜像

正式版本镜像发布在 `ghcr.io/gemsnote/gemsnote:<版本>`。推荐使用默认 `docker-compose.yml`。
从对应 Release 下载 Source code 压缩包并解压，进入其根目录；不需要编译源码，
但必须提供宿主机上的 Compose、配置及 SQL 文件，不能只下载镜像。

首次启动前创建 `.env`（不要提交真实密码）：

```dotenv
GEMSNOTE_VERSION=2.0.0
GEMSNOTE_POSTGRES_PASSWORD=请替换为强密码
```

编辑 `conf/app.conf-docker`，设置同样的 `db.password`、随机 `app.secret`
和实际 `site.url`，保留 `db.host=postgres`。`.env` 不会自动修改应用配置。
所需文件为 `docker-compose.yml`、`conf/app.conf-docker`、
`database/schema.sql`、`database/seed.sql`：

```bash
mkdir -p files public/upload
docker compose config --quiet
docker compose pull
docker compose up -d
docker compose ps
docker compose logs -f gemsnote
```

数据库通过健康检查后才启动应用。持久化路径与下面的源码 Compose 相同；不要同时
运行两套 Compose 访问同一个数据库数据目录。默认文件没有 `build` 配置。
升级时备份数据，更新 `.env` 中的版本并检查新版本配置，再执行 `pull` 和 `up -d`。
已有库改密码需要先执行 `ALTER ROLE`，再同步修改 `.env` 和应用配置，不能仅改环境变量。

发布镜像使用 `docker-compose.yml`；本地源码构建使用 `docker-compose.build.yml`，生成 `gemsnote:${GEMSNOTE_VERSION:-2.0.0}`，避免覆盖发布镜像标签。

### Docker + PostgreSQL

首次启动前创建应用文件持久化目录：

```bash
mkdir -p files public/upload
```

```bash
docker compose -f docker-compose.build.yml up -d --build
docker compose -f docker-compose.build.yml ps
docker compose -f docker-compose.build.yml logs -f gemsnote
```

数据库挂载的宿主机父目录是 `./data`；当前 PostgreSQL 18 镜像的实际数据库目录是
`./data/18/docker`。`schema.sql` 和 `seed.sql` 只在空数据目录首次启动时执行。
首次启动前修改密码，需同步修改 Compose 的 `POSTGRES_PASSWORD` 与
`conf/app.conf-docker` 的 `db.password`。数据库已经初始化后，修改
`POSTGRES_PASSWORD` 不会改变数据库内的密码；应先在 PostgreSQL 中执行
`ALTER ROLE gemsnote WITH PASSWORD '新密码';`，再更新这两处配置。

### Docker 持久化文件

Compose 文件默认挂载附件和上传目录：

```yaml
      - ./files:/opt/gemsnote/files
      - ./public/upload:/opt/gemsnote/public/upload
```

备份和恢复时应保留 `files/` 与 `public/upload/` 的相对路径。遗漏实体文件会导致数据库记录存在但文件无法访问。

## 三、从源码部署

### Linux、macOS 和 Windows

需要 Go 1.25+（官方 MCP SDK 的最低要求，CI/Docker 同步使用 Go 1.25）、Node.js 22 和 PostgreSQL。
推荐从源码构建完整 Release 后运行，避免遗漏 Revel 运行时资源。Linux/macOS 使用 Bash；
Windows 使用 Git Bash（需 Go、Node.js、zip 均在 PATH），构建 Windows 原生包：

```bash
git clone <repository-url> gemsnote
cd gemsnote
npm ci --prefix frontend
npm test --prefix frontend
npm run build --prefix frontend
go test ./...
scripts/build-release.sh linux amd64 "$PWD/release"
```

按目标平台将 `linux amd64` 改为 `linux arm64`、`darwin amd64`、`darwin arm64`
或 `windows amd64`。解压产物后按 Release 章节配置 PostgreSQL，再运行 `run.sh` / `run.bat`。
在 WSL 构建 Windows 包时同样显式指定 `windows amd64`，不要使用 WSL 的 Linux 产物。

脚本使用仓库内 `go run ./app/cmd build . <临时目录> prod` 生成入口，再编译 `./app/tmp`。
本地命令只实现 `build`，不要改为 `./app/cmd run`；也不要使用外部 Revel CLI 替代，
否则会绕过仓库对 `data/`、`docs/`、`tmp/`、`files/` 的扫描排除规则。
输出目录使用绝对路径，完整依赖与手工构建步骤见[发布文档](development/RELEASE.md)。

### 源码 + PostgreSQL

创建空数据库，把 `conf/app.conf` 的 `db.type` 设为 `postgresql` 并填写连接信息，
然后直接启动。Gemsnote 会在首次连接真正的空数据库时自动应用
`database/schema.sql` 和 `database/seed.sql`；已有 schema 但所有业务表为空时也会补初始化，
三个平台都无需手工导入。已有业务数据不会补导 seed。默认
`app.secret` 可以启动，但正式或生产使用必须在首次启动前更换。

## 验证、备份和安全

部署或升级后至少验证：账号登录、笔记本和笔记、Markdown、图片、头像、附件、共享笔记与同步，以及：

```bash
curl http://127.0.0.1:9000/api2/system/version
```

升级前停止写入，同时备份数据库、`files/`、`public/upload/` 和实际配置。PostgreSQL 使用 `pg_dump`。数据库端口不要暴露到公网，Web 服务通过反向代理提供 HTTPS，启用 HTTPS 后将 `cookie.secure=true`。

### 附件或图片文件缺失

附件元数据存在不代表文件已恢复。若下载返回 `404 fileNotFound`，查看服务端日志中的
`Download file missing` 及其 `path`，检查该路径对应的文件是否位于应用根目录下，
以及 `files/`、`public/upload/` 的挂载和读取权限。路径是目录而非普通文件时也返回 404；
打开或读取文件属性失败时返回 `500 fileReadFailed`，日志会保留具体原因。

恢复原实例的文件目录时需保留相对目录结构，
不能只恢复数据库，也不要删除附件元数据来掩盖文件丢失。补齐文件后可重新下载，
无需重新导入数据库。

## 四、测试与自动化构建

源码修改后，在仓库根目录运行基础检查：

```bash
npm ci --prefix frontend
npm test --prefix frontend
npm run build --prefix frontend
go test ./...
```

数据库 CRUD 测试需要按[数据库访问指南](development/DATABASE_ABSTRACTION_README.md)设置对应的集成测试环境变量。服务端的 GitHub Actions 会在每次 push 和 Pull Request 中执行前端测试、Go 测试、构建校验和 Docker 构建。

推送与应用版本一致的 `MAJOR.MINOR.PATCH` Git 标签（如 `1.0.0`，不带 `v`）后，Actions 会构建 Release 包并发布同名 GHCR 多架构镜像，也可以手动指定已有 tag 发布。标签须指向包含新版工作流的提交；构建产物文件名仍使用 `-v<version>`。本地构建、tag 要求及发布产物详见[自动化构建与发布](development/RELEASE.md)。

## 后台任务服务

`gemsnote-worker` 是使用 Asynq 的独立 Go 后台进程，默认邮件模式负责邮箱验证、更换邮箱和找回密码等任务。服务端负责校验、渲染模板并入队，worker 通过 SMTP 投递。邮件模式下 Redis 保存任务队列和发送状态，笔记及用户数据仍在业务数据库中。不启用邮件 worker 不影响笔记功能，但新用户无法收到验证邮件，邮箱修改和找回密码也无法发送邮件。开发中的 AI 模式需要单独的 worker 进程，见[可选 AI Agent](#可选-ai-agent开发中)。

### Docker 启动 worker

三个 Compose 文件都提供可选的 `mail` profile。使用 GHCR 镜像：

```bash
docker compose --profile mail up -d
```

这会增加 `redis` 和 `gemsnote-worker` 两个服务。`gemsnote` 和 `gemsnote-worker` 使用同一个 `ghcr.io/gemsnote/gemsnote:${GEMSNOTE_VERSION}` 镜像，分别运行在独立容器中。默认入口 `/opt/gemsnote/docker-entry-server.sh` 启动 Go 服务端；worker 通过 Compose 覆盖入口为 `/opt/gemsnote/docker-entry-gemsnote-worker.sh`，以非 root 用户启动 Asynq。两个容器都通过 `redis://redis:6379/0` 连接邮件队列。新版本发布前，本地测试使用源码 Compose：

```bash
docker compose -f docker-compose.build.yml up -d --build
```

Redis 不发布宿主机端口，任务队列使用独立的 `mail-redis-data` 卷持久化。排查发送失败：

```bash
docker compose --profile mail logs --tail=100 gemsnote-worker redis
```

源码部署时给这些命令加对应的 `-f` 参数。仅重建 Go 服务端镜像不会启动 Asynq，必须启用 `mail` profile。

`mail` profile 在三个 Compose 文件中默认关闭。服务端和 worker 是两个独立容器，需同时使用同一版本镜像；worker 不挂载业务配置、附件或图片目录。其入口脚本以 UID 10001 运行，默认并发数为 2，Compose 停止宽限期为 45 秒。需要调整并发时，可为 `gemsnote-worker` 服务设置 `command: ["-concurrency", "4"]`。

### Release 和源码启动 worker

Release 包附带原生可执行文件 `bin/gemsnote-worker`（Windows 为 `.exe`），无需 Python 环境。准备 Redis，在 Release 解压目录运行：

```bash
export GEMSNOTE_MAIL_REDIS_URL='redis://127.0.0.1:6379/0'
./bin/gemsnote-worker -concurrency 2
```

Windows PowerShell：

```powershell
$env:GEMSNOTE_MAIL_REDIS_URL = 'redis://127.0.0.1:6379/0'
.\bin\gemsnote-worker.exe -concurrency 2
```

源码部署可在项目根目录运行 `go build -o /tmp/gemsnote-worker ./gemsnote-worker`，设置同一环境变量后执行该文件。`-concurrency` 默认为 2；默认邮件模式只需 Redis 和 SMTP，不连接业务数据库，也不读取 `app.conf`。

将 worker 配置为系统服务长期运行。Go 服务端也必须配置同一个 `GEMSNOTE_MAIL_REDIS_URL`，或在 `conf/app.conf` 的全局配置段设置：

```ini
mail.redis_url=redis://127.0.0.1:6379/0
```

环境变量优先于配置文件。可使用 `redis://:密码@主机:端口/数据库编号`。不要将 Redis 暴露到公网；其中短暂保存邮件正文、验证链接和 SMTP 凭据。敏感任务内容最多保存 10 分钟，发送完成后删除；发送状态保留 24 小时。Windows 可运行原生 Go worker，Redis 可部署在 Docker 或 Linux 主机。

登录限流默认复用邮件 Redis，使用独立的 `gemsnote:login:` 键前缀和自动过期计数，多实例共享限制。可通过 `GEMSNOTE_LOGIN_REDIS_URL` 或 `login.redis_url` 指定独立 Redis（环境变量优先）。账号及 IP 以摘要保存；Redis 故障时记录告警并降级为有容量上限的进程内计数。超过失败次数限制时返回 HTTP 429。

服务端读取 `mail.redis_url` 后需要重启；worker 始终通过自己的 `GEMSNOTE_MAIL_REDIS_URL` 环境变量连接 Redis。两者必须指向同一主机、端口和数据库编号。Linux/macOS 可由系统服务管理进程，Windows 可由服务管理工具启动 worker；`run.sh` / `run.bat` 只启动 Web 服务端。

### SMTP 与站点地址

管理员在 Web 笔记页面左下角点击头像 → **管理** → **站点与邮件**，填写站点 URL、SMTP 主机、端口、用户名、密码和 SSL。

- 站点 URL 应是用户实际可以访问的 HTTPS 地址，用于生成验证链接。
- SMTP 用户名同时作为发件地址，必须是有效邮箱。
- SSL 开启表示隐式 TLS（通常为 465）；关闭表示使用 STARTTLS（通常为 587）。不允许明文传输 SMTP 密码。
- 自建 CA 可为 worker 配置 `SSL_CERT_FILE`；不要关闭证书验证。
- 账号页发送验证邮件可以检查完整发送链路。入队成功不等于送达收件箱；`sent` 表示 SMTP 服务器已接受邮件，仍可能进入垃圾邮件或随后退信。

验证邮件语言跟随触发操作时的界面语言。新账号及当前邮箱验证链接有效 48 小时，修改邮箱链接有效 2 小时；新用户验证邮箱后设置密码的凭据有效 2 小时。站点地址必须指向生成验证记录的同一实例，错误地址会让链接在另一个实例被报告为无效。用户操作见[快速开始](QUICK_START.md#账号与邮箱)。

### 发送状态与故障排查

页面显示 `queued`（排队）、`sending`（发送中）、`sent`（SMTP 已接受）和 `failed`（失败）。账号页可重新查询发送结果；管理员也能查看自己管理的账号的邮件任务。查看 worker 日志时可用任务 ID 对应页面结果。

| 错误或现象 | 检查内容 |
| --- | --- |
| `mailQueueNotConfigured` | 服务端的 Redis 环境变量或 `mail.redis_url` 是否已配置。 |
| `mailQueueUnavailable` | Redis 是否运行，两端连接地址、密码、数据库编号及容器网络是否一致。 |
| `mailNotConfigured` | 管理页面的 SMTP 主机、端口、用户名和密码是否完整。 |
| `mailConnectionFailed` | worker 到 SMTP 的网络、端口与 SSL 模式、证书和自建 CA 配置。 |
| `mailAuthenticationFailed` | SMTP 用户名、密码或邮件服务商授权凭据。 |
| `mailRecipientRejected` | 收件地址及服务商的收件人限制。 |
| `mailDeliveryFailed` | SMTP 投递失败或中断后的结果不确定；检查日志后由用户手动重发。 |
| 长时间排队或 `mailTaskExpired` | 是否启用了 `mail` profile、worker 是否运行并连接到同一 Redis、任务是否超过 10 分钟。 |

敏感任务内容最多保留 10 分钟，处理完成后删除；发送状态保留 24 小时。整个 SMTP 会话限时 30 秒。SMTP 失败不自动重发，Redis 基础设施错误最多重试 3 次；若进程中断后无法确认邮件是否已投递，将标记失败供用户手动重发，避免自动重复投递。每个账号发送验证邮件有 60 秒间隔限制。

管理员创建账号成功但邮件发送失败时，不要重复创建用户。修复配置后，在用户管理点击“邮箱未验证”确认重发，或让用户使用登录页的“找回密码”。邮件已被 SMTP 接受仍可能进入垃圾邮件或发生后续退信。

### 从旧任务服务升级

Asynq 与 Celery 的任务协议不兼容。先暂停创建账号、发送验证邮件等入队操作，保持旧 worker 运行直至旧任务处理完成，再同时升级服务端和 worker；不要混用新旧版本。无法处理的旧任务不会自动转入新队列，升级后通过页面重新发送。

切换时停止旧 Compose 项目，避免旧 `mail-redis` 与新 `redis` 同时使用同一个数据卷。以下以源码 PostgreSQL 部署为例：

```bash
docker compose -f docker-compose.build.yml down --remove-orphans
docker compose -f docker-compose.build.yml up -d --build
```

GHCR 部署使用 `docker compose --profile mail down --remove-orphans`，随后 `docker compose --profile mail pull` 和 `docker compose --profile mail up -d`。保持原来的项目名和部署目录，不要使用 `down -v`；服务名改为 `redis`，已有 `mail-redis-data` 卷名保留，避免丢失队列。此操作会短暂停止服务。

此前的 `mail-worker` 服务现已改名为 `gemsnote-worker`，可执行文件统一为 `gemsnote-worker`，入口脚本为 `docker-entry-gemsnote-worker.sh`。已使用 Asynq 的实例只需更新部署配置、重新构建或拉取镜像，再执行 `docker compose --profile mail up -d --remove-orphans`（源码部署加对应 `-f` 和 `--build`）；这会移除旧服务容器。邮件队列、Redis 数据卷和 `GEMSNOTE_MAIL_REDIS_URL` 配置不变，未处理的 Asynq 任务可继续消费。Release 部署需同步更新系统服务中的程序路径。

## 可选 AI Agent（开发中）

Web 当前使用客户端 Agent 和服务端 LLM 代理，需要 PostgreSQL、Redis 与下述 AI 加密和模型地址配置。Web 模型代理直接处理请求。AI Worker 继续处理当前 Desktop/Mobile 的旧任务流程，配置和架构见 [客户端 Agent](development/AI_CLIENT_HARNESS.md)。

AI 计划在 2.x 及以后版本发布，1.x 发布镜像不包含以下功能。当前测试应从包含 AI 实现的源码构建镜像/Release；未来发布版本由维护者指定。发布镜像的普通部署默认关闭 AI；源码构建测试配置默认启用 AI。

Web 进程负责鉴权、配置管理、事件订阅和用户批准后的事务保存；统一 `gemsnote-worker -mode all` 进程负责邮件投递和 AI 模型任务，读取与 Web 相同的 app.conf。worker 无需挂载笔记文件目录。也可保留 mail 或 ai 单独模式部署。

开发中的复制/移动业务实现由 Web 执行，当前仍未向客户端开放。文件复制要求 Web 可写 `files`，文件系统允许同目录硬链接发布；不支持时返回复制失败，不覆盖已有文件。多个 Web 副本须共用同一份笔记文件存储。AI worker 不参与文件读写，无需增加文件卷或文件权限。

Web 启动时及之后每分钟检查附件准备记录，每轮最多 100 条，单轮限时 5 秒。数据库提交后会同时消耗对应准备记录；超过 24 小时仍未提交且没有当前/历史引用的文件才允许回收。此清理在 AI 关闭或模型密钥不可用时仍运行，不依赖模型 worker。备份和恢复时保持业务数据库与 `files` 一致，不单独删除准备记录或对应文件。

配置细节、预算、凭据备份和轮换见 [AI 配置指南](development/AI.md#服务端配置)。主密钥使用随机 32 字节，以 base64 编码后放入版本化 JSON 对象；它与用户填写的模型 API key 不同。主密钥与数据库分开备份，丢失后原有供应商凭据无法解密。不要将真实环境文件提交或打包。

AI 助手的请求限额在账号的 AI 模型配置中设置，默认不限额；无需在 app.conf 或环境变量中设置 ai.limits。模型上下文容量也在模型配置中维护，助手自动压缩超长对话。

### 源码 Docker Compose

本地运行编辑 `conf/app.conf-docker`，或准备独立的私有 `app.conf`。服务端和统一 worker 都读取同一份挂载配置；配置样例：

```ini
db.type=postgresql
db.url=postgres://gemsnote:gemsnote@postgres:5432/gemsnote?sslmode=disable
mail.redis_url=redis://redis:6379/0
ai.enabled=true
ai.active_key=v1
ai.keys={"v1":"替换为随机32字节的标准base64编码"}
ai.origins=https://api.openai.com
ai.private_origins=
ai.allow_fake_ip=false
ai.attachment_origins=
```

`db.url` 可省略，服务端和 worker 此时都使用同文件中的 `db.host`、`db.port`、`db.dbname`、`db.username`、`db.password`。显式 URL 中的凭据须 URL 编码。修改数据库密码时还须同步 PostgreSQL 实际角色密码。私网模型使用 `ai.private_origins`，容器内 localhost 指该容器自身。若宿主机的可信 TUN 代理把公网模型域名解析成 `198.18.0.0/15` 合成地址，可设置 `ai.allow_fake_ip=true`；仅对已列入 `ai.origins` 的 HTTPS 目标生效，仍校验目标域名的 TLS 证书并拒绝重定向。默认关闭，无需固定模型服务器 IP。

```bash
# 构建始终使用仓库默认模板，不带入运行时私有配置。
docker compose -f docker-compose.build.yml build
# 运行时可覆盖配置挂载路径，两个进程使用同一文件。
GEMSNOTE_CONFIG=/absolute/path/to/app.conf docker compose -f docker-compose.build.yml up -d
GEMSNOTE_CONFIG=/absolute/path/to/app.conf docker compose -f docker-compose.build.yml logs --tail=100 gemsnote-worker gemsnote
```

未设置 `GEMSNOTE_CONFIG` 时挂载 `conf/app.conf-docker`。它只影响运行时挂载，不是 Docker 构建参数；构建仍从 `app.conf-default` 生成镜像内配置。配置文件只读挂载、必须事先存在，并允许容器 worker 用户（UID 10001）读取；入口脚本不会更改宿主机配置文件的权限。修改后重新创建/重启服务端和 worker。

`docker-compose.build.yml` 默认启动 PostgreSQL、Redis、服务端和统一 `gemsnote-worker`，不使用 profile。worker 使用 `-config conf/app.conf -mode all -concurrency 2`，邮件和 AI 各有独立队列及 2 个处理槽。终止时等待两类任务收尾；任一处理器失败会取消另一处理器并退出，供容器重启。worker 只解析配置，不执行 Web 启动或数据库迁移。

本地镜像标签由 `GEMSNOTE_VERSION` 指定，默认 `2.0.0`，应与 `app/version/VERSION` 一致；镜像版本标签也使用同一值。AI 从 2.x 开始提供，已发布的 1.x 镜像不包含本次 AI 实现。现有环境变量覆盖仍为原生部署和测试保留，本地 Compose 无需传递应用配置环境变量。

构建测试会自动执行数据库迁移，即使 AI 关闭也可能新增 AI 表与迁移记录。请在独立目录使用独立数据库和文件存储测试；不要让旧发布实例与新版构建共用 `./data`。关闭 AI 不会撤销迁移。2.x 镜像中的 AI 默认关闭，启用前须按 [AI 配置](development/AI.md)设置主密钥、模型出站白名单及 Redis。

### Release / 原生进程

从包含 AI 的源码构建 Release 后，先让 Web 启动完成数据库迁移；给 Web 与独立 AI worker 配置同一组 `GEMSNOTE_AI_ENABLED=true`、`GEMSNOTE_AI_KEYS`、`GEMSNOTE_AI_ACTIVE_KEY`、`GEMSNOTE_AI_ORIGINS`（或私网白名单）、`GEMSNOTE_DB_URL` 和 `GEMSNOTE_MAIL_REDIS_URL`。原生进程使用 `GEMSNOTE_DB_URL`，不要混淆为 Compose 构建文件中的变量 `GEMSNOTE_AI_DB_URL`。

Linux/macOS 在解压目录运行 `./bin/gemsnote-worker -mode ai -concurrency 2`，Windows 运行 `.\bin\gemsnote-worker.exe -mode ai -concurrency 2`。使用系统服务分别管理 Web、邮件和 AI worker，主密钥文件只允许运行账户读取。worker 心跳可用后，客户端 capabilities 才报告任务可执行；这不会自动调用或测试付费模型。

### 反向代理与验证

`/api2/ai/proxy` 和 `/api2/ai/runs/<id>/events` 使用带 Authorization 请求头的 SSE。以 Nginx 为例，在现有代理规则中为流式路径增加以下配置。

```nginx
location ~ ^/api2/ai/(proxy|runs/[a-f0-9]{24}/events)$ {
    proxy_pass http://127.0.0.1:9000;
    proxy_http_version 1.1;
    proxy_set_header Host $host;
    proxy_set_header Authorization $http_authorization;
    proxy_buffering off;
    proxy_cache off;
    gzip off;
    proxy_read_timeout 300s;
}
```

服务端每次订阅最长 20 秒，客户端根据游标重连。事件过期后从任务快照恢复；断线不等于任务取消或保存回滚。应用本身也对该路径禁用缓冲压缩，其他接口保持原有配置。实际代理链路仍需部署后验证。

隔离 HTTP 验证命令为 `GEMSNOTE_AI_E2E=1 python3 scripts/test-ai.py`，需要 Go、Python 3 和可用的 Docker。它编译真实服务端及 worker，自建临时 PostgreSQL、Redis 和模拟模型，验证鉴权、流式响应、批准事务、取消及事件清理，不调用真实供应商，不连接部署数据库。

## 管理员与用户状态

Web 的“头像 → 管理 → 用户管理”列出每位用户的角色，可将其他用户设为“管理员”或“普通用户”。新建用户默认为普通用户。用户管理还可设置账号状态：`A`（可用）或 `D`（禁用）。管理员不能禁用自己；禁用后登录、已有会话及验证链接失效，重新启用需重新登录，笔记数据保留。

管理员不能将自己改为普通用户：界面禁用自己的角色下拉框，服务端也强制拒绝此请求。其他管理员可以撤销该用户的权限，下一次管理请求立即按最新角色检查。

服务端启动时自动补齐用户角色字段。首次初始化沿用已有 `adminUserId`，或按 `adminUsername` 定位原管理员。若旧管理员已改名且未保存 ID，只有在所有旧全局配置均指向同一个有效拥有者、该账号没有明确角色且当前没有管理员时，才按该拥有者 ID 恢复管理员；配置拥有者缺失或不一致时不会猜测。只有没有角色的旧账号才会被初始化为管理员。此后以用户记录中的角色为准，改用户名或邮箱不改变角色，重启也不会重新提升已被降为普通用户的账号。

若旧配置无法唯一识别原管理员（拥有者缺失、不一致或账号不存在），启动日志会报告管理员初始化失败。此时需在 `conf/app.conf` 中设置正确的 `adminUsername` 或 `adminUserId=<24 位用户 ID>`，用于初始化原管理员。配置不再是长期权限白名单，也不能覆盖已有明确角色。

用户状态字段在启动时通过数据库迁移自动增加，历史用户默认为 `A`（可用），角色字段与状态字段独立保存。用户邀请和邮箱操作见[快速开始](QUICK_START.md#管理员创建用户)，接口合同见 [API2](development/API2.md)。

数据库迁移标识与应用发布版本独立维护。既有迁移表中的 `1.2.0`、`1.3.0` 是保留的内部标识，不表示对应发布版本；无需手工修改迁移表。共享笔记归属表通过 `shared-note-placements` 迁移幂等创建。当前应用版本为 `2.0.0`，API2 协议版本为 `2.0.0`，两者独立维护。
