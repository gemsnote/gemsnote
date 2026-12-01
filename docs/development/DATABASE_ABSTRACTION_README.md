# 数据库访问指南

当前服务端使用 PostgreSQL。部署方法见[部署指南](../DEPLOYMENT.md)。

## 持久化与查询兼容层

`app/db/postgres.go` 实现 PostgreSQL 后端，`app/db/interface.go` 定义服务使用的数据操作接口，`app/db/legacy.go` 保留现有服务调用适配。省略 `db.type` 时默认 PostgreSQL；配置其他后端会拒绝启动。

数据模型使用 24 位十六进制 ID，PostgreSQL 中存储为 `CHAR(24)`。

DDL 位于 `database/schema.sql`，初始数据位于 `database/seed.sql`。`docker-compose.build.yml` 用于源码构建与本地测试；发布镜像使用 `docker-compose.yml`。新实例通过 PostgreSQL 初始化。

## 迁移与升级

启动时执行 `app/db/migrations.go` 中的增量迁移，记录在 `gemsnote_schema_migrations`。迁移标识独立于应用版本；数据库包含当前程序不认识的迁移时拒绝启动。关闭功能开关不会撤销已执行的迁移。

## 验证

运行数据库与服务层测试。需要 PostgreSQL 集成测试时，使用一次性测试库并配置 `GEMSNOTE_INTEGRATION_POSTGRES_URL`；禁止对业务库执行集成夹具。
