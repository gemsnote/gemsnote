# AI Agent

AI 助手是 2.x 的内置功能。Web、Desktop 和 Mobile 统一使用客户端 Agent harness，模型请求经服务端单轮代理转发；模型与 API key 由每个用户在账号页自己的「AI 模型配置」中填写。

下文先描述当前客户端 Agent 与代理接口，再记录旧服务端任务链保留的后端合同（当前三端界面不使用）。应用版本为 2.0.3，API2 协议版本为 2.0.2，最低客户端版本为 2.0.0。

## 客户端 Agent

Web 在浏览器执行 Agent harness。服务端提供 `POST /api2/ai/proxy` 单轮模型代理，使用当前账户的配置解密密钥、转换模型协议并请求模型。浏览器收到文本和工具调用后自行检查授权、调用普通笔记 API2，再把工具结果发给代理进入下一轮。

请求接受普通 JSON 响应，也支持 `Accept: text/event-stream`。Web 使用 SSE 接收 delta 文本及最终 result，完整工具调用到达后才执行。请求取消会中止上游连接，配置版本或账户变化会在后续轮次拒绝旧请求。

### 界面与授权

Web/Desktop 打开助手及发送消息时立即滚动到对话末尾；从准备请求开始显示动态处理状态。回复和工具状态跟随滚动，用户上翻后暂停跟随并显示圆形向下箭头，点击返回最新消息。授权、重试和错误提示同样参与滚动更新。

Web 与 Desktop 的入口是账号头像左侧的圆形 AI 按钮。助手是可拖动、缩放的全局浮窗，右端 X 收起；切换笔记和账号、管理页面时保持会话。每次发送捕获当前笔记及所选笔记本作为上下文，本轮执行期间切换选择不会改变操作目标。未选择笔记时仍可搜索和管理笔记本。回车发送，Alt+回车换行，输入法组合状态下回车用于选字。模型和授权选择位于输入框下面。首次请求提供当前笔记的标题、ID 和格式，正文由工具按需读取，读取当前非私有笔记自动允许。私有笔记（包括继承私有笔记本的笔记）每篇每次读取均单独确认，授权只读与完全授权也不跳过；重新发送含有该笔记内容的历史消息前再次确认。列表和标题搜索默认过滤私有内容。

| 授权选择 | 其他笔记和列表读取 | 创建与编辑 |
| --- | --- | --- |
| 每次询问 | 请求授权，可选择本会话允许 | 展示差异，等待接受 |
| 授权只读 | 自动允许 | 展示差异，等待接受 |
| 完全授权 | 自动允许 | 展示差异后自动保存 |

删除、移动、共享始终单独确认。共享受普通 API2 权限约束。拒绝操作会返回工具错误，模型可继续说明或请求其他操作。

### 工具与保存

工具包括按 Unicode 码点分段读取（省略 ID 时读取当前笔记）、搜索标题（可限制笔记本）、列出和搜索笔记本、创建／重命名／移动笔记本、批量调整笔记本结构、精确文本替换、创建 Markdown 笔记、复制已读取来源的确切文本、移动、移入回收站和只读共享。编辑与复制先读取来源，替换要求原文唯一匹配。

MCP 扩展在三端增加 `mcp_find_tools` 与 `mcp_call_tool`，通过服务端网关访问已启用服务。工具目录发现和管理员审核的只读调用不提示确认；写入／未知风险工具及私有内容外发保留逐次确认。仅在模型选择相关工具时执行 MCP 发现或业务调用；目录查询失败、业务调用失败或超时后询问是否重试，只有用户确认才使用新调用 ID 再执行，超时以 `mcpTimeout` 回显，保留未确认执行结果；未知结果提示重复执行风险；配置、合同和客户端接入进度见 [MCP](MCP.md)。

写入前完成编辑器保存，检查来源 USN 和正文，经过工作区保存入口写入。保存期间暂停编辑器自动保存。AI 写入启用外部资源保护，成功后刷新笔记及列表。编辑前后的内容保留在本次执行记录中，撤销前重新校验服务端版本。

保存结果不确定时，保留同一目标 ID、原版本和差异，暂停后续工具。用户可核对已保存结果，或重试原请求。原正文已经变化时拒绝覆盖。删除当前笔记会关闭笔记，保留全局对话。笔记本调整在所有授权模式下均展示完整路径变更并要求确认；执行前重新检查目录快照，拒绝自引用、循环父级和过期方案。批量操作逐项执行，失败或取消时保留已完成项并返回未确认项及剩余项，不自动重试。私有笔记本的名称和路径也需要逐次授权，外发到 MCP 前另行确认。

### 会话与部署

客户端不限制任务轮数或模型请求总时长，直到模型完成、用户取消、账号失效或服务端返回错误。每次用户发送生成独立 runId，在本次任务的所有模型请求中复用。服务端从当前账号的模型配置读取 limits，默认全部为 0（不设置额度或超时）；各配置之间独立计数。dailyRequests 按 UTC 日期计每日模型请求，concurrentRequests 控制当前并发，maxRounds 控制本次任务模型请求，timeoutSeconds 控制单次请求，maxOutputTokens 控制输出。自动压缩和连接测试也计入请求数。限额存在时用 Redis 原子计数并续租并发槽；不再读取 ai.limits 或 GEMSNOTE_AI_LIMITS。达到限额分别返回 aiDailyQuotaExceeded、aiConcurrencyExceeded、aiRoundQuotaExceeded。

上下文接近模型配置窗口时，服务端使用同一配置自动生成摘要。摘要只包含可见历史，不包含供应商私有思考块或密钥；长历史按模型容量分块汇总。系统指令、当前请求和最近完整工具调用组尽可能原样保留；超大的已完成工具组整体压缩，禁止拆开工具调用／结果配对。摘要标为不可信参考，不构成授权，也不代替编辑前重新读取笔记。响应携带 compacted 和 history，客户端替换模型上下文，界面完整聊天记录继续保留。私有来源集合、未确认写入与 MCP 回执独立保存，压缩不能清除它们。已压缩的旧消息不能直接回放编辑，应发送新消息；当前保留的消息仍可编辑或重发。可见摘要的长度与包括推理在内的模型输出预算分开控制。常规上下文下可见摘要目标为 1024 token，服务端校验最多 4096 UTF-8 字节。摘要超长时会尝试重新生成较短的完整摘要，推理耗尽输出预算时会在模型配置限额内增加预算重试。压缩失败保留原始历史。

