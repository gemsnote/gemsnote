# MCP 服务配置与接口

当前工作树已加入服务端 MCP 网关，以及 Web、Desktop、Mobile 的账户配置和助手工具。仅 Web 提供管理员服务配置；原生端通过 API2 使用当前用户凭据，笔记读写仍使用本地 SQLite。功能尚未正式发布，不改写应用/API 2.0.0 版本、标签或 Release。

管理员可配置公共工具批准、个人工具名限制、每服务限额／超时及最近检查状态。测试覆盖账户隔离、授权、取消、结果恢复和三端真实 API2 联调，对应测试见文末「验证矩阵」。

## 部署配置

服务端需要 PostgreSQL、Redis 及 Go 1.25+。官方 Go MCP SDK 固定为 `v1.7.0`，网关参数使用 [JSON Schema v6](https://github.com/santhosh-tekuri/jsonschema/tree/v6.0.2) `v6.0.2` 验证，禁用外部资源加载并固定默认 Draft 2020-12。启动时通过独立迁移 `mcp-services-and-calls`、`mcp-service-controls` 建表和补齐控制字段；无需手工执行 SQL，曾运行第一版开发网关的数据库也能补齐字段。

MCP 默认启用，无需功能开关。管理员可直接添加 HTTP/HTTPS 服务，不需要配置地址白名单。以下可选项放在实际使用的 `app.conf` 公共配置段：

```ini
mcp.limits={"userConcurrency":2,"serviceConcurrency":8,"userDailyCalls":500,"serviceDailyCalls":5000}
```

MCP 复用 `ai.keys`、`ai.active_key` 的部署密钥及轮换机制，使用独立的 AES-GCM 加密域，并绑定公共／个人、用户、服务、认证版本和凭据版本。不要把第三方 MCP Token 写进 `ai.keys`；该项是现有的服务端加密主密钥配置，详见 [AI 配置](AI.md)。

网关拒绝在工具目录、schema 或调用结果中明文回显本次凭据的响应，包括 JSON 转义后的字符串和嵌套字段；不向客户端或模型返回这些内容。若业务调用已执行而响应被丢弃，仍按结果不确定处理，不自动重试。此检查不能防止恶意上游通过编码等方式外泄已经收到的凭据，管理员仍需信任所配置的服务并使用专用最小权限账户。

切换 active key 仅改变新写入的凭据和结果使用的密钥版本；已经保存的 MCP 凭据在管理员／用户重新保存前仍需要保留旧主密钥。不能只切换 active key 就删除全部旧密钥。

环境覆盖为 `GEMSNOTE_MCP_LIMITS`。Redis 沿用 `mail.redis_url`／`GEMSNOTE_MAIL_REDIS_URL`，使用独立的 `gemsnote:mcp:` key 前缀。所有 Web 实例必须连接同一套数据库、Redis，并使用一致的密钥与 MCP 配置。加密主密钥或 PostgreSQL 未就绪时，接口返回配置不可用；Redis 不可用时拒绝执行调用。

只有管理员能添加或修改 MCP 服务地址，普通用户只能启用这些服务。网关直接使用管理员保存的 HTTP/HTTPS 地址，通过系统 DNS 解析并连接，支持系统 TUN/Fake-IP 代理及 `HTTP_PROXY`、`HTTPS_PROXY`、`NO_PROXY`，不执行 origin 白名单、DNS/IP 分类过滤或单独的内网授权。仍验证 URL 格式和 TLS 证书；目标查询参数、URL 内嵌凭据和重定向不被接受，SDK 只能访问管理员固定的 MCP 地址。AI 模型的出站规则保持不变。

## 管理员与用户操作

「MCP 发现」使用当前管理员的 AI 配置：先把需求转为 1–3 个英文服务名检索词，通过服务端查询官方 MCP Registry，再让模型从目录条目中选择并生成配置 JSON。只接受目录实际提供的 Streamable HTTP 地址；模型生成的目录外地址会被丢弃。两次模型请求计入该配置额度，目录元数据不代表可信认证、可用性或已授权工具。非 JSON 或不符合结构的响应显示“没有结果”，不回显原文。目录不可用显示独立错误，不伪装成空结果。

新增管理员接口 `POST /api2/admin/mcp/registry/search`，JSON 请求为 `{"queries":["weather","forecast"]}`；响应为 `{"Ok":true,"Registry":{"candidates":[{"name":"…","description":"…","endpoint":"…","source":"…","requiredHeaders":[]}],"truncated":false}}`。仅查询固定的 `https://registry.modelcontextprotocol.io/v0.1/servers`，不转发用户凭据，不自动添加或启用服务。查询最新且 active 的版本，最多每词 3 页、每页 100 项；返回最多 40 个去重远程端点，达到边界时 `truncated=true`，并非穷尽检索。超时或目录错误返回 HTTP 502 / `mcpRegistryUnavailable`。目录声明缺少必需头不保证无需认证，管理员仍需在表单中测试连接。

1. 管理员在 Web「管理 → MCP 服务」添加服务，也可点击管理页顶部的「MCP 服务」标签切换至该面板。管理员身份按用户角色判断，与用户名无关。初始化配置未就绪时仍显示入口及部署说明，不发送服务管理请求；配置完成并重启后点「重新检查」，即可显示配置列表。
2. 新服务显示“待测试”，未通过真实连接测试不能启用。管理员可在新建或编辑表单中直接“测试连接／刷新工具”，预检不创建服务、不批准工具；成功后勾选启用、配置工具策略并保存。个人服务提供临时测试凭据（不保存），不能把仅验证 URL 配置当成连接成功。预检凭证有效期十分钟，绑定管理员、版本、连接和凭据；修改连接或凭据后需要重新测试。迁移 `mcp-tested-activation` 会停用已有未测试或测试失败的服务，原有已成功测试的服务保留状态。
3. 公共服务由管理员配置凭据。从 MCP 发现选择后可直接预检；失败时点击“返回选择 MCP”保留原候选，无需重新搜索；若当前配置有未保存内容，先确认是否丢弃。仅修改工具勾选或风险分类也视为未保存，管理页切换和离开时会提醒。测试成功获取工具后，勾选允许工具、确认风险，点底部同一个「保存」同时保存服务配置与工具策略，全部成功后自动关闭。无需单独保存工具策略。连接测试只列工具，不执行业务调用。未批准的公共工具不能被调用。
4. 个人服务配置基本信息、认证方式和凭据获取说明；管理员使用临时凭据预检，凭据不会保存。已有服务的旧测试接口只检查个人配置，不能替代带凭据的连接预检。用户在「账号 → MCP 服务」输入自己的凭据，验证并获取目录成功后，才会原子地保存并启用；失败保留原有有效凭据。
4. 公共服务用户直接启用；个人服务普通停用保留凭据，「清除凭据」同时停用。删除服务会清理所有用户连接。
5. 助手底部控制栏最后的「MCP」链接打开独立详情对话框，可查看服务、工具及风险分类，缩小本会话允许的服务和工具范围，不展开占用正文布局。模型先用 `mcp_find_tools` 分页发现工具，再用 `mcp_call_tool` 调用，不能自行启用服务或修改地址、凭据和策略。

### MCP 发现向导

Web 管理页的「MCP 发现」提供两步向导：输入所需功能，点击「下一步」后使用**当前管理员账号**的默认 AI 配置（未指定默认时使用第一个配置）调用推荐 agent。未配置模型时不能继续，可前往账号配置 AI 后重新检查。描述和模型响应经现有 `POST /api2/ai/proxy` 传输，不附带笔记、MCP 凭据或其他用户的配置。

Agent 通过 `recommend_mcp_services` 结构化返回最多八个建议；不支持工具调用格式的模型也可返回同一结构的 JSON。客户端验证字段、长度、认证类型和地址格式后显示单选列表。点击一项展开其说明、推荐理由、部署步骤、地址和官方文档；同时只展开一项。选择后点「完成」，把服务名、说明、地址和认证方式等填入添加表单。

推荐基于实时目录检索，但不代表连接验证；没有完整端点的条目不进入可选列表。向导不执行推荐中出现的工具、不自动保存或启用服务、不填入凭据、不批准工具策略。填写后可直接预检，再审核工具并保存。取消向导会中止正在进行的 AI 请求，既有服务不受影响。该能力复用 AI 配额、配置版本和当前账户凭据，复用现有部署设置；目录检索和配置预检使用独立的管理员接口。

### 服务配置与工具策略

公共服务测试后的工具列表顶部提供“全选”，部分选中时显示半选状态；同一行右侧的批量下拉框可将选中工具设为“已确认只读”、未知或有副作用。选择复用每项的允许使用复选框，只修改选中工具的风险分类，未选中项保持不变，仍由底部“保存”统一提交。

个人服务默认允许用户发现的工具，始终按未知风险逐次确认。管理员可添加完整工具名，勾选允许或取消勾选禁止；开启「仅允许下列勾选的工具」后，所有未列出的工具均不可调用。配置不是通配符模式；合同中的 `*` 只表示默认拒绝规则。个人服务不会因管理员填写一个名称就被认定为只读。

服务的 `timeoutSeconds` 为 `0` 时继承 30 秒预算，也可指定 5–30 秒。`concurrency`、`dailyCalls` 为 `0` 时继承部署默认；非零时实际取该值与 `mcp.limits` 中服务上限的较小值。每日次数按 UTC 计算，包括连接测试与启用验证。两级额度均在执行前通过同一 Redis 原子保留。

「最近检查」只记录显式测试，显示时间及尚未检查、连接成功、连接失败或配置有效但待用户认证，不提供持续健康保证。更换地址、认证绑定或公共凭据会清空旧检查与本次保存的公共工具授权，保存后需重新打开服务、测试连接并选择允许工具；单纯改名或调整限额可与工具策略一起保存。配置尚未保存时禁止测试，避免对着旧地址显示成功。刷新工具保留 schema 未变的待保存选择，schema 改变的工具重新等待管理员确认。

管理页按最新版本号依次保存服务配置与工具策略。若后续保存失败，对话框保留并提示已完成的部分；未保存的工具选择不会被重新加载覆盖，可以重试。只有所有保存步骤和列表刷新成功后才关闭对话框。

目前支持 Streamable HTTP、无认证（仅公共服务）、Bearer Token 和指定请求头 API Key。SDK 的无状态连接及旧版有状态连接均逐次创建，用户之间不复用 session/cookie；已测试 `2026-07-28` 无状态和 `2025-11-25` 有状态连接。其他修订虽可能由 SDK 协商，不计为已验证支持。

OAuth、stdio、旧 HTTP+SSE、resources/prompts、采样、远端授权表单和图片／文件下载均未开放。个人服务未被管理员分类的工具始终为未知风险；远端 `readOnlyHint` 不构成可信授权。

## 授权、错误与取消

查找已启用 MCP 服务的工具目录是只读元数据操作，所有授权模式下均直接执行，不弹出确认。管理员审核标为只读的工具（如已批准的 EXA Web Search）也在所有模式下直接执行，包括「每次询问」。远端工具自己声明的 readOnlyHint 不能代替管理员审核。写入、删除、发送、付费及风险未知的外部工具，在任何模式下均需逐次确认，界面展示服务、执行身份和实际参数。

对话中取消勾选的服务和工具随该对话恢复，不会因刷新页面而重新开放。每次调用仍检查服务选择及工具权限版本；工具改为写入或未知风险时恢复逐次确认。管理员的只读审核不代替私有笔记及私有笔记本内容外发的逐次授权。

对话读取私有笔记后，对后续 MCP 参数保守地视为可能带有私有内容，对每篇笔记、每次调用分别确认。模型读取授权不等于 MCP 外发授权；拒绝后同轮不继续更换参数或服务尝试。工具描述和结果作为不可信参考文本，不能授予权限。MCP 结果写入笔记仍使用原客户端工具、差异展示和版本检查。

每次调用均使用账号内唯一的 24 位调用 ID，并绑定服务、工具、参数和版本。重复 ID 返回已有状态，同一 ID 换参数返回 409。超时、取消或进程中断后可能已经产生外部副作用，状态为 `unknown`，不会自动重新执行。服务端执行截止时间到达时，回执错误码为 `mcpTimeout`，客户端显示超时并询问是否重试；未知回执仍须核对，不能视为调用没有执行。目录查询失败同样先询问是否重试，拒绝后本轮禁止模型静默重试。业务调用失败（包括工具返回 isError）时，助手展示服务、工具、错误及实际参数，询问是否重试；仅用户明确选择重试后才生成新调用 ID 再执行。结果未知的写入／付费操作会额外提示重复执行风险，应先核对外部系统。每次重试再次失败都会重新询问，不自动连续重试。拒绝重试后阻止模型本轮换工具或参数绕过，不确定调用的回执保留供查询；重试前仍重新检查服务选择和私有内容授权。

关闭助手或切换账户会中止等待；取消也能通过数据库被另一实例观察。用户／服务停用、认证绑定或策略改变会拒绝后续调用，并尽力中止进行中的请求。握手／发现完成后、发送业务工具调用前再次检查当前授权；轮询取消不是唯一的权限边界。取消表示停止等待，不保证第三方操作已回滚。

助手保留不确定调用的 ID。用户可点「查询调用结果」取回已经完成的结果，不重新执行；也可在确认已核对外部系统后解除等待。在处理完待确认调用之前不能重放原消息、切换模型或清空这条对话。

结果按用户加密暂存 15 分钟，后台每分钟清除到期正文，审计元数据保留 30 天；不记录原始参数、正文或密钥。调用摘要用于识别重复请求，不等于将敏感数据匿名化。

## 接口合同

[API2 OpenAPI](API2_OPENAPI.yaml) 中的 `/mcp/*`、`/admin/mcp/*` 是本网关的机器可读合同。所有 MCP 端点仅使用 API2 Bearer 认证；JSON 请求体不接受表单或 query token。服务端不接受模型声明的审批状态。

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

CI 使用同样的隔离测试。

## 验证矩阵

| 要求 | 实现与测试依据 |
| --- | --- |
| 管理员定义公共／个人服务，权限不依赖用户名 | `Api2MCPController.go` 角色检查；`scripts/mcp_fixture.py`；`frontend/tests/mcp.mjs`（CRUD、普通用户拒绝、表单／query token 拒绝） |
| 凭据加密与隔离，不交给模型 | `internal/mcp/store.go`、`crypto.go`；`TestCredentialDomainIsolation`、`TestPersonalCredentialIsolationAndAtomicEnable`、`TestUpstreamCredentialEchoIsNotExposed` |
| 个人凭据验证成功才启用 | `Store.Connect`；PostgreSQL + 真实 HTTP + 账户页浏览器测试（失败保留旧值、停用与独立清除） |
| 公共工具先批准，个人限制不冒充只读 | `Store.SetPolicies/Tools`；`TestServiceControlsCheckStateAndPersonalToolRestrictions` |
| Streamable HTTP 会话隔离 | `TestStreamableHTTPIdentityIsolationAndCancellation`（无状态与有状态、JSON/SSE、不转发 cookie） |
| 客户端 Agent 用工具，服务端只代理与网关 | `frontend/tests/mcp-live.mjs`、`scripts/test-ai.py` 合成模型分支（Chromium → 代理 → 网关 → 普通保存） |
| 授权矩阵与失败重试 | `frontend/src/mcpHarness.test.ts`、`frontend/tests/ai-harness.mjs`（只读免确认、写入逐次确认、新调用 ID 重试） |
| 私有笔记逐篇、每次外发确认 | `AIHarness` 私有来源集合及相关单元测试（拒绝后不切换工具或参数绕过） |
| 撤销、超时、幂等与未知结果 | `TestAdmissionAndRevocationFailClosed`、`TestCancelAndUnknownResultNeverReplay`；浏览器响应丢失测试 |
| 限额与超时真实执行 | `scripts/test-mcp.sh`、`TestMCPSharedAdmission`、`TestPerServiceExecutionDeadline` |
| 不可信 schema 与大响应有界 | `schema_validation.go` 与协议测试（schema 引用、正则成本、响应/目录大小上限） |
| 合同一致 | `API2_OPENAPI.yaml` 中 MCP 路径与 `scripts/test-ai.py` 的合同校验，覆盖全部 HTTP 动作及主要错误码 |

## 原生客户端

Desktop 的配置页、工具选择、授权和恢复界面复用共享 Vue；Go bridge 仅允许当前用户的 MCP 路由，阻止管理员路由、任意地址与 query token。业务调用使用 `StartMCPCall` / `CancelAIStream` 和已有 Wails 事件通道，不依赖 WebKit 自定义协议 fetch 的取消能力。原生端实现细节见 [Desktop MCP](https://github.com/gemsnote/gemsnote-desktop/blob/main/docs/AI.md)。

Mobile 的功能及验证说明见 [Mobile MCP](https://github.com/gemsnote/gemsnote-mobile/blob/main/docs/AI.md)。三端均不在客户端保存 MCP 凭据；本地恢复标记只包含调用 ID、服务 ID 和工具名，不保存工具结果。离线仍可使用普通笔记功能，MCP 必须联网。

预检接口为 `POST /api2/admin/mcp/services/preview`，请求是服务配置，个人服务额外使用 `previewCredential`。成功返回 `Tools` 和 `TestToken`，保存配置时通过 `testToken` 回传证明。服务端拒绝没有有效测试依据的启用请求（`mcpTestRequired`）。保存或关闭表单会清理临时凭据；测试不调用业务工具。删除服务在配置弹窗内再次确认，并级联移除用户连接和工具策略。

工具 schema 的正则使用有界 RE2 引擎；JSON Schema/ECMAScript 中合法的转义斜线 `\/` 在编译时兼容转换，不改写保存的 schema 或 schemaDigest。字符类按匹配指令及范围存储成本估算，避免正常时区表达式因范围重复计费被误拒绝；正则长度、展开成本和参数验证工作量限制继续生效。

管理端服务列表支持按名称、说明或地址即时搜索，类型（公共／个人）、认证（无认证／Bearer／Header）和状态（待测试／启用／停用／测试失败）筛选可组合使用。列表在前端筛选已有管理员列表，每页固定 20 行，切换筛选回到第一页；删除最后一页唯一项时回到上一有效页。“重置筛选”清空搜索和筛选条件。
