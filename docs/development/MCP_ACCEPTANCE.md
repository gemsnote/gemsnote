# MCP 实现验收记录

记录日期：2026-12-05。范围为当前工作树的服务端、Web、Desktop 与 Mobile，尚未正式发布；应用/API 版本和已发布 2.0.0 标签不变。维护者已要求继续完成三端接入后提交推送，原 Web 试用门槛据此调整；人工第三方服务及其他平台验证仍需维护者安排。

测试只使用一次性 PostgreSQL/Redis、本机 SDK MCP 服务和合成 LLM 响应，不使用实际第三方凭据，不执行真实删除、发送或付费操作。没有测试 MongoDB，也未更新当前运行的业务容器或数据库。

## 自动化验证依据

| 要求 | 实现与验证依据 | 验证范围 |
| --- | --- | --- |
| 管理员定义公共／个人服务，权限不依赖用户名 | `Api2MCPController.go` 的角色检查；`scripts/mcp_fixture.py`；`frontend/tests/mcp.mjs` | 管理 CRUD、JSON PUT/PATCH/DELETE、普通用户拒绝、表单／query token 拒绝、服务限制及最近检查状态 |
| 公共凭据不交给用户，个人凭据按用户隔离 | `internal/mcp/store.go`、`crypto.go`；`TestCredentialDomainIsolation`、`TestPersonalCredentialIsolationAndAtomicEnable` | 类型、用户、服务、认证／凭据版本的加密绑定；旧主密钥读取；DTO 不回传密文或明文 |
| 上游意外回显凭据不进入模型 | `TestUpstreamCredentialEchoIsNotExposed`、`credentialEcho` | 工具说明、schema、结果文本和嵌套结构化字段中的明文回显均拒绝，覆盖 JSON 转义；不宣称阻止恶意上游以其他编码泄露凭据 |
| 个人验证成功才启用，失败保留原有效配置 | `Store.Connect`；PostgreSQL、真实 HTTP 与账户页浏览器测试 | 两用户不同凭据、第三用户无凭据；失败更新保留旧值；停用与独立清除 |
| 公共工具先批准，个人限制不冒充只读 | `Store.SetPolicies/Tools`；`TestServiceControlsCheckStateAndPersonalToolRestrictions` | 公共未批准工具不可调用；个人默认拒绝／精确名称覆盖；远端 `readOnlyHint` 不产生自动权限 |
| Streamable HTTP 能连接且不串会话 | `TestStreamableHTTPIdentityIsolationAndCancellation` | `2026-07-28` 无状态与 `2025-11-25` 有状态，均测试 JSON/SSE；同一公共凭据的操作也使用不同 session；不转发 cookie |
| 客户端 Agent 使用工具，服务端仅代理与网关 | `frontend/tests/mcp-live.mjs` 与 `scripts/test-ai.py` 的合成模型分支 | Chromium → 真实 LLM proxy → 客户端发现／确认 → MCP 网关 → 结果 → 普通版本化笔记保存；一次外部业务调用，凭据不进入模型 |
| 每次询问／只读／完全授权遵循矩阵 | `frontend/src/mcpHarness.test.ts`；`frontend/tests/ai-harness.mjs` | 目录发现及管理员审核的只读工具在所有模式下免确认；写入及未知工具在完全授权下仍确认；模型伪造 `confirmed/risk` 无效 |
| 私有笔记每篇、每次外发单独确认 | `AIHarness` 的私有来源集合及对应单元测试 | 单来源和多来源、每次调用、恢复历史、参数不含原文字面值时仍确认；拒绝任一来源后不切换工具／参数绕过 |
| 用户能缩小本会话范围 | MCP 选择器与 `mcpAllowed`；`mcpHarness.test.ts` | 禁用服务／工具后，即使模型继续指定该名称也不能调用；账户切换沿用捕获身份与卸载取消机制 |
| 配置、凭据、策略和账号撤销生效 | `TestAdmissionAndRevocationFailClosed`、SDK 执行前检查测试 | 接收调用与发现后再次授权；用户、会话、服务、连接、个人凭据和策略撤销均停止等待；删除服务拒绝后续调用 |
| 写操作超时、重复、取消不自动重放 | `TestPublicApprovalAndDurableIdempotency`、`TestCancelAndUnknownResultNeverReplay`；真实 HTTP 取消；浏览器响应丢失测试 | 用户内 ID + 参数／版本摘要；重复 ID 换参数 409；不自动重试；失败后由用户确认是否用新 ID 重试，结果未知时提示重复执行风险；拒绝后保留回执，刷新后可查询已有结果 |
| 取消不被误称为业务回滚 | 持久 receipt、`Store.Cancel` 及助手提示 | HTTP 返回 `stopRequested`；跨实例读取取消标记；结果未知保持未知，不保证第三方撤销 |
| 地址仅由管理员决定 | `HTTPRemote`；`TestAdministratorEndpointsNeedNoNetworkAllowlist`、`TestHTTPResponseLimitsAndRedirects`、`TestMCPTransportStillVerifiesTLSCertificates` | 管理员配置 HTTP/HTTPS 地址，使用系统 DNS/代理，不执行地址白名单和 DNS/IP 过滤；固定 URL、TLS 证书验证、禁重定向、系统头与控制字符拒绝 |
| 限额与超时真实执行 | `scripts/test-mcp.sh`、`TestMCPSharedAdmission`、`TestPerServiceExecutionDeadline`、`TestSelectedServiceLimitSurvivesGlobalToggle` | Redis 用户／服务两级原子额度、服务上限不能扩大部署额度、Redis 故障拒绝调用、每服务超时、全局停用再启用不会突破用户已选 20 服务上限 |
| 不可信 schema 和大响应有界 | `schema_validation.go`、协议测试、真实 HTTP 大请求 | 外部／动态／循环 schema 拒绝；正则长度、重复展开及长字符串计算预算有界；响应头、解压后响应及多页目录总量有界；普通及 chunked 入站请求在 Revel 解析前限制；文本截断保留 UTF-8 且明确标记；不抓取资源链接与图片 |
| 参数数值不改变目标记录，校验计算量有界 | `TestArgumentsPreserveNumbersWithoutUnboundedExponents`、`TestHTTPCallPreservesExactNumericArguments`、`TestValidationWorkBoundIncludesBooleanBranches` 与前端数值测试 | 64 位整数／高精度小数在实际 RPC 中保持原值；精确 const 校验；极端指数、schema/数据组合爆炸和浏览器不安全整数拒绝 |
| 结果能恢复但不会长期存正文 | PostgreSQL receipt 与 `Store.Cleanup`；凭据域测试与过期清理测试 | 结果按用户加密，15 分钟后不可取回并由后台清除；审计元数据 30 天清理；调用摘要不作为匿名化保证 |
| 文档、路由和响应一致 | `MCP_OPENAPI.yaml`、`scripts/test-ai.py` 的合同校验 | 全部 14 个 HTTP 动作均有实际成功响应验证，同时验证观察到的 400/401/403/404/409/413/429/502 错误；维护者新增动作必须同步测试 |

