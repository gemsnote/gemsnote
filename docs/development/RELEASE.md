# 自动化构建与发布

## 持续集成

`.github/workflows/ci.yml` 会在每次 push 和 Pull Request 时执行：

1. 安装前端锁定依赖，运行 Vitest、类型检查和生产构建；
2. 下载 Go 模块依赖并运行 `go test ./...`；
3. 使用临时 Redis、本地 TLS SMTP fixture 和真实 `gemsnote-worker` 执行邮件集成测试；
4. 使用一次性 PostgreSQL/Redis、模拟模型和真实服务端/AI worker 执行 AI HTTP 集成测试，不使用真实供应商密钥；
5. 生成 Revel 服务端入口并编译；
6. 构建包含服务端与 `gemsnote-worker` 的 Docker 镜像。

其余数据库集成测试仍需显式提供临时 MongoDB/PostgreSQL，未配置数据库时按测试代码约定跳过。AI HTTP 脚本自行创建和清理测试数据库，当前不测试 MongoDB。

## 正式发布

正式版本 Git 标签和 GHCR 镜像标签均采用不带 `v` 的 `MAJOR.MINOR.PATCH` 格式，并与 `app/version/VERSION` 完全一致。例如：

```bash
git tag -a 1.1.0 -m "Gemsnote 1.1.0"
git push origin 1.1.0
```

标签推送后，`.github/workflows/release.yml` 会：

1. 校验标签格式和代码版本；
2. 再次执行前端构建测试、全部 Go 测试和邮件集成测试；包含 AI 测试脚本的发布提交还执行隔离 AI HTTP 验证（旧标签没有此脚本时跳过该项）；
3. 构建 Linux amd64、Linux arm64、Windows amd64、macOS amd64 和 macOS arm64 发布包；
4. 生成 `checksums.txt`；
5. 根据提交记录生成 Release Notes 并创建 GitHub Release；
6. 同时向 GitHub Container Registry（GHCR）推送包含 `linux/amd64` 和 `linux/arm64` 的镜像，镜像标签为 `ghcr.io/gemsnote/gemsnote:<版本号>`，例如 `ghcr.io/gemsnote/gemsnote:1.1.0`。GitHub Release 与镜像发布都在版本校验和发布包构建通过后执行。

GHCR 的 Gemsnote 镜像同时包含服务端与 Asynq 邮件 worker，分别使用 `docker-entry-server.sh` 和 `docker-entry-gemsnote-worker.sh` 启动；发布工作流只构建、推送这一种多架构镜像。Compose 的 `gemsnote-worker` 与 `gemsnote` 引用相同镜像版本。

镜像发布使用工作流自带的 `GITHUB_TOKEN`，无需配置 Docker Hub 凭据。首次发布的 GHCR 包默认可能为私有；如需公开拉取，请在 GitHub 的包设置中将其可见性改为 Public。公开后可用 `docker pull ghcr.io/gemsnote/gemsnote:1.1.0` 拉取，Docker 会自动选择匹配主机架构的镜像。本流程只发布明确的版本标签，不更新 `latest`。

如果发布工作流本身修复后需要重试已有标签，不要删除或强推标签，也不要只点旧运行记录的“重新运行”（它仍使用原来的工作流版本）。将修复后的工作流合并到 GitHub 默认分支后，在 Actions → Release → Run workflow 中填写已有标签（如 `1.1.0`）。手动运行会从该标签检出源码，重新测试、构建并发布；请先确认该标签尚未创建 GitHub Release，避免重复创建失败。

新标签应指向包含此工作流的发布提交。旧 `v` 前缀标签不会触发当前发布流程，
无需删除或移动它们。构建产物文件名仍保留 `-v<version>`，与 Git/GHCR 标签是两回事。

每个发布包都包含服务端、原生 `gemsnote-worker` 邮件程序、Vue `frontend/dist`、MongoDB/PostgreSQL 迁移工具、配置、页面资源、数据库 Schema、初始数据和文档；运行发布包不需要安装 Node.js。

## gemsnote-worker 发布要求

`scripts/build-release.sh` 从 `./gemsnote-worker` 编译后台进程，和服务端使用相同目标平台：Linux/macOS 发布包包含 `bin/gemsnote-worker`，Windows 发布包包含 `bin/gemsnote-worker.exe`。无需单独指定 worker 版本，运行时不依赖 Python；CI 的 Python 仅用于 SMTP 测试 fixture。

Dockerfile 同时编译服务端和 worker，运行镜像仅复制可执行文件与必要资源。`gemsnote` 服务使用 `/opt/gemsnote/docker-entry-server.sh`，`gemsnote-worker` 服务使用 `/opt/gemsnote/docker-entry-gemsnote-worker.sh`；两者引用同一 GHCR 镜像和版本，不发布独立 worker 镜像。

