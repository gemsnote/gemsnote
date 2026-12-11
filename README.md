# Gemsnote（珠玑笔记）

**日积字句，终得珠玑。**

Gemsnote 是支持私有部署的开源笔记与知识管理系统，提供 Web、桌面和移动客户端。服务端使用 Go 与 PostgreSQL，Web 使用 Vue，客户端统一通过 API2 访问服务端。

## 主要功能

- **记录与整理**：Markdown 和富文本编辑、Mermaid 图表预览、多级笔记本、标签提示与筛选、星标、搜索和多种排序；支持笔记多选、批量移动、共享与删除。
- **导入与导出**：从指定笔记本导入 Markdown、RTF、DOCX 或 ZIP；识别 Hugo Markdown 的标题、日期和标签，ZIP 目录成为子笔记本。Markdown 导出包含 Hugo 元数据，富文本导出为 RTF，笔记本可按目录结构导出为 ZIP。
- **共享**：按用户名或邮箱共享笔记和整个笔记本；“我共享的”和“共享给我的”按用户分组。收到的内容只读，可复制为本人独立副本，重复复制可选择新建或更新；大笔记本分批复制，支持重试和取消。
- **回收站与历史**：删除笔记本保留子笔记本层级和笔记归属；支持恢复、永久删除及确认后清空回收站。笔记历史可查询与恢复。
- **AI 助手**：全局助手、多会话、服务端会话保存、模型切换和上下文压缩；客户端 Agent 可按授权读取、搜索、编辑笔记和整理笔记本，修改展示差异。模型请求由服务端代理，密钥保存在服务端，AI 功能需要联网。
- **私有内容与 MCP**：笔记和笔记本可设为私有，AI 每篇每次读取需单独授权。管理员可配置、发现和测试 MCP 服务并审核工具策略；用户启用公共服务或配置个人凭据，助手按需调用工具。
- **账号与管理**：头像、用户名、邮箱验证、密码重置、用户分组、中英文及外观设置；管理员创建用户、设置角色和启用状态。系统管理仅在 Web 提供，不开放自行注册；邮件由 gemsnote-worker 异步发送。
- **多端使用**：Web 直接操作服务端；桌面和移动客户端使用 SQLite 缓存，支持已缓存笔记的离线读写与联网同步。

## 开始使用

服务端只支持 **PostgreSQL**。安装、配置、默认账号及升级说明请查阅：

- [快速开始](docs/QUICK_START.md)：Release 包与 GHCR 镜像部署、Web 使用。
- [部署、测试与交付](docs/DEPLOYMENT.md)：完整部署方式、持久化、后台任务与维护。
- [开发文档总览](docs/development/README.md)：架构、数据库、API2、AI、MCP 和构建发布文档索引。

## 客户端

- [Gemsnote Desktop](https://github.com/gemsnote/gemsnote-desktop)：Go + Wails，支持 Linux、macOS 和 Windows；[安装与使用](https://github.com/gemsnote/gemsnote-desktop/blob/main/docs/QUICK_START.md)。
- [Gemsnote Mobile](https://github.com/gemsnote/gemsnote-mobile)：Flutter，面向 Android 和 iOS；当前自动发布 Android 安装包，iOS 正式发布尚未提供。

## 版本与接口

应用版本在 [VERSION](app/version/VERSION) 维护，API2 协议版本在 [API_VERSION](app/version/API_VERSION) 维护；接口合同见 [API2 OpenAPI](docs/development/API2_OPENAPI.yaml)。

已发布的 1.x 版本提供对 Leanote 的兼容支持；2.x 及后续版本不再提供这项兼容，当前仅提供 API2。

## 项目来源与许可证

Gemsnote 基于开源项目 [Leanote](https://github.com/leanote/leanote) 发展而来，重新设计了 Web 与客户端界面、数据存储、接口和同步能力。感谢原作者及所有贡献者。

项目采用 GNU GPL v2，详见 [LICENSE](LICENSE)。使用、修改和分发时，请遵守原项目及本项目的许可证要求。

## 参与贡献

欢迎通过 Issue 和 Pull Request 报告问题、提出建议或贡献代码。涉及数据库结构或 API 的修改，请补充对应测试，并验证 PostgreSQL 及受影响的客户端。
