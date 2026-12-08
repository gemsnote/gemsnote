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

- [Mermaid 预览](MERMAID.md)：Markdown 图表语法、离线资源、安全限制和回归检查。
- [桌面客户端文档](https://github.com/gemsnote/gemsnote-desktop/blob/main/docs/DEVELOPMENT.md)：客户端开发、缓存与同步；[Release 构建](https://github.com/gemsnote/gemsnote-desktop/blob/main/docs/RELEASE.md) 与 [快速开始](https://github.com/gemsnote/gemsnote-desktop/blob/main/docs/QUICK_START.md)（含 AI 助手，需联网）在客户端仓库维护。

### 前端约定

Web 界面（`frontend/`）由 Web 与 Desktop 共用。下面是改代码时要遵守的规则，不描述具体布局：

- **只用设计令牌**：颜色、圆角、阴影、间距、动效一律取 `frontend/src/tokens.css` 的自定义属性，组件里不写死十六进制；新增视觉变量先加 token 再使用。
- **主题**：浅色/深色由 `<html data-dark>` 决定，`src/theme.ts` 负责三态（跟随系统/浅色/深色，入口在账号页「外观」），`tokens.css` 不使用 `prefers-color-scheme`，`meta[theme-color]` 跟随生效主题。
- **图标**：统一用 `components/UiIcon.vue`，不用 `＋`、`★`、`▾` 等字符充当图标；与文字混排时加 `.inline`。
- **交互原语**：菜单与对话框用 Reka UI（`DropdownMenu` / `Dialog`），库负责定位，CSS 不要给弹层内容写 `top/left/right/bottom`；菜单统一 `:modal="false"`，共享的确认框 `AppDialog` 保留原生 `<dialog>` 以正确层叠。
- **可访问性**：纯图标按钮必须同时有 `title` 和 `aria-label`，状态不能只靠颜色表达，键盘焦点使用 `:focus-visible`。
- **测试耦合**：`frontend/tests/` 按 class 名与 role 定位元素——改结构时保留现有类名与可访问名称；笔记行高固定为 108px，必须与 `NoteListViewport` 的 `rowHeight` 同步。

## 后台任务

- [gemsnote-worker 开发指南](WORKER.md)：后台任务架构、邮件模板及回归测试。
- [AI Agent](AI.md)：客户端 Agent、服务端配置与 LLM 代理、保留的后端任务接口、模型协议和隔离测试。
- [MCP 配置与接口](MCP.md)：三端实现、部署配置、授权规则、隔离测试与验证矩阵。

## 构建与发布

- [自动化构建与发布](RELEASE.md)：本地构建、GitHub Actions、多平台客户端、服务端及镜像发布流程。

## 部署与使用

- [快速开始](../QUICK_START.md)
- [部署、测试与交付](../DEPLOYMENT.md)