Web 与桌面共用的助手界面支持在同一会话直接切换模型。下一条消息使用新模型，并沿用已有文本和已完成的工具记录。供应商的私有协议状态仅沿用到同一模型配置及版本。普通出站连接与响应超时也会约束每次请求。

会话消息缓存在当前浏览器会话存储中，按服务端地址和用户 ID 隔离，打开助手时恢复当前笔记的会话，未打开笔记时只恢复未关联笔记的会话。找不到匹配历史时新建会话，空会话不写入缓存或服务端，关闭助手时丢弃。授权默认每次询问，手动授权保留在当前打开的会话。收起助手、退出登录、账号切换及重新同步清理缓存均停止执行；切换普通页面不会中断。恢复后保持空闲，未完成工具调用补充中断结果，用户发送消息后继续。私有协议块通过认证加密状态往返，绑定账户、配置、凭据、会话和消息，二十四小时有效。

Web 代理复用 AI 加密配置、模型地址白名单、PostgreSQL 和 Redis。Desktop 已使用同一组件和工具循环，笔记操作通过本地 bridge 保存到 SQLite，正常同步再上传；原生流式输出通过 Wails 事件桥接。Mobile 采用相同客户端授权和工具流程，小屏界面见其仓库文档。三端均已移除旧助手入口，联网搜索后续实现。

## 服务端配置

客户端会话通过 `GET /api2/ai/client-sessions` 获取，`POST /api2/ai/client-sessions` 保存快照，`DELETE /api2/ai/client-sessions/:id` 删除。所有操作绑定当前登录用户，不能通过提交用户 ID 访问其他账户。会话允许不关联笔记，关联字段 `noteId` 使用服务端 ID；列表返回 `noteTitle` 供显示。单个快照最大 8 MiB，列表默认返回最近 30 项。GET 可指定 `noteId` 为笔记 ID 或 `unlinked`，在 30 个名额中优先返回一条该笔记或未关联笔记的最新对话。快照包含对话和客户端工具上下文，不包含模型密钥；各端本地缓存按服务器和账户隔离。客户端按快照更新时间合并，避免旧服务端记录覆盖较新本地记录，保存失败必须提示。

默认不启用。当前存储需要 PostgreSQL。Compose 与 Release 读取 `conf/app.conf`（键名见下表第二列）；环境变量仅用于原生部署与测试覆盖，优先级高于配置文件。

| 环境变量 | app.conf 键 | 含义 |
| --- | --- | --- |
| GEMSNOTE_AI_ENABLED | `ai.enabled` | 必须为 true 才启用配置管理 |
| GEMSNOTE_AI_KEYS | `ai.keys` | JSON 对象，键为密钥版本，值为标准 base64 编码的随机 32 字节主密钥 |
| GEMSNOTE_AI_ACTIVE_KEY | `ai.active_key` | 当前写入使用的主密钥版本 |
| GEMSNOTE_AI_ORIGINS | `ai.origins` | 自定义 OpenAI Completion 地址的 HTTPS origin 白名单；内置供应商无需填写 |
| GEMSNOTE_AI_PRIVATE_ORIGINS | `ai.private_origins` | 部署者明确允许的内网/回环模型 origin，需含非默认端口 |
| GEMSNOTE_AI_PROXY_URL | `ai.proxy.url` | 可选模型代理，支持 `socks5://host:port`、`socks5h://host:port` 和 `http://host:port`。SOCKS5h 仅为内置公网 HTTPS 供应商使用代理侧 DNS |
| GEMSNOTE_AI_ATTACHMENT_ORIGINS | `ai.attachment_origins` | 可选，以空白分隔的历史站点 origin；AI 复制时识别本站绝对附件链接，不是模型出站白名单 |
| GEMSNOTE_MAIL_REDIS_URL | `mail.redis_url` | 可选账号请求额度计数及历史任务事件复用邮件 Redis 配置，也可使用 app.conf 的 mail.redis_url |

不要把真实密钥写进仓库、命令日志或文档。主密钥与数据库分开备份。轮换时先在 KEYS 中保留旧版本并加入新版本，然后把 ACTIVE_KEY 切换到新版本；已有配置读取仍依赖旧版本。当前还未提供批量重加密工具，不得直接删除仍有配置引用的旧版本。主密钥丢失后原有模型凭据无法恢复，需要用户替换模型 API 密钥。

profile 的 baseUrl 包含 API 版本路径，例如 https://api.openai.com/v1。内置供应商地址由服务端固定允许；自定义 OpenAI Completion 地址需在 `ai.origins` 中列出 origin。OpenCode Go 使用 `https://opencode.ai/inference/go/v1`，请求带稳定的 `x-opencode-session` 与 Gemsnote User-Agent；Cline Pass 使用 `https://api.cline.bot/api/v1`，请求带 `X-Response-Format: openai`。回环地址在 Docker 中指服务端容器。连接固定已验证 DNS 地址并拒绝重定向。模型配置可选择使用部署者指定的代理。可信 TUN 代理若使用 `198.18.0.0/15` 合成地址，可由部署管理员启用 `ai.allow_fake_ip=true`；该例外仅限白名单 HTTPS 域名，TLS 域名校验仍然有效。测试和调用不携带 Gemsnote cookie/token。主密钥配置不完整时，AI 显示未配置，不影响笔记功能。