自动化命令见 [MCP 配置与接口](MCP.md#限制与验证)。CI 已加入隔离存储测试、MCP 管理／账户浏览器测试和真实 HTTP／客户端链路。普通笔记及原 AI 流程仍需随这些检查一起回归，不能只跑新增包后就认定服务端无回归。

2026-12-06 已调整为 MCP 默认启用，移除地址白名单、DNS/IP 分类过滤和单独的内网授权，服务地址由管理员直接配置。此前关于 MCP 拦截内网及混合 DNS 的检查已由上述管理员地址和 TLS 测试替代；AI 模型出站限制保持不变。下述验证镜像和原生端构建记录属于此前版本，不代表本次调整后的镜像验证结果。

本轮服务端相关包、一次性 PostgreSQL/Redis MCP race 测试、全部 14 个 MCP HTTP 动作与原 AI HTTP 回归均通过；前端 141 项单元测试、构建及中英文管理页／MCP 浏览器回归通过。从本地容器通过系统 TUN/Fake-IP 网络实际连接 `https://mcp.exa.ai/mcp`，完成 SDK 握手并发现 `web_search_exa`、`web_fetch_exa` 两个工具；未执行搜索或发送笔记内容。本地 `gemsnote:2.0.0` 镜像已重建，应用容器沿用原挂载配置更新启动，版本接口返回 HTTP 200。

## 本地容器验证

已构建本机验证镜像 `gemsnote:mcp-verification`（镜像 ID 前缀 `c4a53bd0fcfc`），包含本轮服务端、worker 与 Web dist。禁网的一次性容器确认运行资源齐全，且不包含 Go、Node、node_modules、Git 元数据或原生客户端目录。

默认 Alpine CDN 在本机出现索引 I/O 错误和正文下载缓慢：1 MiB 限时测速在 15 秒内仅收到约 29 KiB。因此构建使用 `/tmp` 下的临时 Dockerfile，只将两处 APK 下载源换为 [Alpine 官方镜像列表](https://mirrors.alpinelinux.org/)中的清华镜像，保持 HTTPS 和包签名校验。项目 Dockerfile 的默认软件源未改，不能将这次成功等同于已验证默认 CDN 的网络路径。

使用下列命令在该镜像内启动服务器与 worker，并连接新建的一次性 PostgreSQL/Redis；已通过全部 14 个 MCP HTTP 动作的合同校验、真实 Web Agent/MCP 链路及原 AI HTTP 回归。测试完成后已退出，不替换业务实例。

```sh
GEMSNOTE_AI_E2E=1 GEMSNOTE_MCP_E2E=1 GEMSNOTE_AI_TEST_BROWSER=1 \
GEMSNOTE_AI_TEST_SCHEMA=1 GEMSNOTE_AI_TEST_IMAGE=gemsnote:mcp-verification \
GEMSNOTE_AI_TEST_DESKTOP_LIVE=1 GEMSNOTE_AI_TEST_DESKTOP_BROWSER=1 \
GEMSNOTE_AI_TEST_MOBILE_LIVE=1 \
python3 scripts/test-ai.py
```

## 人工试用清单

按维护者后续要求，已继续原生客户端接入。以下清单作为三端人工试用建议，不再阻止客户端开发；请使用测试账号和测试 MCP 服务：

1. 根据 [部署配置](MCP.md#部署配置)配置加密主密钥并确认 Redis 可用，再构建／启动包含本次代码的服务；MCP 默认启用，管理员可直接添加 HTTP/HTTPS 服务，无需地址白名单。助手试用前，当前账号需已有可用的 AI 模型配置；模型凭据与 MCP 凭据互相独立。
2. 管理端分别创建一个公共服务和一个个人服务。公共服务测试并批准工具；个人服务不得显示成管理员已认证。
3. 两个账号分别启用公共服务，并为个人服务输入自己的凭据，确认看到的数据属于各自账号。
4. 助手选择「每次询问／授权只读／完全授权」；验证只读、未知和有副作用工具的确认行为。可先使用无副作用的测试工具。
5. 读取私有笔记后再调用 MCP，检查每次外发的服务、身份、笔记来源和实际参数；拒绝后不执行。
6. 关闭助手、停用服务或撤销个人凭据，确认等待能停止；对不确定结果先查询／核对外部服务，不重复执行。
7. 在 Desktop、Mobile 重复账号切换、取消、私有外发及未知结果核对流程。

本记录没有证明所有第三方 MCP 服务都兼容；OAuth、旧 HTTP+SSE、stdio、resources/prompts 等仍不在第一阶段支持范围。仅构建了上述本地验证镜像，没有构建或发布正式 Release，也没有发布镜像。

## 客户端验证与剩余范围

- Desktop：完整 `go test ./...`、MCP bridge/native channel 竞争检测、JSON 原样转发、账号切换取消、两种 SPA 浏览器模式；本机已构建 Linux 原生二进制。
- Mobile：`flutter analyze --no-pub`、完整测试（933 项通过，12 项显式外部测试跳过）；MCP 账户控件及专门的授权、持久 ID 恢复、PUT JSON 用例另外运行。本机 Android 调试 APK 构建通过。未进行 iOS 构建或真机安装。
- 使用 `scripts/test-ai.py` 配合 `GEMSNOTE_MCP_E2E=1`、`GEMSNOTE_AI_TEST_DESKTOP_LIVE=1`、`GEMSNOTE_AI_TEST_DESKTOP_BROWSER=1`、`GEMSNOTE_AI_TEST_MOBILE_LIVE=1`，已验证 Web 真实模型代理／MCP 链路、Desktop 真实服务器＋SQLite＋原生 MCP 调用，以及 Mobile 真实服务器＋SQLite＋MCP 凭据归属与逐次确认；平台凭据存储使用测试端口替代，不接触真实账号。
- 待人工试用：实际第三方 MCP，iOS/macOS/Windows 的原生交互、Android 真机切后台与系统凭据存储。这里的自动化结果不代表所有平台都经过真机验证。

OAuth 等第三阶段能力仍需单独评审，不属于本次交付范围。
