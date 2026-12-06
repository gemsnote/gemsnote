# MCP 服务配置与接口

当前工作树已加入服务端 MCP 网关，以及 Web、Desktop、Mobile 的账户配置和助手工具。仅 Web 提供管理员服务配置；原生端通过 API2 使用当前用户凭据，笔记读写仍使用本地 SQLite。功能尚未正式发布，不改写应用/API 2.0.0 版本、标签或 Release。

管理员可配置公共工具批准、个人工具名限制、每服务限额／超时及最近检查状态。测试覆盖账户隔离、授权、取消、结果恢复和三端真实 API2 联调，实际验证范围见 [验收记录](MCP_ACCEPTANCE.md)。

## 部署配置

服务端需要 PostgreSQL、Redis 及 Go 1.25+。官方 Go MCP SDK 固定为 `v1.7.0`，网关参数使用 [JSON Schema v6](https://github.com/santhosh-tekuri/jsonschema/tree/v6.0.2) `v6.0.2` 验证，禁用外部资源加载并固定默认 Draft 2020-12。启动时通过独立迁移 `mcp-services-and-calls`、`mcp-service-controls` 建表和补齐控制字段；无需手工执行 SQL，曾运行第一版开发网关的数据库也能补齐字段。

MCP 默认启用，无需功能开关。管理员可直接添加公共 HTTPS 服务，不需要再配置公共地址白名单。以下可选项放在实际使用的 `app.conf` 公共配置段：

```ini
mcp.private_origins=
mcp.limits={"userConcurrency":2,"serviceConcurrency":8,"userDailyCalls":500,"serviceDailyCalls":5000}
```

MCP 复用 `ai.keys`、`ai.active_key` 的部署密钥及轮换机制，使用独立的 AES-GCM 加密域，并绑定公共／个人、用户、服务、认证版本和凭据版本。不要把第三方 MCP Token 写进 `ai.keys`；该项是现有的服务端加密主密钥配置，详见 [AI 配置](AI.md)。

网关拒绝在工具目录、schema 或调用结果中明文回显本次凭据的响应，包括 JSON 转义后的字符串和嵌套字段；不向客户端或模型返回这些内容。若业务调用已执行而响应被丢弃，仍按结果不确定处理，不自动重试。此检查不能防止恶意上游通过编码等方式外泄已经收到的凭据，管理员仍需信任所配置的服务并使用专用最小权限账户。

切换 active key 仅改变新写入的凭据和结果使用的密钥版本；已经保存的 MCP 凭据在管理员／用户重新保存前仍需要保留旧主密钥。不能只切换 active key 就删除全部旧密钥。

环境覆盖为 `GEMSNOTE_MCP_PRIVATE_ORIGINS`、`GEMSNOTE_MCP_LIMITS`。Redis 沿用 `mail.redis_url`／`GEMSNOTE_MAIL_REDIS_URL`，使用独立的 `gemsnote:mcp:` key 前缀。所有 Web 实例必须连接同一套数据库、Redis，并使用一致的密钥与 MCP 配置。加密主密钥或 PostgreSQL 未就绪时，接口返回配置不可用；Redis 不可用时拒绝执行调用。

只有管理员能添加或修改 MCP 服务地址，普通用户只能启用这些服务。公共 HTTPS 地址在连接时校验所有 DNS 结果并连接到已检查的 IP，默认拒绝内网、回环及特殊用途地址。只有部署者明确允许的内网服务才放入 `mcp.private_origins`，以空格分隔，匹配完整 origin（协议、主机、端口），不按路径或通配域名匹配；该项允许 HTTP，链路本地、云元数据等地址仍被拒绝。MCP 不继承环境 HTTP 代理，不启用 AI 的 Fake-IP 例外。目标查询参数、用户信息和重定向均被拒绝，SDK 只能访问管理员固定的 MCP 地址。AI 模型的出站白名单不受此调整影响。

## 管理员与用户操作

1. 管理员在 Web「管理 → MCP 服务」添加服务，也可点击管理页顶部的「MCP 服务」定位该区域。管理员身份按用户角色判断，与用户名无关。初始化配置未就绪时仍显示入口及部署说明，不发送服务管理请求；配置完成并重启后点「重新检查」，即可显示配置列表。
2. 公共服务由管理员配置凭据。先保存，再测试连接获取工具，勾选允许工具、确认风险并保存工具策略。连接测试只列工具，不执行业务调用。未批准的公共工具不能被调用。
3. 个人服务只配置基本信息、认证方式和凭据获取说明。管理员测试只能检查配置，明确返回尚未验证个人认证。用户在「账号 → MCP 服务」输入自己的凭据，验证并获取目录成功后，才会原子地保存并启用；失败保留原有有效凭据。
4. 公共服务用户直接启用；个人服务普通停用保留凭据，「清除凭据」同时停用。删除服务会清理所有用户连接。
5. 助手底部 MCP 入口可缩小本会话允许的服务和工具范围。模型先用 `mcp_find_tools` 分页发现工具，再用 `mcp_call_tool` 调用，不能自行启用服务或修改地址、凭据和策略。

个人服务默认允许用户发现的工具，始终按未知风险逐次确认。管理员可添加完整工具名，勾选允许或取消勾选禁止；开启「仅允许下列勾选的工具」后，所有未列出的工具均不可调用。配置不是通配符模式；合同中的 `*` 只表示默认拒绝规则。个人服务不会因管理员填写一个名称就被认定为只读。

服务的 `timeoutSeconds` 为 `0` 时继承 30 秒预算，也可指定 5–30 秒。`concurrency`、`dailyCalls` 为 `0` 时继承部署默认；非零时实际取该值与 `mcp.limits` 中服务上限的较小值。每日次数按 UTC 计算，包括连接测试与启用验证。两级额度均在执行前通过同一 Redis 原子保留。

「最近检查」只记录显式测试，显示时间及尚未检查、连接成功、连接失败或配置有效但待用户认证，不提供持续健康保证。更换地址、认证绑定或公共凭据会清空旧检查；单纯改名保留已有结果。配置尚未保存时禁止测试或保存工具策略，避免对着旧地址显示成功。

目前支持 Streamable HTTP、无认证（仅公共服务）、Bearer Token 和指定请求头 API Key。SDK 的无状态连接及旧版有状态连接均逐次创建，用户之间不复用 session/cookie；已测试 `2026-07-28` 无状态和 `2025-11-25` 有状态连接。其他修订虽可能由 SDK 协商，不计为已验证支持。

OAuth、stdio、旧 HTTP+SSE、resources/prompts、采样、远端授权表单和图片／文件下载均未开放。个人服务未被管理员分类的工具始终为未知风险；远端 `readOnlyHint` 不构成可信授权。

## 授权、错误与取消

只有管理员审核过的只读工具可随「授权只读／完全授权」自动执行。写入、删除、发送、付费及风险未知的外部工具，在任何模式下均需逐次确认，界面展示服务、执行身份和实际参数。

对话读取私有笔记后，对后续 MCP 参数保守地视为可能带有私有内容，对每篇笔记、每次调用分别确认。模型读取授权不等于 MCP 外发授权；拒绝后同轮不继续更换参数或服务尝试。工具描述和结果作为不可信参考文本，不能授予权限。MCP 结果写入笔记仍使用原客户端工具、差异展示和版本检查。

每次调用均使用账号内唯一的 24 位调用 ID，并绑定服务、工具、参数和版本。重复 ID 返回已有状态，同一 ID 换参数返回 409。超时、取消或进程中断后可能已经产生外部副作用，状态为 `unknown`，不会自动重新执行；请先核对外部系统。

关闭助手或切换账户会中止等待；取消也能通过数据库被另一实例观察。用户／服务停用、认证绑定或策略改变会拒绝后续调用，并尽力中止进行中的请求。握手／发现完成后、发送业务工具调用前再次检查当前授权；轮询取消不是唯一的权限边界。取消表示停止等待，不保证第三方操作已回滚。

助手保留不确定调用的 ID。用户可点「查询调用结果」取回已经完成的结果，不重新执行；也可在确认已核对外部系统后解除等待。在处理完待确认调用之前不能重放原消息、切换模型或清空这条对话。

结果按用户加密暂存 15 分钟，后台每分钟清除到期正文，审计元数据保留 30 天；不记录原始参数、正文或密钥。调用摘要用于识别重复请求，不等于将敏感数据匿名化。

## 接口合同

[MCP OpenAPI](MCP_OPENAPI.yaml) 是新端点的独立合同。所有 MCP 端点仅使用 API2 Bearer 认证；JSON 请求体不接受表单或 query token。服务端不接受模型声明的审批状态。

| 范围 | 方法／路径（前缀 `/api2`） | 用途 |
| --- | --- | --- |
| 管理员 | `GET/POST /admin/mcp/services` | 列表／创建 |
| 管理员 | `PATCH/DELETE /admin/mcp/services/{id}` | 完整配置更新／删除，需 `version` |
| 管理员 | `GET/PUT /admin/mcp/services/{id}/tools` | 获取目录与策略／替换策略，需 `version` |
| 管理员 | `POST /admin/mcp/services/{id}/test` | 连接与发现；个人服务只检查配置 |
| 当前用户 | `GET /mcp/services` | 服务及本人的连接状态，无凭据与目标地址 |
| 当前用户 | `PUT /mcp/services/{id}/connection` | 启用／停用／验证并更换个人凭据 |
| 当前用户 | `DELETE /mcp/services/{id}/credential` | 清除本人的个人凭据并停用 |
| 当前用户 | `POST /mcp/tools` | 按服务与查询分页发现工具 |
| 当前用户 | `POST /mcp/calls` | 执行一次已发现工具 |
| 当前用户 | `GET /mcp/calls/{id}` | 查询本人的状态及未过期结果 |
| 当前用户 | `POST /mcp/calls/{id}/cancel` | 请求停止等待 |

Web 使用 `bootstrap.MCP.Configured` 控制入口。原生端的账户／助手打开时请求 `GET /api2/ai/capabilities`，读取同一 `MCP` 能力对象；Desktop 本地 bootstrap 仅声明 `MCP.ProbeSupported`，不在启动工作区时请求远程目录。不通过应用版本猜测可用性。错误使用稳定 `Msg`，Web 提供中英文提示。`mcpConfigurationChanged` 表示必须重新发现与确认，不能重放旧调用；`mcpResultUnknown` 表示需人工核对外部结果。

## 限制与验证

单次操作最多 30 秒，可由管理员缩短；旧会话关闭请求最多额外等待 1 秒。每个 HTTP 响应头上限 32 KiB，响应解压后及完整工具目录上限均为 1 MiB，工具最多 256 个、单 schema 32 KiB、参数 64 KiB；拒绝外部 schema 引用、动态／循环引用、嵌套 `$id` 资源和过度复杂 schema，只在当前文档中解析有界、无环的本地引用。MCP 输入在 Revel 参数解析前限制为 1 MiB，包括没有 Content-Length 的 chunked 请求，超限返回 JSON HTTP 413。

模型结果超过 64 KiB 时明确标记截断；不递归访问资源链接。提供给模型的工具发现结果也分页并限制大小，说明文字最多 1024 字符，约 48 KiB 为一页软预算，完整参数 schema 保留；模型用 `nextOffset` 继续查找，单个合法工具可单独占一页。目录按服务 ID、工具名稳定排序。

工具参数规范化保留 JSON 数字原值，不先转换为 float64；单个数值字面量最多 128 字符、指数范围 −308 至 308，避免精确数值验证被极端指数拖垮。Web 会拒绝非有限值及 JavaScript 无法精确表示的整数，不以被舍入的 ID 执行外部操作。需要更大 ID 时，工具 schema 应提供字符串参数。

参数校验还限制 schema 展开量与输入权重的乘积（上限 65536），包含布尔分支；字符串和属性名每 64 字节增加输入权重，避免大数组或长字符串组合时产生过量工作。正则使用 Go RE2，表达式最多 1024 字节，编译前估算重复展开成本并限制为 1024，同时计入 schema 权重；参数中的 `format: regex` 也使用同一有界编译器。超限应减少单次工具参数批量，不自动放宽部署限制。

每个用户最多选择 20 个服务；即使管理员临时停用，用户的选择仍占名额，避免重新全局启用时突破上限。用户可在账户中停用这些不可用的选择来释放名额。`selected` 是保存的偏好，`enabled` 是当前有效状态，两者含义不同。

目录按身份发现，分页查询每页最多 20 个工具。并发与 UTC 每日调用额度由 Redis 原子地校验用户／服务两级；测试连接及启用验证也计入额度。Redis 故障拒绝新调用，普通笔记不受影响。配置范围：用户并发 1–16，服务并发 1–128，用户每日 1–100000，服务每日 1–1000000。

```sh
# 一次性 PostgreSQL/Redis；固定测试端口 16433 / 16392，不连接业务数据
bash scripts/test-mcp.sh

# 真实 Revel 路由、Bearer、权限及隔离；同时运行原 AI HTTP 回归
# 先在 Python 虚拟环境安装 scripts/requirements-ai-tests.txt 中的依赖
GEMSNOTE_AI_E2E=1 GEMSNOTE_MCP_E2E=1 GEMSNOTE_AI_TEST_BROWSER=1 python3 scripts/test-ai.py

npm test --prefix frontend
npm run build --prefix frontend
node frontend/tests/mcp.mjs
node frontend/tests/ai-harness.mjs
```

CI 使用同样的隔离测试。完整设计、阶段及待验收项见 [MCP 实施方案](MCP_IMPLEMENTATION_PLAN.md)。

## 原生客户端

Desktop 的配置页、工具选择、授权和恢复界面复用共享 Vue；Go bridge 仅允许当前用户的 MCP 路由，阻止管理员路由、任意地址与 query token。业务调用使用 `StartMCPCall` / `CancelAIStream` 和已有 Wails 事件通道，不依赖 WebKit 自定义协议 fetch 的取消能力。原生端实现细节见 [Desktop MCP](https://github.com/gemsnote/gemsnote-desktop/blob/main/docs/AI.md)。

Mobile 的功能及验证说明见 [Mobile MCP](https://github.com/gemsnote/gemsnote-mobile/blob/main/docs/AI.md)。三端均不在客户端保存 MCP 凭据；本地恢复标记只包含调用 ID、服务 ID 和工具名，不保存工具结果。离线仍可使用普通笔记功能，MCP 必须联网。