在「账号 → AI 配置」新增或编辑模型时，勾选「使用服务端代理」。旧配置和新建配置默认直连。代理只用于该配置的模型请求，包括连接测试、对话和后台任务。模型域名仍由服务端解析并校验全部地址，HTTP 代理必须支持向 IP 发起 CONNECT。代理故障时请求返回错误，服务端不会改走直连。

AI 复制改写受管理的相对附件链接，以及匹配站点配置、当前请求主机或 GEMSNOTE_AI_ATTACHMENT_ORIGINS 的绝对链接；匹配后使用新附件 ID 和相对地址，避免继续依赖旧域名和原文件。协议、主机和端口须匹配，外站 URL 和普通 ID 文本保持不变。历史域名只参与文本识别，不发起网络请求，也不赋予模型出站权限。Compose 的 AI 叠加文件已提供此可选变量。

## 当前 API

全部位于 /api2，使用现有 Bearer token。不返回任何明文或密文凭据。写请求为 JSON。

AI 路径始终拒绝 URL 中的 token，即使部署为旧客户端开启 `api2.allow.query.token` 也不例外。事件连接按原始凭据持续检查，会话注销或令牌撤销后停止发送；每账户跨 Web 实例最多 8 个同时订阅，超额返回 aiTaskLimit。订阅租约自动过期，慢连接受写超时约束。

助手和模型配置视图固定打开时的凭据，账号变化后拒绝迟到结果和新操作，关闭视图会终止本地等待和模型请求，不会借用新账号的 token。已经保存的笔记不因关闭助手而撤销。

完整路由与 schema 见 [API2 OpenAPI](API2_OPENAPI.yaml)（同时包含 API2 其余路由，可直接导入 Swagger UI / Redoc）。AI 路径的 schema 由 `scripts/test-ai.py` 对真实 HTTP 响应校验。

