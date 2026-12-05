# 开发文档

本目录集中维护 Gemsnote 的开发、架构、接口、UI 和构建发布文档。面向需要修改代码、开发客户端或维护发布流程的贡献者。

## 数据库

- [数据库访问指南](DATABASE_ABSTRACTION_README.md)：PostgreSQL 数据访问、标识、版本迁移和集成测试。

## 接口与客户端

- [API2 新接口](API2.md)：Web 和新客户端使用的 `/api2` 接口规范，列出当前 2.0.0 合同及 1.1.0、1.0.0 接口记录。

## Web 与 UI

- [统一 UI 设计](UI.md)：Web 界面结构与交互设计。
- [Mermaid 预览](MERMAID.md)：Markdown 图表语法、离线资源、安全限制和回归检查。
- [桌面客户端文档](https://github.com/gemsnote/gemsnote-desktop/blob/main/docs/DEVELOPMENT.md)：客户端开发、缓存与同步；[桌面 UI](https://github.com/gemsnote/gemsnote-desktop/blob/main/docs/UI.md) 与 [Release 构建](https://github.com/gemsnote/gemsnote-desktop/blob/main/docs/RELEASE.md) 在客户端仓库维护。

## 后台任务

- [gemsnote-worker 开发指南](WORKER.md)：后台任务架构、邮件模板及回归测试。
- [AI Agent](AI.md)：模型配置、LLM 代理与保留的后台任务接口；[客户端 Agent](AI_CLIENT_HARNESS.md)、[设计方案](AI_DESIGN.md)及[实施进度](AI_IMPLEMENTATION.md)。
- [MCP 接入实现方案与进度](MCP_IMPLEMENTATION_PLAN.md)：管理员统一定义公共／个人服务、三端分工及分阶段验收范围。
- [MCP 配置与接口](MCP.md)：当前三端实现、部署配置、授权规则、[接口合同](MCP_OPENAPI.yaml)和隔离测试。
- [MCP 验收记录](MCP_ACCEPTANCE.md)：三端自动化验证依据、人工试用步骤及原生平台验证范围。

## 构建与发布

- [自动化构建与发布](RELEASE.md)：本地构建、GitHub Actions、多平台客户端、服务端及镜像发布流程。

## 部署与使用

- [快速开始](../QUICK_START.md)
- [部署、测试与交付](../DEPLOYMENT.md)
