# 开发文档

本目录集中维护 Gemsnote 的开发、架构、接口、UI 和构建发布文档。面向需要修改代码、开发客户端或维护发布流程的贡献者。

链接约定：同一仓库内的文档使用相对路径；跨仓库（服务端、`gemsnote-desktop`、`gemsnote-mobile`）的引用使用 GitHub 绝对地址，指向 `main` 分支上的稳定文件。

## 数据库

当前服务端只支持 PostgreSQL。部署方法见[部署指南](../DEPLOYMENT.md)。

### 持久化与查询兼容层

`app/db/postgres.go` 实现 PostgreSQL 后端，`app/db/interface.go` 定义服务使用的数据操作接口，`app/db/legacy.go` 保留现有服务调用适配。省略 `db.type` 时默认 PostgreSQL；配置其他后端会拒绝启动。

数据模型使用 24 位十六进制 ID，PostgreSQL 中存储为 `CHAR(24)`。

DDL 位于 `database/schema.sql`，初始数据位于 `database/seed.sql`。`docker-compose.build.yml` 用于源码构建与本地测试；发布镜像使用 `docker-compose.yml`。新实例通过 PostgreSQL 初始化。

### 迁移与升级

启动时执行 `app/db/migrations.go` 中的增量迁移，记录在 `gemsnote_schema_migrations`。迁移标识独立于应用版本；数据库包含当前程序不认识的迁移时拒绝启动。关闭功能开关不会撤销已执行的迁移。

### 验证

运行数据库与服务层测试。需要 PostgreSQL 集成测试时，使用一次性测试库并配置 `GEMSNOTE_INTEGRATION_POSTGRES_URL`；禁止对业务库执行集成夹具。


## 接口与客户端

- [API2 OpenAPI](API2_OPENAPI.yaml)：全部 `/api2` 路由与 schema（含全局认证、版本、编码与错误约定），可用 Swagger UI/Redoc 打开，也是测试校验的合同源。

## Web 与 UI

- [统一 UI 设计](UI.md)：Web 界面结构与交互设计。
- [Mermaid 预览](MERMAID.md)：Markdown 图表语法、离线资源、安全限制和回归检查。
- [桌面客户端文档](https://github.com/gemsnote/gemsnote-desktop/blob/main/docs/DEVELOPMENT.md)：客户端开发、缓存与同步；[桌面 UI](https://github.com/gemsnote/gemsnote-desktop/blob/main/docs/UI.md) 与 [Release 构建](https://github.com/gemsnote/gemsnote-desktop/blob/main/docs/RELEASE.md) 在客户端仓库维护。

## 后台任务

- [gemsnote-worker 开发指南](WORKER.md)：后台任务架构、邮件模板及回归测试。
- [AI Agent](AI.md)：客户端 Agent、服务端配置与 LLM 代理、保留的后端任务接口、模型协议和隔离测试。
- [MCP 配置与接口](MCP.md)：三端实现、部署配置、授权规则、隔离测试与验证矩阵。

## 构建与发布

- [自动化构建与发布](RELEASE.md)：本地构建、GitHub Actions、多平台客户端、服务端及镜像发布流程。

## 部署与使用

- [快速开始](../QUICK_START.md)
- [部署、测试与交付](../DEPLOYMENT.md)
