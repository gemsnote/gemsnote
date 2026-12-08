# Gemsnote（珠玑笔记）

Gemsnote（珠玑笔记）是一套支持私有部署的开源笔记与知识管理系统，提供笔记本、标签、Markdown、富文本编辑、分享与协作等功能。Web 端采用 Vue 前后端分离架构。

当前版本：`2.0.0`。

## 项目来源

本项目基于开源项目 [Leanote](https://github.com/leanote/leanote) 修改开发。感谢 Leanote 原作者及所有贡献者奠定的基础。

Gemsnote 在原项目基础上重新设计了 Web 和客户端界面，主要实现了：

- PostgreSQL 数据存储与统一的 24 位十六进制 ID；
- Vue Web、Wails 桌面客户端和 Flutter 移动客户端；
- 统一的 API2 接口；
- 笔记、共享、账号管理及内置 AI 助手。

本项目继续遵循仓库中的开源许可证。使用、修改和分发时，请同时遵守原项目及本项目的许可证要求。

## 主要功能

- 笔记本、笔记和标签管理；
- Markdown 编辑器与富文本编辑器；
- 笔记分享与多人协作；
- Vue Web、桌面和移动客户端；
- PostgreSQL 数据库后端；

## 数据库支持

当前服务端使用 PostgreSQL。数据库配置与启动方式见[快速开始](docs/QUICK_START.md)。

## 文档

- [快速开始](docs/QUICK_START.md)
- [部署、测试与交付](docs/DEPLOYMENT.md)
- [开发文档总览](docs/development/README.md)

## API 与客户端兼容性

已发布的 1.x 版本提供对 Leanote 的兼容支持；后续版本不再支持。当前开发代码仅提供 [API2](docs/development/API2_OPENAPI.yaml)。

## 相关项目

- [Leanote 原项目](https://github.com/leanote/leanote)

## 参与贡献

欢迎通过 Issue 和 Pull Request 报告问题、提出建议或贡献代码。提交涉及数据库结构或 API 的修改时，请同时补充相应测试，并验证 PostgreSQL 及适用的客户端。