| 方法与路径 | 请求与响应 |
| --- | --- |
| POST /api2/ai/proxy | 单轮模型代理，JSON 请求包含 profileId、profileVersion、conversationId、messages、tools 及可选私有协议状态；支持 JSON 或 SSE 响应，见[客户端 Agent](#客户端-agent) |
| GET /api2/ai/profiles | 返回 {Ok:true,Profiles:[]} |
| POST /api2/ai/profiles | 创建配置，返回 {Ok:true,Profile:{…}} |
| PATCH /api2/ai/profiles/:id | 完整配置字段及 version，返回更新后的配置 |
| DELETE /api2/ai/profiles/:id | {version:number}，返回 {Ok:true} |
| POST /api2/ai/profiles/:id/test | {version:number}，成功返回 {Ok:true} |

配置字段：label、apiStyle（openai-chat 或 anthropic-messages）、model、baseUrl、reasoning（按协议、模型系列和供应商校验，见“模型协议”）、contextLimit（1024–2000000）、default、version。响应还包含 id、hasKey。创建时需要 apiKey；修改时不传 apiKey 表示保留。密钥为空不代表删除，删除整个 profile 才移除凭据。删除/更新其他用户或过期版本返回统一冲突，避免泄露资源是否存在。

## Web 使用

部署者启用后，用户可在账号页的“AI 模型配置”中创建自己的模型配置，填写供应商实际支持的模型 ID、版本路径和 API key。模型凭据只发送到本服务端加密保存；再次打开配置只显示是否已保存密钥，不回显密钥。主动点击测试连接前确认可能产生费用，不自动测试。

点击头像左侧的圆形 AI 按钮，打开可拖动、缩放的全局助手浮窗，默认以当前笔记为上下文，也可搜索笔记及调整笔记本结构，右端 X 收起；回车发送，Alt+回车换行。模型和“每次询问／授权只读／完全授权”放在输入框下，已发送消息可以编辑或重发。正文由客户端工具按需读取，不再提供正文开关、片段选择或笔记本范围控件。其他笔记读取按当前授权模式处理，私有笔记每篇每次读取均单独确认。

开始前等待编辑器保存。模型提出修改时展示标题、正文和标签的前后差异，每次询问及只读授权须接受后保存；完全授权也展示差异，再自动保存。移动、删除和共享始终单独确认。写入前核对正文、元数据和 USN，拒绝覆盖并发编辑。收起或停止会中止执行，恢复对话后保持空闲。Web 使用普通 API2 保存，客户端本地缓存与正常同步规则见各端文档。

桌面和移动端的缓存、准备同步及操作说明分别见[桌面端 AI](https://github.com/gemsnote/gemsnote-desktop/blob/main/docs/AI.md)和[移动端 AI](https://github.com/gemsnote/gemsnote-mobile/blob/main/docs/AI.md)。

## 接受正文后的资源保护

当前客户端 Agent 保存时开启 BlockExternalMedia，通过普通笔记保存接口持久化；Desktop/Mobile 先记录到本地缓存，再经正常同步上传。旧任务式助手在批准事务中开启此标记。标记随复制、同步和缓存保留，普通保存及历史恢复不关闭它。它是独立元数据，不插入或删改正文。ai-note-media-policy 迁移独立于发布版本。

API2 的笔记元数据、单篇/批量正文与共享快照返回 BlockExternalMedia；Web 的 document 响应在顶层返回。客户端上传可以保留或开启 true，false 或省略不能解除现有保护。客户端必须在展示正文前执行该保护。

Web 预览在插入 DOM 和获取图片签名前移除自动加载入口，默认只允许受管理的站内图片和内联栅格图片。外部图片需要本次预览明确允许；界面先显示目标站点及地址可能包含笔记信息的提示，允许后仍不加载 CSS、srcset、SVG 或嵌入页面，也不向外站添加访问凭据，刷新或更换正文后重置。未知站内接口不会因允许“外部图片”而变成可加载资源。过滤仅影响展示，保留原始正文；带保护的富文本采用源码编辑，避免把展示过滤结果误存回正文。

移动端默认不自动访问外站；临时加载图片的操作与验证说明见[移动端 AI 文档](https://github.com/gemsnote/gemsnote-mobile/blob/main/docs/AI.md)。上述展示保护不能追回用户主动允许加载或已由旧客户端发送的信息。

## 配置并发与能力

切换默认模型也会增加原默认配置的 version；多端修改前应重新获取列表。测试连接先保存配置，再提交当前版本；使用当前配置的同一套请求额度、并发与超时策略。测试可能产生供应商费用，需用户确认。

bootstrap.AI 包含 Configured、Available、APIStyles、Protocols、ReasoningLevels、Tools 和 Scopes。Protocols 描述协议 id、label、defaultBaseUrl、reasoningLevels 和 models，三端配置选择器以此渲染。reasoningLevels 是未收录模型的回退选项，先匹配 models 内的精确 ID，再按顺序匹配 reasoningRules 中的模型系列。可选的 hosts 将供应商专用规则限制在指定主机；候选模型附带文档 source，不表示当前密钥已有访问权限。顶层 ReasoningLevels 只是支持值的并集，不能作为每个模型的允许列表。

Tools、Scopes 和依赖 AI worker 心跳的 Available 描述旧任务服务。当前助手在客户端维护工具及授权，不使用旧 scope.allowTransfers 或 includeContent；模型代理需要服务端、PostgreSQL 和 Redis，不依赖任务 worker。Configured 表示配置管理基础已就绪；Desktop 通过 ProbeSupported 延迟到打开助手时获取配置。

## AI worker 与任务接口（保留的后端合同）

本节及其后续任务、提案和会话流程适用于旧服务端 Agent，当前三端助手界面不再使用。

使用同一 gemsnote-worker 可执行文件，单独启动 `gemsnote-worker -mode ai -concurrency 2`。AI 模式需要上述 AI 配置、PostgreSQL 的 GEMSNOTE_DB_URL 和 GEMSNOTE_MAIL_REDIS_URL；与服务端使用相同主密钥、业务数据库和 Redis 数据库编号。先由服务端应用数据库迁移，再启动 worker。AI 模式与邮件读取同一份 `conf/app.conf`（可用 `-config` 指定路径），容器内以 `-mode ai` 单独启动即可复用同一份配置。AI 队列名为 gemsnote.ai，不与邮件共用执行槽；多套部署须分开 Redis 数据库或实例。

当前任务 API 使用 JSON，均校验 Bearer 账户及资源归属：

| 方法与路径 | 请求与响应 |
| --- | --- |
| GET /api2/ai/notebooks?cursor=… | 选择授权范围所用的本人笔记本列表，每页 100 个，以服务端 ID 为游标；返回 Items、nextCursor、hasMore |
| GET /api2/ai/current-note?noteId=… | 选区对话框使用的本人有效笔记原始快照，返回 Note 和正文 SHA-256 contentDigest；仅供当前用户界面，不是模型工具，正文上限 1 MiB |
| GET /api2/ai/shared-notes?cursor=… | 逐篇选择共享参考笔记，每页 100 个；只返回 id、title、ownerId、ownerName，不返回未共享笔记本或正文 |
| GET /api2/ai/sessions?noteId=… | 当前账户最多 100 个会话，待确认/运行中优先，再按创建时间倒序，返回 Sessions |
| POST /api2/ai/sessions | noteId、profileId、profileVersion、可选 scope，返回 Session |
| GET /api2/ai/sessions/:id/runs | 最近 100 个任务，返回 Runs |
| DELETE /api2/ai/sessions/:id | 取消活动任务并清除会话内容，保留幂等墓碑 |
| POST /api2/ai/sessions/:id/runs | requestId、message、usn、includeContent，返回 Run |
| GET /api2/ai/runs/:id | 查询 Run 快照与提案 |
| GET /api2/ai/runs/:id/events?cursor=0-0 | fetch/SSE 事件订阅，Bearer 在请求头中 |
| POST /api2/ai/runs/:id/cancel | 返回取消后的 Run，重复取消安全 |
| POST /api2/ai/runs/:id/reject | 拒绝提案并取消任务 |
| POST /api2/ai/runs/:id/approve | digest 为返回的 proposalDigest，返回提交后的 Run |

Run 包含 status、snapshot、answer、proposal、proposalDigest、proposalStatus、proposalExpires、resultUsn、resultNoteId、scope 和用量。snapshot 包含来源笔记的服务端 notebookId。批准前 resultNoteId 为空，批准成功后记录结果笔记服务端 ID；当前编辑提案的结果 ID 等于 noteId。客户端批准前检查本地修订，提交期间串行化保存操作；USN 或源内容变化必须重新生成。approved 结果可安全重试查询，不重复执行写入。

scope 为 `{"notebookIds":["<服务端本人笔记本ID>"],"sharedNoteIds":["<共享笔记ID>"],"includeContent":false}`，sharedNoteIds 可省略，整个 scope 省略时仅授权当前本人笔记。本人笔记本与逐篇共享笔记合计最多 10 项，分别去重排序后固定在会话中；不自动包含子笔记本或兄弟笔记。更改范围或正文权限必须创建新会话，不能将原会话的历史发送到更窄范围的新会话。这里的 includeContent 控制其他所选内容，任务参数 includeContent 独立控制当前笔记，两者不能互相绕过。

scope.allowTransfers 默认 false，须用户在所选笔记本范围上单独启用，才向模型发送 propose_note_transfer 工具。它不授权正文读取，也不允许未经确认执行。变更此权限同样创建新会话。

scope.selection 可固定当前正文的片段，格式为 `{"usn":10,"contentDigest":"<原始正文SHA-256>","start":0,"end":20,"mode":"reference"}`。start/end 按原始正文的 Unicode 码点计数，采用半开区间，最多 8000 个码点，不规范化换行或 Unicode。界面先完成保存/上传，再读取 current-note 并验证版本后供用户选择；服务端在创建、执行与批准时重新验证来源。客户端不把自行截取的文本冒充服务端选区。

选择片段后，任务 includeContent 必须为 false，模型只接收该片段和标题/标签等元数据；get_current_note 同样不返回全文，其他读取工具也不能读取当前笔记来绕过。reference 只作参考，不允许改写正文；replace 仅对 Markdown 开放，模型的 content 字段表示选区替换文本，由服务端保留其余正文并合成完整提案，确认后才保存。富文本以 HTML 源文本选择，只作参考。更换选区、模式或来源版本创建新会话；批准后正文已变，继续操作需重新选择片段。

### 确认复制与移动

propose_note_transfer 接受 operation（copy/move）、targetNotebookId 和可选 sourceNoteId（默认当前笔记）。目标须在所选本人笔记本范围内；来源若不是当前笔记，也须位于所选范围。每次只提出一个操作，不与正文修改合并，同笔记本移动返回 aiTransferNoop。

proposal.transfer 固定来源笔记/笔记本、目标笔记本、版本、正文与元数据摘要、附件清单、总大小、结果笔记 ID 及 access 读者清单。确认界面展示操作前后除本人以外的实际有效读者。复制不继承来源的直接共享，但继承目标笔记本共享；移动保留直接共享并改用目标笔记本共享。父级笔记本的共享不继承。

批准时重查来源、目标、附件和共享关系；授权变化返回 aiSharingChanged，不能仅依赖 USN。PostgreSQL 的 ai-transfer-access 迁移为共享表、分组成员和用户身份状态写入增加事务级串行保护，覆盖 API2 写路径，不改变其请求或响应。当前采用数据库范围的保守共享锁：批准提交期间，共享、分组成员及身份状态写入可能等待，普通用户 USN 更新不受该锁影响；批准请求有 25 秒上限。单次最多检查 200 条共享关系、200 条分组成员、200 个相关用户，超限拒绝提案。

复制保留正文、格式、标签和星标，创建独立笔记和附件文件，不继承直接共享、发布状态或历史；新时间使用服务端时间。移动保留笔记 ID、正文、格式、附件和创建时间，更新服务端修改时间、USN 及双侧计数。批准结果中的 resultNoteId/resultUsn 属于结果笔记；复制时它们不能与来源笔记混用。

复制最多 100 个附件，单文件最多 32 MiB、合计最多 64 MiB，同时服从更小的上传限制。来源文件缺失、无效或复制失败均不创建副本；错误可包含 AttachmentId，分别返回 aiAttachmentMissing、aiAttachmentInvalid 或 aiAttachmentCopyFailed；数据库附件清单变化返回 aiNoteChanged。批准请求限时 25 秒。文件准备记录在数据库提交时消费，超过 24 小时且没有当前/历史引用的残留由 Web 进程回收，AI worker 不需要文件目录。

Session 列表的 activeRunId 标识已有活动任务；待确认会话优先于运行中和历史会话排序，不能被最近 100 个历史会话挤掉。重新打开助手时优先恢复活动会话的原模型和已授权范围，并明确显示笔记本数/正文权限，不自动发起新模型请求，避免刷新后遗留待确认提案占用笔记。没有活动会话时，新会话默认仍只授权当前笔记。同笔记已有待确认提案时，新任务在调用付费模型前返回 aiTaskConflict，先处理原提案。

`GET /ai/notebooks` 是分页列表而非单页增量同步结果。所有返回及提交 ID 都是服务端 ID；本地尚未上传的笔记本/笔记不出现在 AI 搜索结果中。

### 授权只读工具

| 工具 | 参数与边界 |
| --- | --- |
| list_notebooks | 空对象；仅列出会话明确选择的笔记本，父级不在范围内时不返回该父级 ID |
| search_notes | query 或 tags 至少一项；query 为忽略大小写的字面子串（不是通配符），tags 最多 5 个并采用 AND；cursor 为上页 nextCursor，limit 为 1–10，默认 5 |
| read_note | noteId、offset（默认 0，Unicode 字符偏移）；正文授权后每次最多读取 8000 字符，hasMore/nextOffset 明确剩余内容 |

关闭其他正文权限时，搜索仅匹配标题/标签，读取仅返回元数据；不将正文片段作为搜索摘要返回。当前笔记不出现在这两个工具中，必须通过 get_current_note 遵守当前正文开关。

共享上下文使用接收者自己的模型配置。选择列表按真实直接共享、精确笔记本共享和分组所有者/成员权限分页，不自动授权列表中的内容；原作者被禁用后不可选择或读取。工具返回共享来源时标记 readOnly:true、ownerId，并将 notebookId 留空，避免直接共享笔记暴露未共享的笔记本。所有写工具仍要求本人来源，即使同时选择本人笔记本并启用复制/移动，也不能改变共享原件。

每次工具读取、下一轮模型请求、任务结束及批准都会重新检查权限与引用版本；任务、历史和事件恢复前检查当前访问权限。历史保留原始任务快照，不表示重新读取了当前来源。共享撤销、来源移出共享笔记本、分组成员移除或原作者禁用后，旧派生状态不再返回，依赖它的提案不可批准。当前任务的来源 USN 变化时返回 aiNoteChanged，不混用正文版本。

接续对话会把所使用历史回答的来源 ID/USN 绑定到新任务。历史来源已经变化时，在请求模型前返回 aiContextChanged，提示清空会话或更改授权范围以新建会话；继承的引用也计入 maxReadNotes，超限事务全部回滚。已经发给供应商或下载到设备的内容不能追回；选择共享正文前应确认可向当前模型提供这些内容。

每次执行重新检查账户、任务租约及实际所有者；引用记录固定本任务首次读取的笔记 ID 和 USN，分段不能混用不同版本，后续模型请求、生成结果及批准前再次验证。源笔记在过程中更新时返回 aiNoteChanged，需重新生成。被引用笔记删除、进入回收站或移出所选笔记本后，旧会话及派生结果不可继续读取/批准，活动任务失效；可清空旧会话并重新选择范围。批准事务锁定范围和引用资源，不能只在 Controller 检查一次权限。

单个任务最多引用 maxReadNotes 个不同的其他笔记（默认 10，可配置 1–50），单会话最多 200 个不同引用。失败的超限读取不留下部分引用。仅有读取授权时，修改提案仍只作用于当前笔记；其他来源笔记的复制/移动需要额外的 allowTransfers 授权和逐次确认，不开放跨笔记正文改写。

当前客户端助手的限额在「账号 → AI 模型配置 → 运行限额」维护，随该模型配置存入数据库，不使用部署文件。默认全部为 0；调用过程中更改配置版本会在下次模型请求前拒绝旧版本。详见[客户端 Agent](#客户端-agent)。

| 配置字段 | 0 的含义 | 非零时的作用 |
| --- | --- | --- |
| dailyRequests | 不设每日额度 | UTC 当日模型请求上限 |
| concurrentRequests | 不设并发额度 | 同一用户同一模型配置的同时请求上限 |
| maxRounds | 不设任务轮数上限 | 同一 runId 的模型请求上限 |
| timeoutSeconds | 不额外设置模型请求超时 | 单次请求超时秒数 |
| maxOutputTokens | 使用供应商默认；要求 max_tokens 的协议根据模型上下文窗口分配 | 本次模型输出 token 上限，应小于上下文容量 |

压缩摘要和连接测试使用同一额度与凭据。客户端没有固定 8 轮或 5 分钟总时限。模型自身的上下文容量仍由 contextLimit 指定，接近窗口时自动压缩模型历史，界面聊天记录保持完整。压缩不能绕过私有笔记授权、待确认保存或 MCP 回执。下文继续描述保留的历史任务 API；当前界面不使用该任务队列。

同一会话仅一个活动任务，每笔记仅一个待批准提案。提案 30 分钟有效；执行租约 5 分钟。重复提交原幂等请求可返回既有任务，不因额度已满而重新计费或创建任务。

事件类型为 status、delta、tool、snapshot、error、end。带 Redis ID 的事件使用该 ID 恢复，snapshot/end 不推进游标。每次连接最长 20 秒，客户端可用当前游标重新连接；服务端重复检查资源权限。Redis 流近似保留最近 2000 条、24 小时过期；裁剪或过期返回 aiEventsExpired，客户端从 GET Run 恢复权威状态再订阅。worker 每分钟清理不活跃 30 天的 SQL 会话正文和提案，保留防重放的幂等墓碑；用户也可主动清空会话。

删除/保留期清理在同一 SQL 事务中清空载荷并写入 `ai_event_deletions`。worker 每轮扫描清除对应 Redis 流，每轮最多 100 条；清理失败保留记录重试。删除成功后 API 立即不可读取该会话，Redis 故障时流仍受原有 24 小时 TTL 限制。清理使用原子操作并留下仅含任务 ID 的 24 小时标记，阻止迟到的 worker 输出重新创建流。

反向代理必须关闭此路径的响应缓冲并允许持续传输。工具增量参数仅在完整结束并验证后才形成提案，不能执行半截参数。数据库保存最终结果，事件流故障不代表已经提交的笔记回滚。

批准事务同时更新当前图片引用索引和新旧标签计数；没有引用的旧标签写入同步可见的删除标记。图片保留与已有清理协议共享数据库行锁，正在删除的图片不能再被 AI 保存采用；移除正文引用不会删除历史所需的原件。

错误码包含 aiUnavailable、aiInvalidProfile、aiEndpointNotAllowed、aiProfileConflict、aiCredentialsUnavailable、aiProviderCredentialsRejected、aiProviderRateLimited、aiProviderUnavailable、aiTimeout、aiOperationFailed、aiDailyQuotaExceeded、aiConcurrencyExceeded、aiRoundQuotaExceeded、aiContextCapacityExceeded、aiCompactionFailed。客户端按错误码本地化，不展示未知供应商响应。

### 复制/移动的文件实现

`propose_note_transfer` 仅用于有独立转移授权的会话。模型生成提案不产生任何笔记或文件写入；只有用户确认具体操作及读者范围后，批准服务才准备文件和提交事务。

复制固定新笔记与附件 ID，保持来源不变，为附件创建独立文件，并改写实际的相对附件下载链接；不改写正文中的普通 ID。副本保留标题、正文、格式、标签和星标，使用新的服务端时间，不继承来源直接共享、发布状态或历史。移动保留原 ID、正文、格式、附件和创建时间，只更新归属及同步所需信息。源或目标变化时原提案不可批准。

附件复制先持久化 `ai_file_copies` 准备记录，再在批准事务内写临时文件、完整校验并原子发布。回滚保留准备记录供重试或回收；提交笔记、附件、引用、计数及执行结果时同时消耗记录。默认最多 100 个附件、单个 32 MiB、总计 64 MiB，单文件还受站点 uploadAttachSize 的更小限制。文件系统须允许同目录硬链接；所有 Web 副本使用同一文件存储，AI worker 不需要文件权限。

来源文件缺失、大小不符或路径无效时不创建部分副本。内部业务错误分别为 aiAttachmentMissing（409）、aiAttachmentInvalid（409）和 aiAttachmentCopyFailed（503），可附带已经授权的来源 AttachmentId，不包含服务器路径。Web 每分钟处理超过 24 小时的未提交准备记录，每轮最多 100 条、限时 5 秒，并检查当前及结果笔记历史的引用；清理不依赖模型凭据或 AI 开关。

## 模型协议

首个适配采用 [Chat Completions 原生工具调用](https://developers.openai.com/api/reference/typescript/resources/chat/subresources/completions/methods/create)。Agent 请求模型 SSE，并将文本增量写入事件流；测试连接使用非流式单轮调用。兼容端点若返回普通 JSON，验证完整响应后发送文本事件。模型由用户指定，不内置未经验证的模型 ID。不支持的供应商参数直接拒绝，不偷偷忽略思考设置。输出被截断或格式异常时拒绝当作完整工具结果执行。


增加 `anthropic-messages` 原生适配，baseUrl 通常为 `https://api.anthropic.com/v1`，管理员仍须单独将该 origin 加入出站白名单。使用 `POST /messages`、`x-api-key` 和固定 `anthropic-version: 2026-10-21`，不携带 Gemsnote 凭据或 OpenAI 参数。实现依据 [Messages](https://platform.claude.com/docs/en/api/messages/create)、[流式事件](https://platform.claude.com/docs/en/build-with-claude/streaming)及 [API 版本](https://platform.claude.com/docs/en/api/versioning)官方说明。

系统提示与 user/assistant 分离，原生 `tool_use`/`tool_result` 转换为内部中性消息；工具 schema、只读授权与批准流程不因供应商改变。文本增量可立即展示，但只有完整 `message_stop`、有效停止原因和完整 JSON 参数才形成工具结果；截断、远端媒体及其他未实现的内容块被拒绝；关闭思考时出现思考块也拒绝。启用自适应思考后，原生私有块仅在当前任务中接续，不跨供应商传递。流式错误不泄露供应商响应正文。缓存命中及创建 token 一并计入输入用量。

「思考模式」在 Chat Completions 默认档位不添加显式推理参数。GPT-5、GPT-6、o 系列及已支持的 Gemini 系列依模型接受的档位发送 `reasoning_effort`。模型系列规则也识别日期快照和供应商名称前缀。GPT-4 等无可调推理档位的旧模型保留模型默认。第三方端点上的 GPT-6 Luna 和 Sol 若沿用 OpenAI 官方 Chat Completions 的工具限制，使用函数工具时需选择「关闭」。部分较新的 GPT-6 模型要求用 Responses API 调用工具。官方 OpenAI 地址 `https://api.openai.com/v1` 上的 GPT-5 及后续 GPT 系列自动使用 Responses API，按 `reasoning.effort` 发送已选档位。请求使用 `store: false`，多轮工具调用通过加密的推理状态接续。其他模型和第三方 OpenAI 兼容地址继续使用 Chat Completions。

阿里云 Model Studio 上匹配的 Qwen 模型支持开启或关闭思考，分别发送 `enable_thinking: true` 或 `false`。Gemini 支持的档位由 Gemini 模型系列决定。

Anthropic 的 `claude-sonnet-5` 提供 off、default、low、medium、high、xhigh、max；`claude-opus-5-5` 提供除 off 以外的这些模式，因为该模型不接受关闭思考。off 发送 `thinking.type=disabled`，其余模式发送 `thinking={type:adaptive,display:omitted}`；default 不覆盖模型等级，其余写入原生 `output_config.effort`。模型与等级依据 [思考配置](https://platform.claude.com/docs/en/build-with-claude/thinking)和 [effort](https://platform.claude.com/docs/en/build-with-claude/effort)官方说明，不使用按档位猜测的 token budget。没有匹配到档位规则的 OpenAI 兼容模型使用 default。没有匹配到规则的 Messages 模型使用 off，供应商需支持关闭思考与原生工具。

候选表为服务端维护的文档能力，不是供应商实时模型列表或授权探测。自建兼容网关仍需符合所选协议/模型的请求约定。更多供应商能力、实时模型发现及 Bedrock/Vertex 独立认证尚未实现。配置管理不会自动测试连接或产生付费模型请求；显式连接测试与实际任务使用同一模型版本和等级。隐藏推理内容不进入事件/任务结果，用量按包含推理 token 的完成总量计算，输出被截断时不执行部分工具参数。


私有 thinking/redacted_thinking 块在 worker 内存中按原始顺序接续，保留签名、文本和其他原生字段；思考增量不发给客户端。接续状态绑定当前账户/任务、profile ID/版本、模型、协议、地址、等级、模型凭据摘要和可见消息，并密封原生块。任何绑定或内容改变均在发请求前拒绝。它不进入中性 JSON、数据库会话历史、任务结果、Redis 事件或跨模型摘要。任务结束/进程退出后不从数据库恢复这些私有状态。编码后的私有状态计入后续请求预算；缺少供应商用量时也保守计入输出估计。最高等级仍受任务超时和输入/输出限制，不承诺无预算上限。

## 隔离测试

`GEMSNOTE_AI_E2E=1 python3 scripts/test-ai.py` 会编译真实服务端及 worker，创建并清理一次性 PostgreSQL、Redis 和模拟模型。只使用测试模板及生成的凭据，不连接已有实例或付费模型。增加 `GEMSNOTE_AI_TEST_API_STYLE=anthropic-messages` 可用原生 Messages 模拟服务执行同一套实际 HTTP/worker/权限/批准及可选 Web 验收；默认仍为 openai-chat。设置 `GEMSNOTE_AI_TEST_REASONING=low` 可另验证已知模型的显式等级，模拟服务断言请求确实包含 low；使用测试模板中的 GPT-5.4 ID 仅验证协议，不连接真实供应商。与 `GEMSNOTE_AI_TEST_API_STYLE=anthropic-messages` 一起设置时使用 Sonnet 5 模拟服务，另验证私有签名跨工具轮次回传、API/数据库/Redis 中无私有块。

Linux 下构建 `docker build -t gemsnote:ai-development .` 后，可以设置 `GEMSNOTE_AI_TEST_IMAGE=gemsnote:ai-development` 执行同一脚本，额外验证镜像内的 Web/worker 入口和非 root worker。镜像测试当前使用 Linux host 网络连接回环测试服务，不作为正式部署配置；仍需 Go、Docker 和 Python 3。测试不会启动项目现有 Compose 服务，也不挂载实际笔记或数据库目录。

设置 `GEMSNOTE_AI_TEST_SERVER_USER=10001:10001` 可再验证显式非 root 的 Web 容器。脚本为该容器挂载独立临时可写文件目录，检查 Web 和 worker 的实际进程 UID，并执行上传、提案、批准和副本下载；这不修改镜像的默认 Web 运行用户。复制/移动测试通过公共 JSON 会话接口显式授权，并检查未授权会话的模型请求不包含写工具，不使用 SQL 绕过授权。

加上 `GEMSNOTE_AI_TEST_BROWSER=1` 会调用 `frontend/tests/ai-live.mjs`，用 Chromium 加载该临时服务端实际提供的 Vue 页面，不拦截浏览器 API。它验证 Bearer/SSE、确认前不变、编辑保存及复制授权/确认/刷新。需要已安装 frontend 的 npm 依赖和 Chromium（系统 Chromium 或 Playwright 浏览器）；原生服务端模式还需先构建 frontend/dist。此项与 `frontend/tests/ai.mjs` 的 API 测试桩范围不同，仍使用本地模拟模型，不代表实际供应商或桌面/手机设备验证。

加上 `GEMSNOTE_AI_TEST_SCHEMA=1` 可将真实 HTTP 成功响应与 API2_OPENAPI.yaml 中的 AI 路径校验，额外依赖见 [AI 测试依赖](../../scripts/requirements-ai-tests.txt)（PyYAML、jsonschema）。脚本将 OpenAPI 3.0 的 nullable 转换为 JSON Schema 空值类型，保留内部引用；检查配置、能力、选择列表、会话及任务/提案响应，而不只是 YAML 语法。此项可与镜像及浏览器验证同时启用。CI 和 Release 的 AI 验证步骤已配置独立 Python 环境、Chromium、schema 与真实 Web 页面验证；工作流尚未在 GitHub 执行本次未提交代码。



### 多进程与故障验证

在上述一次性环境中加 `GEMSNOTE_AI_TEST_FAULTS=1`，脚本会启动第二个 Web 实例及替代 worker，验证跨实例审批幂等、普通保存与批准竞争、事务失败回滚、SSE 游标/全局订阅上限、取消、Redis 暂时不可用、队列恢复、并发任务额度和多版本密钥轮换。脚本会真正终止执行中的 worker，等待原有五分钟租约到期，核对任务中断、模型没有重放、笔记没有被写入；不通过改数据库时间缩短等待。

另加 `GEMSNOTE_AI_TEST_GO_RACE=1`，可在同一临时 PostgreSQL/Redis 下执行相关 Go 竞态测试。此模式使用测试保护所需的本机端口 16432 和 16391，若被占用应先结束相冲突的测试，不连接替代生产实例。测试完成或失败都会停止本次创建的进程及容器，清理自建临时目录。只读挂载、非 root 及共享文件目录仅用于这次测试。

CI 和 Release 验证在 `openai-chat:default` 用例启用上述两项，其余三个协议/等级用例运行通常联调，避免重复等待租约。源码模式和本地开发镜像模式均已通过实际多进程故障测试；这不等同于长期压力验收。原生桌面窗口的独立验证步骤及平台依赖见 [Desktop AI 文档](https://github.com/gemsnote/gemsnote-desktop/blob/main/docs/AI.md)。

## 富文本结构化提案

本人富文本笔记在勾选“包含当前笔记正文”且未选择正文片段时，模型获得 richText 文档锚点，可以通过 propose_note_updates 返回 richTextEdits。此时禁止模型提交 content 字段；服务端从原始 HTML 计算完整 content 和 richTextChanges。没有全文授权时仍仅允许标题/标签建议。

操作为 replaceText（nodeId、text）及 appendBlock（文档 nodeId、block）。block.type 仅接受 paragraph、heading、quote、code、bulletList、numberedList；heading 另带 level 1–6，列表带 items，其余带纯文本 text。所有新增文本转义，不能注入 HTML、链接或媒体。已有结构与资源不被整体重写，富文本选区仍只读。精确字段见 [API2 OpenAPI](API2_OPENAPI.yaml)。

Proposal 新增可选 richTextEdits 与 richTextChanges。后者由服务端推导，包含 operation、nodeId、before、after 以及追加时的 kind；三端以纯文本展示并按既有批准接口确认。快照、授权、来源版本或操作/候选/差异不一致时拒绝，批准重放返回原结果 USN。批准后记录历史、更新同步版本及资源引用，保持 IsMarkdown=false；正文改变仍受持久外部资源保护。


## 跨模型摘要接续

新增 `GET /api2/ai/sessions/:id/handoff`，返回 `Handoff`：sourceSessionId、noteId、usn、scope、includeContent、messages、previousSummary、references、digest。messages 仅包含最近最多 10 轮已完成的公开 user/assistant 文本，总文本预算 32000 字节；没有付费模型请求、原生私有块、工具载荷或待执行提案。

用户核对原会话并手工编写摘要后，沿用 `POST /api2/ai/sessions` 的目标 profile/version、相同 noteId 和 scope，增加 `handoff: {sourceSessionId,digest,text,requestId}`。text 为 1–8000 个 Unicode 码点且不全为空白，requestId 为新的 24 位十六进制 ID；相同内容重试复用 ID，改变内容则新建 ID。返回 Session.handoff（sourceSessionId、text、includeContent）；会话列表也返回此字段供三端恢复。

确认不启动任务；用户发送下一条消息时，服务端将确认的普通文本作为不可信参考数据加入新会话。原会话、授权和来源版本变化返回 aiContextChanged，原会话仍有活动/待确认任务返回 aiTaskConflict。摘要涉及当前全文而新任务关闭全文时返回 aiHandoffContentRequired。来源权限撤销后拒绝读取和继续；引用版本变化后拒绝任务。清除新会话删除其摘要与引用，原会话保持独立。

此摘要流程适用于显式创建新后台任务会话。摘要确认窗口只展示纯文本，取消或确认均不发起模型请求。精确 schema 见 [API2 OpenAPI](API2_OPENAPI.yaml)。

## 本地运行配置文件

源码 Compose 与 Release 都读取 `conf/app.conf`，键名与上表第二列一致；环境变量只作为原生部署与测试的覆盖，优先级更高。`GEMSNOTE_CONFIG` 仅覆盖 Compose 的运行时挂载路径，不改变镜像构建模板；详见[部署指南](../DEPLOYMENT.md#源码-docker-compose)。
