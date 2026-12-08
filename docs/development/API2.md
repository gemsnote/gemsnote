# Gemsnote API2

开发中的 MCP 扩展独立记录于 [MCP 配置与接口](MCP.md)及 [MCP OpenAPI](MCP_OPENAPI.yaml)，入口由 bootstrap 的 `MCP.Configured` 判断；尚未发布，不改写已发布的 `2.0.0` 标签或 Release。

Web 客户端 Agent 使用新增的 `POST /api2/ai/proxy`。代理返回文本、工具调用和加密协议状态，浏览器通过普通 API2 执行授权后的笔记操作。JSON 与 SSE 合同见 [AI OpenAPI](AI_OPENAPI.yaml)，执行与授权规则见 [客户端 Agent](AI_CLIENT_HARNESS.md)。

2.0.0 的 AI 扩展独立合同见 [AI 接口与配置](AI.md) 和 [AI OpenAPI](AI_OPENAPI.yaml)。该扩展从 API2 2.0.0 起提供；1.1.0 的接口记录保留在后文。

该扩展还在 API2 笔记/正文同步及共享快照中增加 BlockExternalMedia，用于保留 AI 改写正文的资源保护。document 响应在顶层返回；客户端上传只能保留或启用，不能通过 false 关闭已有保护。详见 [AI 资源保护](AI.md#接受正文后的资源保护)。

`POST /api2/save` 接受可选布尔字段 `blockExternalMedia`。客户端 Agent 保存时传 true，创建或更新笔记均启用资源保护，后续普通保存传 false 或省略该字段会保留已启用的保护。

## 文档基本信息

| 项目 | 说明 |
| --- | --- |
| 接口前缀 | `/api2` |
| 使用方 | Web、新桌面客户端和 Flutter 移动客户端 |
| 当前版本 | `2.0.0`；`1.0.0` 为首个定稿版本 |
| 版本来源 | [app/version/VERSION](../../app/version/VERSION) 与 [app/version/API_VERSION](../../app/version/API_VERSION)，分别用于服务端发布版本与 API2 响应；数据库迁移使用独立标识 |
| 路由与编码 | [conf/routes](../../conf/routes)、[Web 请求实现](../../frontend/src/api.ts)及对应控制器 |
| 接口范围 | 服务端仅提供 `/api2`；`/api` 已移除 |

本文按 2.0.0 增加的部分、1.1.0 增加的部分、1.0.0 原来的部分介绍接口。
2.0.0 是当前版本；后续由维护者明确指定下一个发布版本，功能与数据库调整不自动提升发布版本号。`min_version` 仍为空。
接口前缀不代表统一的编码格式：JSON、表单和 multipart 必须按各端点要求使用。
API2 只开放路由表明确声明的动作和 HTTP 方法，不通过旧通配路由补充别名。

## 2.0.0 增加的部分

应用版本与 API2 协议版本目前均为 `2.0.0`，但分别由版本文件维护。`/api2/system/version` 的 `version` 是协议版本，新增 `app_version` 为服务端应用版本；关于窗口优先显示应用版本，客户端兼容性判断继续使用协议版本。登录响应对应新增 `Server.AppVersion`。

Desktop 和 Mobile 的最低 API2 要求为 `2.0.0`。旧 `/api` 已移除。AI 使用客户端 Agent 与单轮模型代理，独立合同见 [AI OpenAPI](AI_OPENAPI.yaml)。

### 私有笔记与笔记本

笔记和笔记本元数据增加 `IsPrivate` 布尔字段，默认 `false`。私有笔记本的所有子笔记本和笔记在 AI 读取规则中继承私有状态；笔记仍可单独设为私有。API2 的笔记本同步、笔记同步、笔记列表和文档响应返回该字段；`/api2/document` 还返回顶层 `AIPrivate`，表示当前笔记或其任一上级笔记本为私有。

- `POST /api2/notebook/private`：JSON `{"notebookId":"<ID>","private":true,"usn":4}`，仅所有者可修改有效笔记本。
- `POST /api2/note/private`：JSON `{"noteId":"<ID>","private":true,"usn":4}`，仅所有者可修改有效笔记。

传 `false` 取消直接私有标记。`usn` 必须与服务端记录一致，成功响应包含新的 `Usn`；修改增加同步 USN，且不覆盖笔记的其他内容。私有是 AI 访问控制，并非共享或用户权限控制；普通用户仍按原有权限打开自己的笔记。Web 客户端 Agent 每次将私有笔记内容交给模型前都需要对该篇单独确认，三种默认授权模式均不能跳过，历史工具结果再次发送也要重新确认。服务端旧任务式 Agent 没有逐次确认通道，因此拒绝读取私有笔记及其标题，包含私有笔记本的笔记。此扩展从 API2 2.0.0 起提供。

## 1.1.0 增加的部分

### 元数据与正文分批同步

客户端先调用 `GET /api2/note/getSyncNotes?afterUsn=<USN>&maxEntry=500`，每批读取最多 500 条元数据；按本地 USN 筛选新增、变化或正文未缓存的笔记，再调用 `POST /api2/note/getNoteContents`。重新同步下载全部正文，普通完全同步跳过 USN 相同且正文已缓存的笔记。

正文接口使用 JSON `{"noteIds":["<服务端笔记 ID>"]}`，每批 1–20 个互不重复的有效 ID；必须全部属于当前用户，否则返回 `Ok:false`。成功返回按请求 ID 排列的笔记数组，每项包含完整元数据、对应的 `Usn` 和真实 `Content`（允许空字符串），支持 gzip。

多篇正文的未压缩 JSON 总量限制为 8 MiB，超过时返回 HTTP 413、`Msg:noteBatchTooLarge`；单篇超大正文允许单独读取。客户端遇到 413 或传输超时会拆小批次；单篇请求仍保留正文专用超时与取消能力。正文暂不可读取时返回 HTTP 503、`Msg:noteContentUnavailable`，不得把缺失正文视为空笔记。

正文及其对应版本成功保存后才能确认 USN。分页游标使用元数据页的原始 USN，不能使用下载正文时更新后的 USN 跳过中间记录；失败与取消均不得提前推进游标。图片和附件沿用后台下载机制，不纳入正文批次。

实际 PostgreSQL 回归脚本为 `scripts/test-sync-batches.py`，仅能对一次性本机实例运行，须设置 `GEMSNOTE_DISPOSABLE_API2=1` 和 `GEMSNOTE_TEST_PG_CONTAINER=gemsnote-api2-...`，可通过 `GEMSNOTE_API2_URL` 指定地址。脚本会写入测试数据，不可指向实际部署实例。


### 共享导航与接收者笔记本归属

`GET /api2/bootstrap`（以及 `/api2/web/bootstrap`）增加 `Sharing`：

- `Suggestions`：当前账号已有共享记录中的接收者（并合并仍有效的共享接收者），每项为 `{UserId, Username, NoteIds:[]}`，按用户名排序并去重。取消单篇共享后仍可作为再次共享的候选；删除/禁用的账号不返回。仅暴露用户名，不提供全站搜索或接收者邮箱。
- `Recipients`：当前用户共享出去的有效笔记，按接收者去重分组；每项为 `{UserId, Username, NoteIds}`。包含直接共享、笔记本共享和用户组共享，不返回对方的邮箱等私有资料。用于“我共享的”列表，以及笔记信息栏的“已共享给”。
- `Owners`：共享给当前用户的作者列表，每项包含公开的 `UserId`、`Username`，不包含邮箱等私有资料。供 Web 和离线客户端在笔记信息栏显示“共享自”。
- `Placements`：当前接收者的 `{原文笔记ID: 自己的目标笔记本ID}` 映射。仅返回仍有阅读权限、且目标笔记本仍有效的记录。
- `PlacedShares`：上述已归类共享笔记的元数据，包含 `IsShared:true`、`Perm:0`；`NotebookId` 为接收者自己的归属。Web 可将它们合并到对应笔记本和所有笔记列表，按 `NoteId` 去重。原有 `TotalNotes`、`NumberNotes` 仍只计自己的笔记；界面展示的数量额外加上有效归类共享笔记。

`POST /api2/shared/move` 使用 JSON：`{"noteId":"<原文 ID>","notebookId":"<接收者自己的笔记本 ID>"}`。成功返回 `{"Ok":true}`。调用者必须是拥有当前阅读权限的接收者，目标必须是调用者有效的个人笔记本；拒绝移动自己的原文、无权限的原文、回收站笔记和他人的目标笔记本。该操作只写接收者归属，不更新原文、作者笔记本、USN 或修改时间，也不赋予编辑权限。

`POST /api2/document` 打开收到的共享时返回 `Writable:false`，`Note` 增加 `IsShared:true`、`Perm:0`，若已归类则 `NotebookId` 使用接收者的归属。原作者打开同一笔记仍看到原来的笔记本。复制继续使用 `POST /api2/note/copySharedNote`，生成由接收者拥有、可独立编辑的新笔记；移动和复制是不同操作。

`POST /api2/shared/snapshots` 的创建响应也附带 `Sharing`，用于客户端随完整共享快照更新导航缓存；不改变快照分页条目和 `Total` 的定义。撤销共享后，服务端不再返回归类条目，已复制的独立笔记不受影响。离线缓存的权限更新仍须等客户端联网同步。

数据库启动时幂等执行 `shared-note-placements` 迁移，创建 `shared_note_placements`，以用户 ID 和原文笔记 ID 作为唯一键。旧 `/api` 和旧 Web 控制器的响应结构不增加上述字段；原文的 `notes.notebook_id` 不变。已有迁移表中的数字标识（包括 `1.2.0`、`1.3.0`）继续保留，仅作为内部迁移标识，不表示发布过这些版本。

`POST /api2/share/addShareNote` 的表单字段仍为 `noteId`、`emails[0]`（可多个）及 `perm`；`emails` 为保留的字段名，API2 现在同时接受用户名或邮箱，去掉首尾空白并忽略大小写。响应继续按提交的字符串返回 `{Ok, Msg, Id}`。禁止共享给自己、禁用或不存在的账号，且只能共享本人有效笔记；共享权限始终为只读。`/api2/web/shareMembers` 和 `/api2/share/deleteShareNote` 也使用表单编码，后者返回 JSON 布尔值。旧 `/api` 行为不变。

回归：在一次性本地 PostgreSQL/API2 实例中运行 `scripts/test-sharing-navigation.py`（要求 `GEMSNOTE_DISPOSABLE_API2=1`、`GEMSNOTE_TEST_PG_CONTAINER=gemsnote-api2-test-...`；可用 `GEMSNOTE_API2_URL` 指定本机地址）。此脚本创建测试数据，不能对实际部署实例运行。界面回归为 `node frontend/tests/shared-notes.mjs`。

### 用户启用状态

用户新增 `flag`（PostgreSQL 列名）：`A` 为 available，`D` 为 disabled。新用户和升级前没有状态字段的用户默认 `A`。

- `POST /api2/admin/flag`：管理员使用 JSON `{"userId":"<用户 ID>","flag":"D"}` 禁用用户，`flag:"A"` 重新启用。只接受这两个值；其他值返回 `Ok:false, Msg:invalidUserFlag`。
- 管理员不能禁用自己，返回 `Ok:false, Msg:cannotDisableSelf`。普通用户不能调用此接口。数据库操作会重新检查操作者仍是可用的管理员。
- `/api2/admin/data` 用户列表新增 `Flag` 字段，Web 显示“可用／已禁用”并提供切换按钮。
- 修改状态会撤销该用户的 Cookie 会话、API token 和密码／邮箱验证令牌。禁用状态下，正确密码登录返回 `userDisabled`；旧会话的受保护请求返回 `NOTLOGIN`。公开 bootstrap 返回 `User:null`。
- 重新启用不会恢复旧凭据，需要重新登录。笔记、笔记本和附件均保留；用户角色也不会因禁用／启用而改变。
- PostgreSQL 的角色、状态修改及登录会话写入共享事务锁，防止并发禁用后写回有效 token，或并发禁用／降级清空所有可用管理员。

旧 `/api` 保留请求格式和用户 JSON 字段，但同样拒绝被禁用的账号；没有给旧用户 JSON 增加 `Flag` 字段。桌面／移动客户端离线缓存不是服务端权限的一部分，服务端禁用不会远程删除已经下载的数据。

### 用户角色

管理端创建账号：`POST /api2/web/adminRegister`，参数 `username`、`email` 必填（当前接受表单参数），不接受管理员指定初始密码。用户名至少 4 位，仅限英文字母、数字、下划线、连字符，按小写保存和检查重复。创建后账号没有可登录密码，返回 `Ok`、`UserId`、`TaskId`、`MailError`；`Ok:true` 表示账号已创建，非空 `MailError` 表示验证邮件未能入队，不应重复创建账号。管理员可通过 `/api2/user/emailStatus` 携带 `taskId`、`userId` 查询投递结果；普通用户只能查询自己的邮件任务。

管理员可调用 `POST /api2/admin/resendVerification`，JSON 参数为 `{"userId":"<用户 ID>"}`，向账号当前未验证邮箱重发邮件。仅管理员可调用；拒绝不存在、已禁用、已验证或正在更换邮箱的账号，复用每账号 60 秒发送间隔。返回 `TaskId` 供查询投递结果。创建及重发验证邮件按请求头 `Accept-Language` 选择中英文内置模板，语言在入队时固定。

新用户点击验证邮件，通过 `POST /api2/web/verifyEmail` 验证后，返回短期设置密码凭据 `ResetToken`；Web 跳转至 `/findPassword/:token?setup=1`，由用户设置并确认密码。设置密码仍调用 `/api2/auth/password/reset`。凭据有效期为 2 小时，仅用于尚未设置密码且邮箱已验证的账号，成功后立即失效；重复打开验证链接可继续未完成的设置，但不会延长有效期。已有密码的账号正常验证邮箱时 `ResetToken` 为空。未收到邮件或设置凭据过期，可通过找回密码重新获取邮件；通过恢复邮件设置密码也会将当前邮箱标记为已验证。服务端仅保存密码哈希。

验证／密码设置链接失败返回明确错误码：`verificationLinkMissing`（缺少参数）、`verificationLinkInvalid`（记录不存在、已使用、已被替换、用途或账号状态不匹配）、`verificationLinkExpired`（确实超时）、`verificationLinkNotYetValid`（服务端时钟早于记录时间）、`userDisabled`（账号被禁用）。无效链接提示用户检查站点地址和最新邮件，不将“在另一实例找不到记录”报告为超时。

邮箱状态：`Email` 为当前生效地址，`Verified` 仅表示该地址是否已验证。API2 的 `/bootstrap`（`User`）、`/user/info` 和管理员用户列表额外返回 `PendingEmail`：有效改邮箱验证记录中的新地址，没有待验证地址时为空字符串。新旧邮箱分别保存在用户记录和持久化验证记录中，不依赖浏览器缓存。验证成功前，旧邮箱继续用于登录、找回密码；成功后才一起更新 `Email` 和 `Verified=true` 并消费验证记录。验证记录过期后不再显示待验证地址，需要重新发送邮件。旧 `/api` 用户资料响应保持不变。

不提供用户自行注册功能。账号只能由管理员通过 Web 用户管理创建；`/register`、`/doRegister`、`/api2/auth/register` 均不是公开注册入口。

- `POST /api2/admin/role`：JSON `{"userId":"<用户 ID>","role":"admin"}`，`role` 仅支持 `admin`、`user`。仅管理员可调用。成功返回 `Ok:true`，普通用户调用返回 HTTP 403 和 `noAuth`。
- 禁止管理员将自己设为 `user`，返回 `Ok:false, Msg:cannotDemoteSelf`。修改别人的角色时重新检查操作者权限；PostgreSQL 在事务锁内完成，避免并发相互降级导致无管理员。
- `/api2/admin/data` 的用户列表新增 `Role` 字段，Web 提供角色设置入口。新用户默认 `user`。角色变化在后续请求立即生效，不要求退出登录。
- 数据库迁移为用户添加角色字段；启动时只初始化尚无角色的原管理员；原名称已失效且未保存管理员 ID 时，可从唯一的旧全局配置拥有者恢复，不会覆盖明确的角色设置。旧 `/api` 的用户 JSON 不新增该字段。

### 邮箱验证任务与管理员身份

- `POST /api2/web/emailChange`：表单 `email`、`pwd` 验证当前密码并向新地址排队发送验证邮件；表单 `current=true` 则重发当前邮箱验证邮件。返回 `{"Ok":true,"TaskId":"<任务 ID>","State":"queued"}`。邮箱此时**尚未修改**。
- `POST /api2/user/emailStatus`：表单 `taskId`，必须使用本人 Bearer token；返回 `TaskId`、`State`（`queued`、`sending`、`sent`、`failed`）及失败时的 `Error`。`sent` 仅表示 SMTP 接受邮件。别人的任务和不存在的任务均返回 `Ok:false, Msg:mailTaskNotFound`。
- `POST /api2/web/verifyEmail`：现有公开验证接口，表单 `token`、`change=true`，完成新邮箱验证后才修改邮箱；成功消费令牌，不可重复使用。
- `GET /api2/bootstrap` 的 `IsAdmin` 按用户记录的 `Role=admin` 判断，不再依赖可修改的用户名；桌面端仍不提供管理界面。

发送错误包括 `mailNotConfigured`、`mailQueueNotConfigured`、`mailQueueUnavailable`、`mailRateLimited`、`mailSiteURLInvalid`、`mailTemplateInvalid`、`mailTokenFailed`；投递错误包括 `mailAuthenticationFailed`、`mailRecipientRejected`、`mailConnectionFailed`、`mailDeliveryFailed`、`mailTaskExpired`。邮箱相同返回 `emailUnchanged`，密码不正确返回 `wrongPassword`。部署与状态语义见[后台任务服务部署](../DEPLOYMENT.md#后台任务服务)。

本版本增加笔记本创建幂等、图片上传回执和安全清理：

| 方法 | 路径 | 相比 1.0.0 的变化 |
| --- | --- | --- |
| POST | `/api2/client/notebook/add` | 增加可选创建键 `clientNotebookId` |
| POST | `/api2/file/pasteImage` | 增加可选上传键 `uploadId` 和可查询的上传记录 |
| GET | `/api2/file/imageUpload` | 新增上传回执查询 |
| POST | `/api2/file/cleanupImageUpload` | 新增未引用上传的显式清理 |

### 笔记本创建幂等

`POST /api2/client/notebook/add` 接受表单或 JSON：

```json
{"title":"随记","parentNotebookId":"","seq":0,"clientNotebookId":"0123456789abcdef01234567"}
```

`clientNotebookId` 是可选的 24 位十六进制 ObjectId 创建键，同时成为服务端
`NotebookId`。客户端须在第一次发送前持久保存键和请求内容。重复请求返回同一
笔记本的当前状态，不修改标题、父级、时间或 USN；遇到已删除记录返回
`creationKeyDeleted`，遇到其他所有者的同 ID 返回 `creationKeyUnavailable`，不返回其数据。
主键唯一约束处理并发重复请求。省略键沿用随机 ID 创建，不保证重试幂等。

### 图片上传回执

`POST /api2/file/pasteImage` 使用 multipart，字段为 `noteId`、`file` 和可选的
`uploadId`。目标笔记必须存在且属于当前用户。`uploadId` 使用 16–128 位 ASCII
字母、数字、下划线或短横线，建议使用持久化的随机任务 ID；同一账号内唯一。
同键、同笔记、同 SHA-256 重试返回同一文件 ID，不重复写入；不同载荷返回
`uploadKeyConflict`，清理后的键返回 `uploadAlreadyCleaned`。文件 ID 由服务端安全
随机生成，与客户端上传键独立；不能在上传记录提交前推算其 ID 并提前写入引用。
既有 Web 在新笔记保存前省略 `noteId`、`uploadId` 的上传仍可用，但不产生可清理回执。

`GET /api2/file/imageUpload?uploadId=...` 或 `?fileId=...` 仅查询当前所有者的新式上传：

```json
{"Ok":true,"Id":"0123456789abcdef01234567","Item":{"FileId":"0123456789abcdef01234567","NoteId":"abcdef0123456789abcdef01","Digest":"<64位SHA-256>","State":"pending","CanCleanup":true}}
```

摘要对应上传原始字节。`pending` 表示尚未被任何已保存引用采用；`retained` 表示
已经永久保留；`deleting` 表示清理进行中，可重试；`deleted` 表示已清理。未知、
旧式或其他账号的文件统一返回 `uploadNotFound`。数据库读取失败不会冒充“不存在”。

### 显式清理

`POST /api2/file/cleanupImageUpload` 接受 `{"fileId":"..."}` 或等价表单，成功返回
`{"Ok":true}`。仅允许清理本人新式、从未被保存引用采用的图片，不处理既有图片、
头像或附件。正文、封面、图片关系、用户资料和历史写入前先原子标记保留，清理
通过相同状态的 CAS 竞争；不使用单进程锁证明安全。已保留返回
`imageAlreadyReferenced`，即使当前正文已移除或历史已裁剪，也不自动解除保留。
清理保留数据库 tombstone，阻止后来引用及同键重传，重复清理可安全重试。
物理删除限制在应用 `files/` 下，拒绝路径穿越及符号链接。

### 数据库升级与部署

PostgreSQL 1.1.0 迁移新增上传状态、目标笔记、摘要、上传键和部分唯一索引；
部署时先停掉旧服务端进程，再升级并恢复写入；不得让缺少引用保护的旧进程同时写入同一数据库。

### 笔记本顺序

`POST /api2/notebook/reorder` 接受 JSON `{"notebookIds":["同级笔记本ID1","同级笔记本ID2"]}`，按数组顺序保存 `Seq`，返回 `true` 或 `{"Ok":false,"Msg":"错误码"}`。仅允许当前账号的未删除同级笔记本，拒绝重复 ID 和跨父级请求；不修改标题或父级，每个变更会推进 USN。客户端需发送该父级下完整的同级顺序。

## 1.0.0 原来的部分

以下接口和规则在 1.0.0 已有，后续版本继续提供。响应示例中的 `Version` 取当前
服务端版本，不表示这些字段是 1.1.0 新增的。

### 笔记修改时间

API2 客户端笔记新增/更新接口中，省略可选的 `UpdatedTime` 表示使用服务端时间。
同步版本判断使用 USN；本地缓存实现见[客户端开发指南](https://github.com/gemsnote/gemsnote-desktop/blob/main/docs/DEVELOPMENT.md)。
服务端为同次请求的笔记元数据和正文使用同一个时间，更新响应不再用另一个
“响应生成时间”覆盖实际写入时间。显式传入历史时间的既有客户端合同及旧 `/api`
保持不变；无需新增必填字段或改变路径。`CreatedTime` 仍保留原始创建时间。

### 认证

Web 和新客户端均使用 `POST /api2/auth/login`，推荐 `application/json` 请求体
（`email`、`pwd`），也接受等价表单。该接口在一次响应中返回 token、用户资料和
服务端协议版本，登录流程不需要再请求 `/api2/user/info` 或 `/api2/system/version`：

```json
{
  "Ok": true,
  "Token": "...",
  "User": {"UserId": "...", "Username": "admin", "Email": "...", "Verified": true, "Logo": "..."},
  "Server": {"Name": "gemsnote", "Version": "2.0.0", "AppVersion": "2.0.0", "MinVersion": ""}
}
```

受保护的 API2 请求统一使用 `Authorization: Bearer <token>`，包括 Web 的 JSON、
表单和文件上传，不依赖浏览器 Cookie 或重复登录。token 由 `crypto/rand` 生成
32 字节安全随机数并以 Base64URL 编码，不要求 JWT 格式；退出及密码变更会撤销
相应凭据。不要将 token 写入正文、日志或错误信息。
服务端暂保留 `token` 参数供已有客户端使用，新代码不要将凭据放入 URL。
`POST /api2/auth/session` 仍保留浏览器会话登录动作（`email`、`pwd`、可选 `captcha`），
但它不能代替受保护 API2 所需的 Bearer 认证。Web 实现仍发送
`X-Requested-With: XMLHttpRequest`，该请求头也不能代替身份凭据。

### Web 核心接口

以下写接口使用 `application/json`，成功响应沿用当前数据结构，以便 Web 平滑切换：

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| GET | `/api2/bootstrap` | 当前用户、笔记本、标签及统计信息 |
| POST | `/api2/notes` | 查询笔记；字段 `notebookId`、`key`、`tag`、`sort`、`trash`、`starred`、`page`、`pageSize`、`isAsc` |
| POST | `/api2/document` | 读取笔记及正文；字段 `noteId` |
| POST | `/api2/save` | 新建或保存笔记；字段 `noteId`、`notebookId`、`ownerId`、`title`、`content`、`tags`、`isNew`、`isMarkdown`、`usn` |
| POST | `/api2/star` | 设置星标；字段 `noteId`、`starred` |
| POST | `/api2/restore` | 从回收站恢复；字段 `noteId` |
| GET | `/api2/groups` | 当前用户创建及加入的分组，含成员列表 |
| POST | `/api2/member/group/addGroup` | 创建分组，参数 `title` |
| POST | `/api2/member/group/updateGroupTitle` | 修改分组名，参数 `groupId`、`title` |
| POST | `/api2/member/group/deleteGroup` | 删除分组，参数 `groupId` |
| POST | `/api2/member/group/addUser` | 添加成员，参数 `groupId`、`email`；`email` 字段接受用户名或邮箱，忽略首尾空白及大小写，以用户 ID 去重，不把 24 位十六进制用户名当作 ID |
| POST | `/api2/member/group/deleteUser` | 移除成员，参数 `groupId`、`userId` |
| POST | `/api2/admin/data` | 管理数据查询（JSON） |
| POST | `/api2/attachments` | 附件列表（JSON） |
| POST | `/api2/attachments/delete` | 删除附件（JSON） |

笔记列表的 `page` 从 1 开始；`pageSize` 可指定 1–100，省略或超出范围时使用 100。`isAsc=true` 为升序，默认降序，`sort` 可用 `Title`、`CreatedTime`、`UpdatedTime`；相同排序值按 ID 固定顺序。Web 每次请求 20 条，滚动接近底部时继续请求下一页；切换笔记本、搜索或排序时重置到第一页。共享列表 `/api2/share/listShareNotes` 也接受 `pageSize`、`sortField` 和 `isAsc`。

已有分组的修改操作仅允许分组创建者执行，沿用表单参数。`addUser` 的 `email` 字段实际为“用户名或邮箱”，三端保留该字段名以保持协议一致。重复成员按用户 ID 判断。API2 分组错误返回 `userNotExists`、`userExistsInGroup`、`forbiddenNotMyGroup`、`notMyGroup` 等稳定 `Msg`，由客户端负责本地化；旧路径的消息行为不变。

保存现有笔记时应显式发送 `isMarkdown`。省略该字段时保留现有格式；显式传 `false`
仍表示富文本，可用于恢复富文本历史版本。新建笔记省略该字段时默认富文本。

导入新笔记时，`POST /api2/save` 可传 `createdTime`、`updatedTime`（RFC3339，含时区），
仅在 `isNew:true` 时采用。省略时使用服务端当前时间。同步创建接口
`POST /api2/client/note/add` 对应采用 `CreatedTime`、`UpdatedTime`，保留导入时间的时区对应瞬间和精度；
普通后续编辑仍按既有更新时间逻辑处理。`tags` 以逗号分隔传给 `/api2/save`。

`POST /api2/notebook/deleteNotebook` 和 `POST /api2/client/notebook/delete` 可传 `deleteNotes:true`，
将本人该笔记本下的笔记移入回收站后删除笔记本；默认 `false`，要求笔记本为空。
客户端同步接口仍须提交当前 `usn`。存在子笔记本时须先移动或删除子笔记本，不递归删除。
以上选项仅用于 API2，旧 `/api` 的删除行为不变。

`GET /api2/bootstrap` 保持公开：缺失、失效或冲突的 API2 凭据返回 `User:null`，
携带有效 Bearer token 时返回该 token 对应的用户及数据。初始化接口和受保护接口
使用相同的身份来源，不会用旧浏览器 Cookie 把匿名 API2 请求判为“已登录”。
因此升级前留下的 Cookie 不会让页面在 `/note` 与 `/login` 之间反复跳转。

文件上传 `/api2/avatar`、`/api2/attachments/upload` 使用 `multipart/form-data`，
文件字段为 `file`，不能把文件编码为普通 JSON 请求。文件读取使用
`/api2/file/getImage`、`/api2/file/getAttach` 和 `/api2/attachments/download`。

API2 并非所有接口均接受 JSON。例如 `/api2/user/updatePwd`、
`/api2/notebook/updateNotebookTitle` 和部分共享/管理动作仍使用
`application/x-www-form-urlencoded`。客户端笔记写入 `/api2/note/addNote`、
`/api2/note/updateNote` 及 `/api2/client/*` 动作也复用表单绑定。
完整路由以 `conf/routes` 为准，请求编码可对照 `frontend/src/api.ts` 和对应控制器；
不要仅根据路径前缀推断请求格式或将浏览器动作当成 token 同步接口。

### 笔记本移动

`POST /api2/notebook/moveNotebook` 接受 JSON：
`{"notebookId":"源笔记本ID","parentNotebookId":"目标父笔记本ID"}`。
`parentNotebookId` 为空表示移到根目录。请求携带 Bearer token，返回
`{"Ok":true}` 或失败信息。只修改父级，保留子树及笔记归属；拒绝其他账号、
已删除、自身或子孙目标。旧 `/api` 不变。

### 客户端正文同步合同

以下读取接口使用 token 认证：

| GET 路径 | 正文语义 |
| --- | --- |
| `/api2/note/getSyncNotes` | 增量元数据，不加载正文 |
| `/api2/note/getNote` | 单篇元数据，不加载正文 |
| `/api2/note/getNoteContent` | 通过 `noteId` 读取真实正文，空字符串是有效正文 |
| `/api2/note/getSyncNotesWithContent` | 元数据与真实正文分页快照，`maxEntry` 最大为 50 |

前两项响应中的 `Content:""` 是共享响应模型产生的占位值，**不表示正文为空或已下载**。
客户端不能根据 `Content` 字段存在就覆盖本地正文或跳过正文下载。处理远端版本时，
应在正文成功写入本地后才确认该版本已完整同步；已知正文未缓存时不能仅凭 USN 相同跳过正文；历史损坏缓存可通过重新同步重建。
正文快照返回的空正文则是真实值，不应当作缺失。

正文快照根据 `Accept-Encoding` 协商 gzip 压缩，不依赖全局压缩开关，解压后 JSON
结构不变。该优化只应用于 API2 快照接口，旧 `/api` 响应不变。

### 共享与历史恢复

共享原文只读，只有原作者可以修改；接收者通过复制到自己的笔记本生成独立副本。
副本使用新的笔记和资源 ID，并归复制者所有，修改副本不影响原文。
历史附件保留、完整快照标记与恢复接口见 [HISTORY_RESTORE.md](HISTORY_RESTORE.md)。

### 错误

当前没有统一的 HTTP 状态码与错误包装合同。客户端必须同时检查 HTTP 状态和
端点的 JSON 业务结果：受保护 API2 缺失或失效凭据返回 HTTP 401 和
`{"Ok":false,"Msg":"NOTLOGIN"}`，不会重定向登录页；登录失败、参数或业务错误
仍可能以 HTTP 200 返回 `{"Ok":false,"Msg":"..."}`。部分防护会返回 403/405，
历史动作还可能返回布尔值。不能将 HTTP 200 一律视为成功。

`Msg` 既可能是固定错误码，也可能是本地化文本（如登录密码错误）。仅对已明确约定的
错误码进行逻辑分支，其余作为提示展示，不能假设所有 `Msg` 都是稳定、未翻译的机器码。

### 版本策略

API2 `1.0.0` 已定稿，后续合同变更须升级版本。
新客户端通过 `/api2/system/version` 获取 `{"server":"gemsnote","version":"2.0.0","app_version":"2.0.0","min_version":""}`，
或使用登录响应的 `Server` 字段（注意两者字段大小写不同）。当未来设置 `min_version`
后，低于该版本的客户端需提示升级；空值表示当前没有指定最低客户端版本。
