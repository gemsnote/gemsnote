# 数据库访问指南

当前服务端仅支持 PostgreSQL。MongoDB 仅支持历史标签 `1.0.0`，后续版本必须先迁移到 PostgreSQL，且 MongoDB 不支持 AI。历史部署入口为 `docker-compose.mongodb-1.0.0.yml` 与 `conf/app.conf-docker-mongo-1.0.0`；使用方法见[部署指南](../DEPLOYMENT.md)。

## 持久化与查询兼容层

`app/db/postgres.go` 实现 PostgreSQL 后端，`app/db/interface.go` 定义服务使用的数据操作接口，`app/db/legacy.go` 保留现有服务调用适配。省略 `db.type` 时默认 PostgreSQL；配置其他后端会拒绝启动，配置 MongoDB 会明确提示先迁移。

保留 BSON 数据模型、查询描述和 MongoDB ObjectId 兼容的 24 位十六进制 ID，以维持已有 API 和迁移数据的标识。保留这些类型不代表提供 MongoDB 运行后端。

DDL 位于 `database/schema.sql`，初始数据位于 `database/seed.sql`。`docker-compose.build.yml` 用于源码构建与本地测试；发布镜像使用 `docker-compose.yml`。新实例通过 PostgreSQL 初始化，不再提供 MongoDB 安装快照。

## 迁移与升级

启动时执行 `app/db/migrations.go` 中的增量迁移，记录在 `gemsnote_schema_migrations`。迁移标识独立于应用版本；数据库包含当前程序不认识的迁移时拒绝启动。关闭功能开关不会撤销已执行的迁移。

旧 MongoDB 或 Leanote 数据通过 `tools/migration` 转为 PostgreSQL，详见[迁移指南](MIGRATION_GUIDE.md)。迁移工具使用的 MongoDB 驱动仅用于离线转换。数据库迁移不代替 files 等文件存储的复制。

## 验证

运行数据库与服务层测试。需要 PostgreSQL 集成测试时，使用一次性测试库并配置 `GEMSNOTE_INTEGRATION_POSTGRES_URL`；禁止对业务库执行集成夹具。当前版本不再提供 MongoDB 后端集成测试。