Release 中的 `run.sh` / `run.bat` 只启动服务端，worker 需另行运行；Docker 则通过 `--profile mail` 启用 worker 和 Redis。运行与升级见[后台任务服务部署](../DEPLOYMENT.md#后台任务服务)。发布前除基础检查外，应执行[worker 邮件回归](WORKER.md#worker-与账号回归测试)，确认包内包含目标平台的 worker、镜像入口可执行、队列发送及失败状态正常。

AI 计划从 2.x 开始发布，1.x 发布版不支持 AI。开发中的 AI 复用包内同一个 worker 二进制，以 `-mode ai` 独立运行；不新增发布镜像或自动升级版本。构建包含 AI 的版本时，同时交付对应的 [AI 配置说明](AI.md)。源码测试使用仓库中的 `docker-compose.build.yml` 独立构建配置（不放入 Release 包），并运行 `GEMSNOTE_AI_E2E=1 python3 scripts/test-ai.py`。主密钥、模型凭据及私有 `.env.ai` 不得进入产物。AI 与邮件的启动配置不同，详见[AI 部署](../DEPLOYMENT.md#可选-ai-agent开发中)。

## 发布新版本

发布前应同时完成以下事项：

1. 修改 `app/version/VERSION` 中的服务端版本；API2 合同升级时再单独修改 `app/version/API_VERSION`；
2. 在 `app/db/migrations.go` 添加该版本需要的幂等数据库迁移；
3. 更新文档并执行 `go test ./...`；
4. 合并到正式发布分支；
5. 创建并推送对应标签。

如果标签与应用版本不一致，Release 工作流会直接失败，不会产生错误版本的附件。

## 权限

CI 工作流只有仓库内容只读权限。Release 工作流由正式标签推送或手动指定已有标签触发，使用 GitHub 自动提供的 `GITHUB_TOKEN` 创建 Release 和发布 GHCR 镜像，无需配置个人访问令牌。仅镜像发布任务具有 `packages: write` 权限。

## 手工构建 Release

不使用 GitHub Actions 时，可在仓库根目录执行：

```bash
npm ci --prefix frontend
npm test --prefix frontend
npm run build --prefix frontend
go test ./...
chmod +x scripts/build-release.sh
scripts/build-release.sh linux amd64 "$PWD/release"
```

`scripts/build-release.sh` 的参数格式为：

```bash
scripts/build-release.sh <goos> <goarch> <绝对输出目录>
```

可用目标包括 `linux amd64`、`linux arm64`、`windows amd64`、`darwin amd64` 和 `darwin arm64`。POSIX 目标生成 `.tar.gz`，Windows 目标生成 `.zip`。输出目录必须使用绝对路径，因为 Windows 打包阶段会切换到临时目录。脚本会构建 Vue、生成 Revel 生产入口，并编译服务端、`gemsnote-migrate` 迁移工具和 `gemsnote-worker` 邮件程序；脚本直接读取 `app/version/VERSION`，不接受版本参数；版本缺失或不符合 `MAJOR.MINOR.PATCH` 时立即失败。脚本本身不执行测试，发布前仍需运行上述测试。GitHub Actions 保留 tag 与代码版本的一致性校验。

发布包包含服务端、迁移工具、`gemsnote-worker`、`frontend/dist`、配置、数据库 Schema、初始数据和文档，运行时不需要 Node.js。包内通过 `run.sh`（Linux/macOS）或 `run.bat`（Windows）启动。发布前应检查包内 `conf`，不要带入本地密码、`.env` 或运行时数据；`files/` 不会打包，`public/upload` 为空目录。

启动前编辑 `conf/app.conf`，配置数据库连接并修改 `app.secret`。全新 PostgreSQL 数据库按部署方式执行 Schema 和 seed；MongoDB 不会自动导入 BSON，需要先按 [部署、测试与交付](../DEPLOYMENT.md) 恢复或连接数据库。已有数据库不会因重新构建 Release 而重置 seed 或密码。

## 相关文档

桌面客户端请参阅独立仓库的 [开发指南](https://github.com/gemsnote/gemsnote-desktop/blob/main/docs/DEVELOPMENT.md)
和 [Release 构建说明](https://github.com/gemsnote/gemsnote-desktop/blob/main/docs/RELEASE.md)。

## 发布包校验和

```bash
cd release
sha256sum gemsnote-* > checksums.txt       # Linux
shasum -a 256 gemsnote-* > checksums.txt   # macOS
```

Windows PowerShell：

```powershell
Get-FileHash .\gemsnote-*.zip -Algorithm SHA256
```
