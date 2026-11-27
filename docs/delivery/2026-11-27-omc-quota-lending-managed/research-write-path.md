---
type: research
slug: omc-quota-lending-managed-write-path
status: review
updated: 2026-11-27
summary: "「一键按推荐写优先级」与「加入托管」要落在的现有地基：写通路、审计快照与撤回、后台自动化、额度读数节奏、CPA 侧写入行为、假 CPA 与验证条件、二期旧设计要点；只陈述事实，不写方案。"
---

# 写优先级与托管的现状事实

## 1. 结论摘要

写优先级现在只有「一次一张」一条通路，没有批量、没有改前快照与撤回，审计只记字段名、不记新旧值。CPA 侧内存即时生效、落盘失败仍回成功、无版本号；OMC 的读回读到的是 CPA 内存值。后台里只有账号自动管理会改 CPA（改启停，不改优先级），形态最贴近。读数默认最慢 30 分钟一更，拆借建议每次请求现算。二期旧设计的快照、乐观锁、熔断、值级审计都没落地。

## 2. 七个问题的结论

| 题 | 一句话结论 | 附录 |
|---|---|---|
| Q1 写通路 | 只有逐张 PATCH（控制台与 MCP 共用）；priority 可写任意安全整数含负数，null 清空；读回只核对 CPA 列表的运行时值；十张就是十次串行请求，无事务 | A |
| Q2 审计快照撤回 | 审计只记字段名；凭证字段写无快照无撤回；配置写有整份备份与整文档恢复；MCP 待审批限单张、10 分钟内人在控制台批准 | B |
| Q3 后台自动化 | 只有账号自动管理会后台改 CPA；有三态总开关（默认关）与持久化退避，无连续失败停机、无供应商粒度；按供应商的设置结构只有预热有 | C |
| Q4 读数节奏 | 读数最慢 30 分钟一更；建议每次现算，页面 60 秒重取；回满那刻与读数过期会让池暂时「暂无建议」；只有 codex、claude、commandcode 能出建议 | D |
| Q5 CPA 侧 | 内存即时生效、落盘失败仍回 200、无版本号与前置条件；亲和已绑定、续接连接、更高档就绪卡会让新值暂时无效 | E |
| Q6 假 CPA | 能写内存并读回；无失败与延迟注入、落盘失败、版本、可推进时钟；本机无 Go（走 docker），二进制要设 TZ，体验环境默认端口已被占 | F |
| Q7 二期旧设计 | L2、L3 未落地；快照、乐观锁、回滚、值级审计、熔断的缺口仍在；总开关默认关有范式；「审计写不进不许写」已成立 | G |

## 3. 给产品的三个要点

1. 写通路没有一层存改前值（审计、配置备份、MCP 预览都没有）；多张卡是多次独立写，后面失败不回滚前面。
2. CPA 回 200 不等于落盘或生效：落盘错误被丢弃，读回读内存，读与写之间别处改了页面发现不了。
3. 读数最慢 30 分钟一更，推荐值随读数与榜成员变（回满会翻转先后）；后台里没有写 priority 的循环、没有供应商粒度的开关。

## 4. 没核实的

- 线上 CPA 版本、策略、亲和开关、调度类插件，线上偏好与名单：没读线上（版本可经 OMC 总览只读核对，需授权）。
- 落盘失败的触发条件、丢更新：只读代码，没运行 CPA。
- 插件宿主代理能否写凭证字段；配置来源凭证的 `can_edit_priority`：缺 CPA 列表的实际字段。
- kimi、xai、devin、meta 的窗口周期；各卡走插件还是内置读数：缺线上凭证列表。
- 附录 B 到 G 里标「并行查证」的条目，我只抽查了关键代码事实。

## 附录 A　Q1 现有写优先级的通路

**一句话结论**：写优先级只有「一次一张卡」这一条通路，控制台抽屉与 MCP 各有一个入口、共用同一个应用函数；没有批量接口，审计只记字段名不记新旧值，控制台入口不做版本比较。路径写法：OMC 仓库的路径照写，CPA 仓库的路径前加 `CPA/`。

### A.1 调用链（看到的）

| 环节 | 事实 | 出处（文件加符号） |
|---|---|---|
| 前端 | 抽屉里的优先级是 antd `InputNumber`（精度 0，范围正负 9007199254740991）；保存只发与基线不同的字段；输入框清空按 0 发，不发 null；`runtime_only` 或 `canEdit` 为假时整张表单禁用；调用 `patchManagementAuthFileFields(name, patch, authIndex)`，成功后用响应里的 `file`、`fields` 重设基线并关抽屉 | `web/src/components/authFiles/AuthFileDetailDrawer.tsx` 的 `handleFinish`、`saveMutation`；`web/src/api/client.ts` 的 `patchManagementAuthFileFields` |
| 路由 | `PATCH /management/auth-files/fields` 挂在 `/api/v1` 下，先过 `requireConsoleOrCapability` | `internal/api/handler.go` 路由表 |
| 鉴权 | 控制台是带过期的签名会话 cookie，只有「有效 / 无效」两态，没有角色字段；非 GET 请求还要求同源，否则 403 | `internal/auth/session.go` 的 `Manager.Valid`；`internal/api/handler.go` 的 `requireAuthentication`、`sameOrigin` |
| 写锁 | 进程内容量为 1 的许可，凭证字段、凭证删除、配置写与备份恢复、OAuth 排除模型与别名、插件及其设置、MCP 的写入（经 `Service.Acquire`）共用；等许可最多 5 秒，等不到回 503 `management write busy`，此时没有写 CPA | `internal/api/management_provider_writes.go` 的 `providerWriteGate`、`providerWriteAcquireTimeout` |
| 审计 | 写前记 attempt，写后记 success 或 failure；事件名 `auth_file.fields_update`，对象类型 `auth_file`，对象 ID 是凭证名；details 只有字段名列表（success 另带 `verified: true`，failure 是错误文本），**不含新旧值**；来源只有掩码后的 IP 与精简的 User-Agent，没有操作人；调用方带的 `X-Request-ID`（128 字以内）写进 `client_request_id`。attempt 写不进就中止；failure 记录的返回值被丢弃（尽力而为） | `internal/api/management_auth_file_fields.go` 的 `patchManagementAuthFileFields`；`internal/api/handler.go` 的 `recordAudit`、`requestSourceSummary`、`clientRequestID` |
| 发给 CPA | `PatchAuthFileFields` 发 `PATCH /credentials/fields`，体里是 `name` 加字段，不带 `auth_index`；与 `PatchAuthFileStatus` 不同，它写前不做 CPA 配置备份（`keepStoredConfig`） | `internal/cpa/management/client_auth_files.go` |
| 调用点 | 全仓只有三处会写凭证字段：控制台处理函数、MCP 的 `UpdateCredentialFields`、客户端函数本身；没有循环或批量调用 | `internal/api/management_auth_file_fields.go`、`internal/api/agent_wiring.go`、`internal/operations/oauth.go` |

### A.2 能写哪些字段，priority 怎么校验

- **白名单 14 项**：`prefix`、`proxy_url`、`headers`、`priority`、`weight`、`disable_cooling`、`websockets`、`using_api`、`note`、`excluded_models`、`expired`、`request_retry`、`request_scoped_errors`、`model_aliases`。下划线与连字符两种写法都认，同一字段写两遍回 400；白名单外回 400 `field "x" is not allowed`（`normalizeManagementAuthFileFields`）。
- **priority**：必须是 JSON 数字且为整数，字符串、小数、布尔回 400；范围是正负 9007199254740991，超出回 400 `must be a safe integer`；**没有业务范围上限，负数合法**（`validateManagementAuthFileField`、`normalizeManagementAuthFileField`）。
- **清空**：`null` 合法，原样转给 CPA；控制台界面清空时发的是 0。对照 `weight`：小于等于 0 归 0，大于 1000000 回 400。
- **读回**：priority、weight、note 用 `GET /credentials` 的列表投影核对（请求值与 `file.Priority` 比，请求 null 按 0 比）；`prefix`、`proxy_url`、`expired`、`excluded_models`、`model_aliases` 等另行下载认证文件核对（`managementAuthFileNeedsSafeReadback`、`readManagementAuthFileSafeFields`、`managementAuthFileFieldMismatch`）。所以 priority 的读回读的是 CPA 列表给出的运行时值，不是认证文件在磁盘上的内容。

### A.3 出错时怎么回、改没改 CPA

| 情形 | 返回 | CPA 改了吗 |
|---|---|---|
| 校验不过（白名单、类型、范围、无字段） | 400，写明字段 | 没有 |
| 拿不到写锁 | 503 `management write busy` | 没有 |
| 审计 attempt 写不进 | 500 `audit log failure; field update aborted` | 没有 |
| 带 `auth_index` 但与名称对不上 | 409 `auth file changed; reload and try again` | 没有 |
| CPA 回 404 或 405（含 CPA 因凭证不存在回的 404，附录 E.2） | 501 `capability_missing`，信息是「CPA 不支持此操作」 | 没有 |
| CPA 回 400 或 422 | 502 `cpa_rejected_request`，带 CPA 原话 | 视 CPA 而定 |
| CPA 其他错误或超时（默认 15 秒） | 502 `cpa_unavailable` | 不确定（推断：超时时 CPA 可能已处理） |
| 写后读回不一致或读不到 | 502 `field update could not be verified`，不一致时带 `CPA did not persist priority`；审计记 failure | CPA 已受理，可能已改 |
| 成功后审计 success 写不进 | 500 `audit log failure after field update` | 已改且已核对 |

出处：`internal/api/management_auth_file_fields.go` 的 `patchManagementAuthFileFields`、`applyManagementAuthFileFields`；`internal/api/management_cpa_facade.go` 的 `writeCPAFacadeError`；默认超时 `docs/operations.md` 的 `OMCPA_REQUEST_TIMEOUT`。

### A.4 写一张与写十张

- 接口体里只有一个 `name`；MCP 工具 `oauth_set_credential_fields` 的输入也只有一个 `Name` 与 `AuthIndex`。十张就是十次独立请求。
- 服务端靠写锁一次放行一个。每张卡的调用序列：审计 attempt、列表读一次（带 `auth_index` 时做身份核对）、PATCH、列表读一次（读回）、审计 success，即 3 次 CPA 调用、2 次审计写。
- 每次 CPA 调用的超时默认 15 秒；写锁等待 5 秒，等不到就回 503（可重试，什么都没写）。
- 没有事务：前面几张已写入，后面一张失败不回滚前面的；一次失败有没有改到 CPA 看 A.3 的失败位置。没有批次标识，审计按卡各记一条。

### A.5 为什么插件虚拟凭证不能改，`can_edit_priority` 从哪来

- `can_edit_priority` 在 `lendingCardInputs` 里算：该卡能按 `auth_index` 匹配到 CPA 的凭证，类型不是 `openai-compatibility`，`runtime_only` 为假，名称非空且在全部凭证里唯一（CPA 按名称寻址）。四条缺一条即为假（`internal/api/quota_lending.go`）。
- `runtime_only` 是 CPA 凭证列表里的字段，OMC 只透传（`internal/cpa/management/client_auth_files.go` 的 `AuthFile.RuntimeOnly`）。CPA 侧对插件虚拟凭证回 409，本次读 CPA 源码已核实（附录 E.2）。
- 前端另有一层：`runtime_only` 凭证抽屉整表禁用，能否编辑取决于 `canEditFile`（`web/src/pages/oauthManagement/oauthWorkspaceLogic.ts`）。

### A.6 「CPA 写盘失败也回成功」的 OMC 侧细节

- 出处：PRD 风险节「CPA 写盘失败也会回成功」，原话是「写优先级时内存里立刻生效，落盘失败返回值被丢弃」（`docs/delivery/2026-11-25-omc-quota-lending-revamp/prd.md` 第 8 节）；T6 调研同样写「看到的」（`research-priority.md` 附录 B 的 f 项）。CPA 侧已在附录 E.2、E.6 重新读源码核实：属实。
- OMC 侧：priority 的读回只读列表投影（A.2），不读磁盘文件；CPA 的列表项由内存里的凭证管理器组装，`priority` 取运行时属性（`CPA/internal/api/handlers/management/auth_files.go` 的列表组装，我读过）。所以 CPA 只改内存、落盘失败时，读回仍然一致，页面照报成功（由这两点推出，未复现）。

### A.7 另外两条可能写到 priority 的路径（只确认存在）

- **供应商条目**（API key 类、兼容条目）自己的 `priority` 走供应商配置写：`internal/api/management_providers.go` 的 `Priority`，MCP 工具 `providers_update`（`internal/operations/provider_mutations.go`）。它是整份供应商列表的写入，与凭证字段写不是同一接口。
- **插件宿主的原生路由代理**：对 `/v8/management/` 前缀下任何非 GET 请求，按「原生写」处理（取同一把写锁，成功后触发写后回调），再原样转给 CPA；审计只记事件 `plugin.route_call`、对象是固定前缀、details 只有方法与状态码，不记路径后段与请求体。出处：`internal/api/management_plugin_host.go` 的 `servePluginRoute`、`serveAuditedPluginCall`；`internal/cpa/management/client_plugin_host.go` 的 `IsPluginHostNativeWrite`。它能不能被用来写 `/credentials/fields`、有没有字段白名单，本次没有核实。

**没核实（Q1）**：CPA 回的状态码与错误体的逐项形态（只读了 OMC 侧的映射）；请求体超过 256 KiB 时的状态码；`oauthWorkspaceLogic.ts` 里 `canEditFile` 的完整条件；供应商条目写通路的校验；插件宿主代理对凭证字段写的实际可达性。

## 附录 B　Q2 审计、快照与撤回

**一句话结论**：审计只追加、不记新旧值；凭证字段写没有快照、没有撤回；配置文件写有整份备份与整文档恢复；MCP 的「待审批」是单目标、单版本、10 分钟内由人在控制台批准，且预览里的 before/after 不进审计。

### B.1 审计怎么记

- **表与写入**：`audit_events`（`migrations/004_sensitive_data_cleanup.sql`）有 `occurred_at_ms`、`action`、`target_type`、`target_id`、`result`、`request_id`、`source_summary`、`details_json`；只由 `internal/repository/audit.go` 的 `insertAuditEvent` 写入。全仓库没有对它的 UPDATE 或 DELETE，库里也没有防改删触发器（价格版本表有），所以「只追加」靠代码约定（检索结果；并行查证另读了生命周期设置，标永久保留）。
- **脱敏**：文本经 `security.RedactText`，details 经 `security.RedactJSON`；来源只存打码后的 IP 与精简的 User-Agent；没有操作者列。
- **出站箱**：`audit_push_events`（`migrations/061_audit_push_events.sql`）与审计同事务写，目前只有仓库自有密钥流程用。
- **凭证字段写（控制台）**：事件 `auth_file.fields_update`，先记 attempt，记不进就中止；details 只有字段名列表与 `verified` 或 `error`，**没有 priority 数值**；写成功后记 success 若失败，仍回 500，此时 CPA 已改（`internal/api/management_auth_file_fields.go`，见附录 A.1、A.3）。
- **MCP 的写**：审计事件名是 `capability.<能力名>`，details 只有 `principal_id`、`adapter`（决定时另记 `operation_principal_id`、`operation_adapter`），请求参数与结果永远不记（`internal/capability/executor.go` 的 `auditDetails`）。
- **没有 `before` 或 `after` 型审计键**；`before/after` 只出现在 MCP 预览 `Preview.Changes` 里（`config_set`、OAuth 别名与排除、`providers_update`），存在操作记录中，不进 `audit_events`；凭证字段的预览只有新值，没有旧值。

### B.2 逐项：有没有写前快照、能不能撤回、新旧值进不进审计

| 功能 | 改前快照 | 撤回 | 新旧值入审计 | 出处 |
|---|---|---|---|---|
| 凭证字段（priority、weight 等） | 无 | 无 | 无 | `internal/cpa/management/client_auth_files.go` 的 `PatchAuthFileFields` 不走备份 |
| 配置写入（含供应商、客户端密钥、OAuth 别名与排除、插件设置、凭证启停） | 有：写前整份配置加密存入 `cpa_config_backups`，存不下就拒写；默认保留 20 份（可设 5 到 100） | 有：控制台整文档恢复（只限 v8 副本；agent 不能用） | 无，只记路径与 revision | `internal/cpa/management/config_backup.go` 的 `keepStoredConfig`；`internal/api/management_config_backups.go` 的 `restoreConfigBackup`；`internal/repository/config_backups.go` 的 `CONFIG_BACKUP_RETENTION_DEFAULT` |
| 模型组 | 无 | 仅「恢复默认」补回被删的预设空组 | 部分：新顺序入审计，没有旧值 | `internal/repository/model_groups.go` 的 `RestoreDefaultModelGroups` |
| 价格 | 有：触发器追加不可改的版本行 | 无 | 价格在版本行里，审计里没有 | `migrations/019_request_price_snapshots.sql` |
| 仓库自有密钥 | 无 | 停用与重启可逆；本地事务失败时回写旧密钥列表 | 审计带仓库、agent、设备 | `internal/operations/repo_keys.go` 的 `restoreRepoKeyGateway` |

### B.3 MCP 的「待审批」是什么、做了什么

- **机制**：`internal/capability/executor.go` 的 `Invoke` 对风险为 `high` 的写能力先 `Prepare`，得到 `Preview{Target, Revision, Changes}`，存成状态 `pending` 的 `Operation`（加密存入 `agent_documents`），返回 `operation_id`；低风险写（如 `quota_auto_refresh_set`）直接执行，不走待审批。一个目标一个 revision；`oauth_set_credential_fields` 一次一张，没有批量写能力。
- **批准发生在哪**：只在控制台：`POST /api/v1/agent/operations/{id}/decision`（`internal/api/agent_http.go` 的 `decideAgentOperation`，要求同源 `Origin`，不带 `Authorization`），页面 `web/src/pages/agent/AuthorizePage.tsx`；MCP 一侧只能用 `omc_operation_status` 查状态（`wait_seconds` 0 到 30）。
- **批准之后**：`Decide` 认领后先记审计 attempt，再用预览时的 revision 跑同一个能力，再记结果。待批窗口 10 分钟（`pendingLifetime`；回答类问题 24 小时），过期读出为 `expired` 不执行，记录留 7 天。
- **revision 守卫**：执行前 `CheckCredential` 重读凭证，比对 revision，不符回 `resource_conflict`。凭证的 revision 是整条 `management.AuthFile`（含 `success`、`recent_requests`、`quota` 等会随流量变的字段）的指纹，所以（推断，未复现）窗口内只要有流量，revision 就可能变。
- **`uncertain` 的来路**：写失败、超时、取消，输出校验失败，审计写失败，记录停在 `executing` 且没有进程持有。
- 只回答它是什么、做了什么，不评价它能不能当作「确认之后再写」的做法。

### B.4 缺口表

| 项 | 有 / 没有 / 部分 | 说明与出处 |
|---|---|---|
| 批量写入 | **没有**（凭证字段） | priority 一次一张，逐张过全局写锁（`internal/api/management_provider_writes.go` 的 `providerWriteGate`，5 秒拿不到就 503）；有批量的是删凭证（最多 100 个，部分失败回 207，`internal/api/management_auth_file_delete.go`）和刷新额度 |
| 改前快照 | **部分** | 配置、价格有；凭证字段无（B.2） |
| 撤回 | **部分** | 配置整文档、密钥停用与重启有；凭证字段无（B.2） |
| 新旧值审计 | **没有** | 审计不记值；MCP 预览里的 before/after 只在操作记录里，7 天后清除（B.1、B.3） |
| 批量的原子性 | **部分** | 配置：多路径合并成一次 PATCH，全有或全无，跨请求回 `ErrConfigPartiallyApplied`，带 `If-Match`（`internal/cpa/management/client_config.go` 的 `ApplyConfigChanges`）；模型组单事务；凭证字段无跨卡事务 |

**复核**：审计表的建表迁移与写入入口、全仓无 UPDATE 与 DELETE 检索、备份默认 20 份与范围、待审批 10 分钟与 7 天、批准路由、MCP 审计 details、配置写带 `If-Match` 与部分应用错误、批量删除上限 100，我对照代码核过；其余来自并行查证，没有逐项复核。

**没核实（Q2）**：只读源码，没有跑接口与测试；revision 易变这一条是推断；`plugin.*`、`feishu.*` 审计 details 没有逐一读；价格版本触发器与模型组、仓库密钥的撤回行为只有并行查证的转述。

## 附录 C　Q3 后台自动化

**一句话结论**：四个对象里只有 `internal/automation`（账号自动管理）会在后台改 CPA，改的是启用与停用（`disabled`），不是 priority；没有任何后台循环写过 priority 或 weight，也没有「上次写入值」的记录。形态最贴近「按开关、OMC 自己定时去改凭证」的是 `internal/automation`；「按供应商默认、按凭证继承或覆盖」的设置结构只有预热有。

### C.1 各自做什么、怎么调度

| 对象 | 做什么 | 调度（间隔、锁、启停） |
|---|---|---|
| `internal/automation` 账号自动管理 | claude、codex 凭证的 7 天额度耗尽就自动停用，重置时刻到了自动启用（`Decide`、`Service.RunOnce`） | `Manager.Run` 启动即跑一遍，之后每 `OMCPA_ACCOUNT_AUTOMATION_INTERVAL`（默认 1 分钟）一遍；`RunOnce` 持 `runMu`、按账号串行，每账号每遍至多一次写，没有每遍总写数上限；演示模式或环境变量显式 false 时不创建；以裸 `go func` 启动，关机不等它 |
| `internal/warmup` 加 `internal/api/warmup.go` | codex、claude 的窗口空闲时发一个极小请求「激活」窗口，不改 CPA 字段 | 每分钟一个 tick，每遍最多处理 16 张；启动时先把 `executing` 的状态记成 `uncertain` |
| `internal/api/quota_auto_refresh.go` 与 `internal/quota/scheduler.go` | 只读：按偏好间隔或自适应分级重读额度。`internal/operations/quota_auto_refresh.go` 只是 MCP 读写这份偏好的入口 | 每分钟一个 tick（`QUOTA_AUTO_REFRESH_TICK`），每遍最多 16 张（`QUOTA_AUTO_REFRESH_ROUND_LIMIT`）、并发 4（`QUOTA_AUTO_REFRESH_CONCURRENCY`）；`adaptive` 模式才分级 |
| `internal/operations/account_automation.go` | 只读摘要，给 MCP 用 | 无循环 |

单副本只是约定（`AGENTS.md`、`internal/feishu/doc.go`），代码里没有进程间锁；写锁都在进程内。启停入口在 `internal/app/app.go` 的 `App.Run`。

### C.2 设置存在哪、默认值、总开关

| 对象 | 存放 | 默认与开关 |
|---|---|---|
| 账号自动管理 | 表 `account_automation_settings`（单行网页开关 `web_enabled`）；名单表 `account_automation_accounts` 按 `auth_index`（`is_adopted`、`is_enabled`、计划与重试字段、`intent_version`） | 网页开关默认 0（关）；环境变量 `OMCPA_ACCOUNT_AUTOMATION_ENABLED` 三态：未设听网页，false 网页改不了，true 强开。**没有按供应商的设置，只有按凭证「接管」** |
| 预热 | 表 `credential_warmup_policies`（`scope` 为 provider 或 credential）等三张表（`migrations/046_credential_warmup.sql`） | 默认 off；这是现有唯一「按供应商给默认、按凭证继承或覆盖」的结构，写入要 `revision` 与 `confirmed` |
| 额度自动刷新 | 偏好 `omc_quota_auto_refresh`（`interval_minutes`、`refresh_on_reset`），全局 | 后端默认 30 分钟、可设 5 到 1440、重置时刷新默认开；**前端 `DEFAULT_QUOTA_AUTO_REFRESH` 是 360 分钟**，没存过偏好时设置页显示 6 小时、循环实际按 30 分钟跑 |

出处：`internal/quota/auto_refresh.go`、`web/src/types/quotaAutoRefresh.ts`、`migrations/043_account_automation.sql`、`docs/operations.md`。

### C.3 出错怎么退避或停（有没有熔断先例）

- 自动管理：失败写进库（`last_error`、`attempt_count` 加 1、`next_attempt_at_ms`），退避从 5 分钟起每次翻倍、封顶 6 小时（`NextBackoff`，`DefaultPolicyConfig`）；**没有最大次数，没有连续失败停机**。写 CPA 成功但本地记账失败只记日志，下一遍按网关实际状态重判。
- 其它先例：预热限流退避 1、5、15 分钟（`internal/api/warmup.go`），协议被拒用 `ProtocolPause` 暂停该模型（最接近熔断）；额度读 429 经 `quota.Backoff` 暂停凭证或供应商（内存，5 分钟到 6 小时）。
- 人在别处改了的处理：凭证被人重新启用就清掉计划、不推断意图（`ReasonExternallyReEnabled`）。**priority 没有这种机制**，因为没有「上次写入值」可比。

### C.4 通知与控制台显示

- 飞书（`internal/feishu`）每分钟评估最新额度报告，只出凭证失效、通道不可用、监控中断、额度低或耗尽、每日与预测摘要和重新授权卡片；同问题只提醒一次，免打扰 23:00 到 08:00。**自动管理、预热、额度刷新都没接飞书**（`internal/feishu` 里检索不到 automation、warmup），启停与失败只进审计表。
- 控制台：OAuth 页的「账号自动管理」抽屉（`web/src/components/automation/AccountAutomationDrawer.tsx`，接口 `GET /account-automation`）显示开关来源、状态与原因、下次重试、失败次数、`last_error`；预热在 `web/src/components/authFiles/CredentialWarmup.tsx`；额度刷新在 `web/src/pages/OmcSettingsPage.tsx`，只有间隔与重置两项，没有「循环正在跑」的状态。界面用词是「接管 / 未接管」。

### C.5 后台改 CPA 走哪条通路（以自动管理为例）

- 路径：`Service.SetDisabled` → `operations.SetCredentialStatus` → `PatchAuthFileStatus` → CPA `PATCH /credentials/status`，体里只有 `name`、`auth_index`、`disabled`；不经 fields 接口，不碰 priority。
- 写前：取全局写锁（单许可，等 5 秒，超时 `write_busy`，与控制台写共用，撞上就计一次失败并退避）；备份 CPA 配置原文（`keepStoredConfig`，原因 `credential_status`，备份不成就拒写；备份的是整份配置文件，不是某张凭证的字段旧值，推断：认证文件型凭证的字段不在其中）；账号锁加 `intent_version` 乐观锁加身份预检（`admitAutomaticWrite`）。
- 写后：不回读；审计尽力而为（`recordAuditWithoutRequest`，事件 `account_automation.disable`、`enable`、`failure`，无新旧值，写不进只记日志）；名单移除时计划快照与审计同事务，写不进就不移除。
- 对照控制台的字段写：写前审计 attempt 写不进就中止、写后读回核对、审计只记字段名、`PatchAuthFileFields` 内没有备份；MCP 路径带 `revision`（含 priority 的 `AuthFile` 指纹）做预览、批准、再写，控制台路径没有这一步。
- 没有批量接口：自动管理逐张串行，每张一次 PATCH，客户端超时默认 15 秒。

### C.6 现有地基里最贴近的是哪个，缺什么（只列事实）

- **最贴近：`internal/automation`**。同形态：后台定时、真改 CPA、三态总开关默认关、逐凭证名单、`intent_version` 防人机互盖、计划与退避落库；另有预热的「按供应商默认、按凭证继承」设置和启动恢复、有界重试。
- **现有地基里没有的**：①循环写 priority，也没有「上次写入值」；②自动管理没有供应商粒度；③拆借建议只在 API 请求时现算（`internal/api/quota_lending.go`），没有后台调用方；④失败没有次数上限或停机；⑤字段写没有旧值快照、审计没有新旧值、没有撤回；⑥自动管理没有飞书通知；⑦没有批量、没有每遍写数上限；⑧写锁只有一个许可；⑨自动管理关机时不等待。

### C.7 文档对照

对得上：`docs/architecture.md` 的自动管理与预热两节、`docs/operations.md` 的默认值、`docs/cpamc-parity.md` 的 priority 安全整数与 weight 不超过 1000000。对不上：`docs/architecture.md` 第 10 节的循环表没列预热、重新授权（1 秒）、审计推送（10 秒）；`docs/cpamc-parity.md` 的 Scheduler Semantics 讲的是 CPA 选号规则，不是 OMC 的后台调度；前端额度刷新默认 360 与后端 30 不一致。

**复核**：自动管理间隔默认 1 分钟、退避 5 分钟到 6 小时、表迁移、额度刷新默认 30 与前端 360、预热与额度刷新的每遍 16、并发 4、预热退避 1、5、15 分钟，我对照代码逐项核过；其余条目来自并行的只读查证，没有逐项复核。

**没核实（Q3）**：线上是否存过额度刷新偏好、自动管理开关与名单（不读线上）；CPA 对 `PATCH /credentials/status` 的并发与落盘（见附录 E）；配置备份是否包含认证文件内容；MCP 写 `quota_auto_refresh_set` 是否需人批（见附录 B）。

## 附录 D　Q4 额度读数的节奏与缺口

**一句话结论**：额度读数默认最慢每 30 分钟更新一次（间隔模式；自适应模式闲置档 2 小时；可设到 24 小时或关闭）；拆借建议不缓存，每次请求用「实时读 CPA 凭证列表（含现在的 priority）加库里最近读数」现算，页面每 60 秒重取；按现有代码只有 codex、claude、commandcode（读到套餐编号时）能出建议。

### D.1 自动刷新的节奏

| 项 | 事实 | 出处 |
|---|---|---|
| 间隔模式（默认，`OMCPA_QUOTA_SCHEDULER_MODE=interval`） | 每分钟一拍，读偏好 `omc_quota_auto_refresh`；到点的凭证是「最近读数已满 `interval_minutes`」或「窗口回满时刻加 1 分钟宽限」；每遍至多 16 张、并发 4；429 退避中的凭证跳过 | `internal/api/quota_auto_refresh.go` 的 `RunQuotaAutoRefresh`；`internal/quota/auto_refresh.go` 的 `AUTO_REFRESH_RESET_GRACE` |
| 默认值与范围 | `interval_minutes` 默认 30，可设 5 到 1440，0 为关；`refresh_on_reset` 默认开 | `internal/quota/auto_refresh.go` |
| 回满触发的重试 | 回满读失败（读数不落库）后，每 10 分钟重试一次，只在回满后 1 小时内（`AUTO_REFRESH_RESET_RETRY_BACKOFF`、`AUTO_REFRESH_RESET_RETRY_WINDOW`）；读成功但库里读数时刻已晚于「回满加宽限」时，`AutoRefreshTrigger` 不再按回满触发，转由间隔触发（看到的）。`meta` 不参与自动刷新（`IsAutoRefreshProvider`）。上游仍给旧回满时刻时会走到这条（推断，没有真实 CPA 验证） | `internal/quota/auto_refresh.go` |
| 自适应模式（非默认） | 观察 5 分钟（近 15 分钟有请求且窗口用量不低于 80%）、活跃 15 分钟、常规 30 分钟、闲置 2 小时；不读上面那份偏好 | `internal/quota/scheduler.go`；`docs/operations.md` 的 `OMCPA_QUOTA_*_INTERVAL` |
| 预测 | 请求时现算，没有预测表，也不随刷新顺带刷新 | `internal/operations/quota_prediction.go`（并行查证读到，未复核） |
| OMC 自有 Ollama 账号 | 采集默认 15 分钟；不在 CPA 名册里，不进拆借 | `docs/operations.md` 的 `OMCPA_OLLAMA_COLLECTOR_INTERVAL` |

### D.2 各来源读数的时刻与新鲜度

| 来源 | 谁读、何时读 | 时刻字段 | 失败时 |
|---|---|---|---|
| 内置读数（codex、claude、antigravity、kimi、xai、meta、devin、commandcode、opencode 共 9 家） | `RefreshCredentialQuota` 经 CPA 的 `api-call` 读上游；观测时刻就是读取时刻；Codex 缺 `reset_at` 时按「现在加剩余秒数」推算，窗口的 `reset_accuracy` 记为 `derived` | 快照 `observed_at_ms`；窗口 `reset_at_ms`、`reset_accuracy` | 不落库，只在 `quota_refresh_attempts` 记最近一次结果 |
| 通用插件（如 ollama 插件凭证） | 走插件读数；插件回「过期」则窗口 `Stale` 为真 | 同上 | 同上 |
| 被动观测（仅 codex、claude） | 响应头里的用量比库里快照新就覆盖用量与回满时刻 | 同上 | 无 |

出处：`internal/quota/service.go` 的 `RefreshCredentialQuota`、`internal/quota/plugin.go` 的 `builtInQuotaProviders`（commandcode 与 opencode 的直读较晚才进这份清单；类型串为 `openai-compatible-*` 的仍走插件）。

### D.3 拆借建议：随读数现算还是缓存

- **每次请求现算，不缓存、不落库**：`internal/api/management_quota.go` 的 `buildQuotaOverview`、`getCredentialQuotaDetail` 调 `quota.ProjectLendingAdvice`，响应 `no-store`；读库失败时 `lending` 为 null。三处读同一份判断（拆借页、OAuth 页入口、凭证详情）。
- **输入**：每次请求实时读 CPA `GET /credentials`（含现在的 `priority`）、库里最近快照与刷新结果、关联冷却、被动观测。
- **页面节奏**：拆借页每 60 秒重取（`web/src/pages/quota/QuotaLendingPage.tsx` 的 `refetchInterval`）。所以「现在是几」在 60 秒内跟 CPA 一致，读数却取自库，最慢 30 分钟一更。
- **每卡输出**：`priority`、`priority_known`、`priority_is_default`、`can_edit_priority`、`suggested_priority`、`needs_change`、`primary_reason`、`reason_codes`；池级 `state`、`valid_until_ms`（`internal/api/quota_lending.go`）。
- **「不动」原因枚举**：`needs_reauth`、`cooldown_active`、`reading_failed`（含 429）、`window_exhausted`、`reading_stale`、`reset_time_unknown`、`remaining_unknown`、`no_long_window`、`remaining_below_ten`、`window_type_mismatch`（`internal/quota/lending.go`）。

### D.4 T6 已知的两件事

- **读数过期的卡不动**：`analyzeLendingCard` 把「没有读数时刻、距今超过新鲜窗口、窗口自带 `Stale`、回满时刻不晚于当前时刻」任一条都记为 `reading_stale`，该卡出榜。新鲜窗口是窗口周期的四分之一，夹在 2 小时到 24 小时之间，周窗口与月窗口都取 24 小时（`internal/quota/prediction.go` 的 `predictionFreshWindow`）。
- **回满那一刻的短暂「暂无建议」**：`buildLendingPool` 要榜内至少 2 张卡才是 `advised`，否则整池 `no_advice`、全卡 hold。回满时刻一过，回满的那张卡先出榜；下一次读到新窗口前，池里只剩一张。间隙长度（推断）：回满加 1 分钟宽限后的下一拍去读，约 1 到 2 分钟加读取耗时；若上游仍给旧回满时刻，刷新也去不掉过期状态（`docs/delivery/2026-11-25-omc-quota-lending-revamp/acceptance/review-backend-r2.md` 记过，未连真实 CPA 验证）。
- 与 PRD 第 8 节、`contract.md` 的描述无出入（并行查证读过，我只复核了代码一侧）。

### D.5 各 provider 现在能不能成池、能不能设优先级

成池的键是「provider 加套餐类型」，套餐类型读不到或为 unknown 就不成池（`internal/quota/lending.go` 的 `LendingReasonPlanTypeUnknown`）。

| provider | 套餐类型从哪来 | 有 24 小时及以上的标准窗口 | 能成池 | 备注 |
|---|---|---|---|---|
| codex | 用量载荷 | 周 | 能 | |
| claude | profile | `seven_day` 等 | 能 | |
| commandcode | 订阅的套餐编号，读不到为 unknown | 周、月 | 读到套餐编号时能 | |
| opencode 兼容条目 | 无 | 周、月 | 不能（`plan_type_unknown`） | `priority_known` 与 `can_edit_priority` 都为假 |
| ollama 插件凭证 | 固定 unknown | 无（按组） | 不能 | |
| antigravity | ultra、pro、free 等 | 无（按组） | 能成池，但每张卡 `no_long_window` | |
| kimi、xai、devin、meta | 固定值 | 标准，周期没核 | 没核实 | |

对照 `research-priority.md` 附录 C：①写入侧的结论（文件凭证与插件认证文件能设、兼容条目的 priority 只在条目级、插件虚拟凭证不能直接改）与 OMC 现在的 `can_edit_priority` 方向一致（见附录 A.5）；②**变了的一处**：T6-S2 时拆借数据里没有现在的优先级，现在每卡都带（`priority`、`priority_known`）；③OMC 代码里检索不到 `plugin_virtual`，所以 `can_edit_priority` 没有专门排除插件虚拟凭证；若 CPA 的凭证列表不把它标成 `runtime_only`，页面会显示可设而写入被 CPA 回 409（推断，见附录 E）。

**复核**：新鲜窗口与过期判断、成池门槛（榜内至少 2 张）、1 分钟宽限与 10 分钟重试、自适应四档、Ollama 15 分钟、页面 60 秒重取、内置读数 9 家的清单、`plan_type_unknown`、OMC 无 `plugin_virtual` 引用，我对照代码核过；其余来自并行查证，没有逐项复核。

**没核实（Q4）**：线上的偏好值与调度模式；线上各卡走插件还是内置读数；旧周期回读的实际概率；kimi、xai、devin、meta 的窗口周期；CPA 列表条目是否带 `plugin_virtual`；预测不随刷新刷新这一条。

## 附录 E　Q5 CPA 侧写入的行为与限制

**一句话结论**：CPA 写 priority 是一次一张、不带前置条件的 PATCH，成功只回 `{"status":"ok"}`（不带新值）；内存里立刻生效；落盘失败仍回成功；没有版本号与乐观锁。

### E.1 读的是哪个版本

- 本机 `E:/works/CLIProxyAPI`，只读。`git branch --show-current` 为 `codex/v8-dokploy-update`；`git log -1` 为 `c3ce22a28ffe810d7257b9d6b238651f8f9d0750`（2026-09-30，标题 Revert 开头）；`git describe --tags --always` 为 `v8.0.4-32-gc3ce22a2`。与 `research-priority.md` 附录 A 读的是同一份。以下称「HEAD」。
- 对照版本 `v7.3.5` 与 `v8.0.74`：来自并行查证用 `git show`、`git grep` 读的结论（写字段这一段 HEAD 与 v7.3.5 实质相同，v8.0.74 重写过）；我只亲自复核了 HEAD，没有复核两个 tag。
- 没有打开 `auths/` 目录，没有读含密钥的配置；没有运行 CPA 与它的测试。路径相对 `CPA/`。

### E.2 写入的行为（HEAD，我读过源码）

| 项 | 事实 | 出处 |
|---|---|---|
| 入口 | OMC 发的是 v8 树的 `PATCH /credentials/fields`；处理函数只认一个 `name`（先按认证 ID，再按 `FileName` 找，找不到回 404）；没有批量 | `CPA/internal/api/handlers/management/auth_files_fields.go` 的 `PatchAuthFileFields` |
| 字段校验 | 没有字段白名单（`setAuthFileMetadataValue`）；`weight` 必须是 JSON 整数；`priority` 无专门校验，能转成整数才写进运行属性，否则删属性（按 0）；负数合法；0 也是删属性（`syncAuthFilePriorityAttribute`，前一份调研读到，本次未再读）；非法值照样回 200 | 同上；`research-priority.md` 附录 B |
| 插件虚拟凭证 | 回 409（`errPluginVirtualAuth`） | 同上 |
| 写序 | 取副本、改副本，调 `Manager.Update`：在 `m.mu` 下把内存里的凭证换成新的，随即 `scheduler.upsertAuth`，最后 `_ = m.persist(ctx, auth)`，**落盘的返回值被丢弃** | `CPA/sdk/cliproxy/auth/conductor_lifecycle.go` 的 `updateInternal` |
| 不落盘的情形 | `persist` 在这些情形直接返回 nil：没有存储、配置文件来源的凭证（`IsConfigAPIKeyAuth`）、`runtime_only` 属性为真、插件虚拟凭证、没有元数据 | 同上的 `persist` |
| 回应 | 成功只回 `{"status":"ok"}`；`Update` 返回错误才回 500；`postAuthPersistHook` 失败回 500 | `PatchAuthFileFields` |
| 并发、重复写 | 处理函数不持锁；`updateModeReplace` 不比对基线，只拒「注册代次更旧」；同时改同一张卡的不同字段，后到的副本会盖掉先到的（推断，未复现）。v8.0.74 改走 `Manager.Modify`（逐凭证互斥、先落盘再发布、失败只记 WARN），此条来自并行查证 | `CPA/sdk/cliproxy/auth/conductor_lifecycle.go` 的 `updateInternal` |
| 版本号、乐观锁 | 请求体里没有前置条件字段，响应不带版本；管理列表的每项带 `updated_at` 与 `modtime`（凭证的更新时间，文件型另有文件修改时间），可作线索（推断） | `CPA/internal/api/handlers/management/auth_files.go` 的列表组装 |
| 版本响应头 | 每个管理响应带 `X-CPA-VERSION`、`X-CPA-COMMIT`；**OMC 在读**：`safeVersionHeader` 读 `X-CPA-Version`，用于总览，所以线上版本可经 OMC 只读核对（本次没做） | `CPA/internal/api/handlers/management/handler.go` 的 `Middleware`；`internal/api/management_overview.go` 的 `safeVersionHeader` |

### E.3 写了以后何时生效

HEAD 在请求返回之前，内存里的凭证已换新，选号调度器的索引随 `scheduler.upsertAuth` 重建，下一次选号就用新档，不重启、不等文件监听（调度器里 priority 变了就重建索引的细节来自并行查证）。写文件后文件监听器会再重读并 `Update` 一次（不回写）。落盘失败则没有文件事件，新值只在内存，下次由文件驱动的重载或重启后会回到旧值（推断，未复现）。

### E.4 与 `routing.strategy`、会话亲和的关系

对照 `research-priority.md` 附录 B：**结论一致**。数大先选、只有最高就绪档有流量，三种内置策略都在该档内选；多个 provider 登记同一模型时比各自最高就绪档；亲和默认关、TTL 1 小时，已绑定且仍就绪的凭证盖过优先级；`session-affinity-rebind-on` 只有 v8.0.74 有。**有一处差别**：旧文写「没有会话标识的请求不走绑定」偏窄，实际开亲和后，没有显式会话头的请求仍会取得标识并绑定：先用元数据里派生的标识，再用首条系统、用户、助手消息的截断哈希（`CPA/sdk/cliproxy/auth/selector.go` 的 `extractSessionIDs`、`extractMessageHashIDs`，我读过）。

### E.5 写了没效果或不持久的情形

| 情形 | 依据 |
|---|---|
| 凭证不就绪，或没登记请求的模型 | `isAuthBlockedForModel`（并行查证） |
| 同模型有更高档的就绪凭证，含别的 provider 里的 | `highestReadyPriorityLocked`、`pickMixedWithStrategy`（并行查证；前一份调研也读过） |
| 亲和已绑定且绑定的凭证仍就绪 | `SessionAffinitySelector.Pick` |
| 固定凭证的续接：Responses websocket 连接内、xAI 视频任务 | `WithPinnedAuthID`（并行查证） |
| 插件调度钩子先于原生选号 | `pluginScheduler`（并行查证） |
| 配置文件来源的凭证、`runtime_only` 凭证：HEAD 不拦，只改内存、不落盘，重载后（推断）回到配置里的值 | `persist` 的早退条件（我读过） |
| 插件虚拟凭证 | 回 409（我读过） |
| 落盘失败 | 重启或重载后回旧值（推断） |

### E.6 「写盘失败也回成功」的 CPA 侧细节

`updateInternal` 用 `_ = m.persist(ctx, auth)` 丢弃错误，所以落盘各失败分支（建目录、开文件、写、关）都是 200；v8.0.74 加了 WARN 日志，仍回 200（并行查证）。另有两处静默成功：文件存储的 `Save` 对「已禁用且文件已不在」不写、返回成功；`persist` 对注册代次更旧的写直接返回 nil（并行查证，我只读了 `persist` 一侧）。既有出处：`docs/delivery/2026-11-25-omc-quota-lending-revamp/prd.md` 第 8 节。触发条件没有复现。

**没核实（Q5）**：线上 CPA 的版本、策略、亲和开关、有无调度类插件、是否 Home 模式（`CPA/sdk/cliproxy/auth/conductor_home.go` 没读）；`v7.3.5`、`v8.0.74` 的写入行为只有并行查证的转述；丢更新与落盘失败均读代码所得，没有运行；`syncAuthFilePriorityAttribute` 本次未再读；配置文件来源凭证在 OMC 的 `can_edit_priority` 里是否为真（取决于 CPA 列表是否把它标 `runtime_only`）。

## 附录 F　Q6 假 CPA 与验证条件

**一句话结论**：假 CPA 已能接 `PATCH /credentials/fields` 并让读回一致，但没有失败注入、延迟、版本号、落盘失败、虚拟凭证 409，也不做调度；验批量写、快照与撤回、托管循环、失败停机、手动改后暂停，现成的只有「写进内存再读回」这一块。本机没有 `go`，要走 docker；二进制要设 `TZ`；体验环境默认端口当前已被占用。

### F.1 假 CPA 现在支持的管理接口（看到的）

出处都在 `scripts/fake-cpa.mjs`；场景数据在 `scripts/acceptance/lending-fixtures.mjs`；`scripts/acceptance/lending-experience-env.mjs` 只负责拉起假 CPA 与已构建的应用。

| 接口 | 行为 | 与真实 CPA 的差别 |
|---|---|---|
| `GET /credentials` | 返回内存数组 `authFiles`，含 `priority`、`weight`、`runtime_only`；`?legacy_host=` 可切旧版形态 | 无 |
| `GET /credentials/download` | 返回该卡字段（缺省 priority 0、weight 1），同一份内存 | 读的是内存，不是磁盘 |
| `PATCH /credentials/fields` | 按名称把 priority、weight、note、prefix、proxy_url 等字段直接写进内存对象；找不到名称也回 200 `{status:'ok'}`；不校验类型与范围；`priority: null` 存成 null；`request_retry: null` 才删属性 | 不落盘；不拒绝 `runtime_only` 行；不模拟 409 |
| `PATCH /credentials/status`、`POST /credentials/refresh`、`DELETE /credentials` | 内存里改状态、回假令牌、删行；删除时固定文件名 `fail-delete.json` 返回 207 部分失败 | 删除是唯一有失败注入的写 |
| 配置、插件额度、冷却重置、API 调用代理 | `/config`、`/config.yaml`、`/plugins`、`POST /routing/cooldown/reset`、`POST /requests/api-call` 等都有应答 | 不做调度，只有 `/v1/models`，没有推理转发；priority 只是存下来的数字 |

### F.2 故障、延迟、版本与时钟

| 能力 | 现状 |
|---|---|
| 失败注入 | 额度读取：场景里按卡设 `readingFailure`（401 或 500，静态）；`fixture.setQuotaMode` 可把插件读数切成 `rate-limit`、`upstream-error`、`stale`。写凭证字段：没有 |
| 延迟 | 没有，文件里没有定时或延迟代码 |
| 版本号、乐观锁、落盘失败回成功 | 没有；写入不比较旧值，也没有落盘这一步，所以「写盘失败回 200」无法复现 |
| 请求记录 | 返回值里的 `requests` 数组记录每次请求的方法、路径、查询串与请求体，测试可断言写了几次、写了什么 |
| 进程内控制口 | `fixture` 的 `setLendingFixture`（换场景并把回满时刻锚到调用时刻）、`setQuotaMode`、`setLegacyHost`、`setCredentialDisabled`、`setPluginQuotaCredentials`、`setDecoyPlugin`；没有直接改某张卡 priority 的方法 |
| 时钟 | 读数按场景种下的时刻随真实时间漂移，没有可推进的假时钟；体验环境控制口 `POST /reseed` 只能把场景重新锚到「现在」 |
| 管理密钥 | 请求头必须是 `Bearer` 加管理密钥（常量 `FAKE_CPA_MANAGEMENT_KEY`），所以测试脚本能直接对假 CPA 发 HTTP |

### F.3 现有对写通路的验证层次

| 层 | 内容 | 出处 |
|---|---|---|
| Go 处理函数测试 | 用 `httptest` 桩 CPA，覆盖成功、读回、读回不一致 | `internal/api/management_auth_patch_test.go`、`internal/api/management_auth_files_test.go` 的 `TestManagementAuthFileFieldsPatchRequiresReadback` |
| 开发服务器探针 | 对 `**/management/auth-files/fields` 打桩，验抽屉交互 | `scripts/acceptance/probes/oauthManagement.mjs` |
| 构建产物验收 `pnpm verify:browser` | 对着假 CPA，经抽屉把一张卡 priority 改成 42，验读回与重开抽屉仍是 42（单张） | `scripts/acceptance/auth-files.mjs` |
| 体验环境 | 只验拆借页显示：两张卡 priority 0、建议 0 与 -10；不写 | `scripts/acceptance/lending-experience-env.mjs` 的 `--check` |
| 批量、失败停机、托管循环 | 没有任何场景 | 同上各文件检索无此类用例 |

### F.4 要验这几件事，现成的和缺的

| 要验的事 | 现成能支持 | 缺 |
|---|---|---|
| 批量写（逐张） | 假 CPA 能接任意多次 PATCH，`requests` 可数 | 第 k 张失败、延迟、写锁忙（503）、并发写的注入；没有批量入口可驱动 |
| 改前快照与撤回 | 读回一致，可核对「恢复后等于旧值」 | OMC 侧没有快照存储可验；假 CPA 无「恢复期间别处又改了」的注入 |
| 托管循环 | 场景可种多卡，读数随真实时间漂移，`/reseed` 重新锚定 | 没有可推进的时钟，循环间隔（分钟级）只能真等或加测试接缝；OMC 侧没有后台任务可驱动 |
| 失败停机 | 读数失败可按卡静态设，`setQuotaMode` 可切插件失败 | PATCH 失败或超时不可注入，无法验「连续写失败后停」 |
| 手动改后暂停 | 用管理密钥直接 PATCH 假 CPA 可模拟别处改值（推断：处理函数是同一个，未运行验证） | 没有「读到与上次写入不一致」的现成断言，OMC 侧也无此检测 |

### F.5 本机 Windows 上能跑到哪一步

- **Go**：Git Bash 里 `go` 找不到。Go 测试与交叉编译走 docker 的 `golang:1.27.1`（本机有该镜像，另有 `omc-go-mod`、`omc-gocache` 卷；仓库 `Dockerfile` 用 `golang:1.27.1-alpine`，`go.mod` 声明 `go 1.25.0`）。配方（四包测试用 `--network none`、`GOPROXY=off`，约 6 到 7 分钟，要放后台）出自本机记录，本次没有重跑。
- **二进制**：体验环境要 `tmp/omc-lending.exe`，缺则退出码 2，提示「先 `pnpm build`，再用 docker `golang:1.27.1` 把 `cmd/oh-my-cpa` 交叉编到 `tmp/omc-lending.exe`」。`pnpm verify:browser` 要两个二进制：`OMCPA_BROWSER_BINARY` 与 `OMCPA_SEED_USAGE_BINARY`（`scripts/browser-acceptance.mjs`）。本工作区没有 `node_modules` 和 `tmp/`。
- **时区**：应用读环境变量 `TZ`（`internal/timezone/timezone.go`），读不出就在启动时失败（`internal/app/app.go` 的 `load timezone`）；体验环境脚本固定设 `TZ: 'Asia/Shanghai'`。本机以往验收记录写「不设 TZ 起不来」，本次没有重跑。
- **端口**：体验环境默认应用 18641、假 CPA 18642、控制口 18643，`--check` 用 18644 到 18646，可用 `OMC_LENDING_APP_PORT`、`OMC_LENDING_CPA_PORT`、`OMC_LENDING_CONTROL_PORT` 改。2026-11-27 15:5x 在本机查得 18641 到 18643、18651 到 18653、18488、5173 已有进程在监听（命令见附录 H），没有动它们。`pnpm check:ui` 固定占 5181 且是严格端口，`pnpm verify:probes` 默认 5180，可用 `--port` 改。
- **体验环境的起法**：用已构建的二进制加进程内假 CPA，登录后用偏好 `omc_quota_auto_refresh` 把自动刷新关掉（`interval_minutes` 为 0、`refresh_on_reset` 为假），再 `POST /api/v1/management/quota/refresh` 种一次读数。

**没核实（Q6）**：本次没有启动假 CPA 或体验环境，F.1、F.2 全部来自读脚本；「别处改值」的做法没有运行验证；`golang:1.27.1` 容器配方没有重跑；拆借场景夹具 `lending-fixtures.mjs` 只种 Codex 与 Command Code 的读数（检索不到 Ollama、OpenCode）；这三家插件额度的应答另在 `fake-cpa.mjs` 的 `ollama-quota` 插件部分，本次只确认存在，没有逐个读应答形状；其余场景名只确认存在，没有逐个读。

## 附录 G　Q7 二期旧设计的要点

**一句话结论**：二期的 L2、L3 没有落地（仓库里没有名为 lending 的 Go 包、没有迁移 069、没有 `quota_lending_` 开头的表、没有 `OMCPA_LENDING_` 开头的变量；最新迁移是 068）；L1 就是现在的页面；快照、乐观锁、回滚、值级审计的缺口还在；今天提的需求只放宽到写 priority。

三份旧设计都读到了：`SM` 是本机同一工作区根（下写 `<根>`）下 worktree `11-23-t7-s10-codex` 里的 `<根>/11-23-t7-s10-codex/docs/delivery/2026-11-23-omc-quota-lending/strategy-model.md`；`PV2` 是 `<根>/11-23-t7-s14-codex/docs/delivery/2026-11-23-omc-quota-lending/impl-plan-v2.md`（文档状态为 `draft`，后续版本没查）；`DT` 是 `E:/works/Homan-context/inbox/agents/产品/2026-11-23-omc-quota-lending/decide-automation-tier.md`。「现在还成立吗」一列对照的是附录 A 到 F 的事实。

### G.1 分级与安全设计的要点

| 要点 | 旧设计的参数与理由 | 出处 | 现在还成立吗 |
|---|---|---|---|
| L0 到 L3 分级 | L0 只显示；L1 只建议、不给应用按钮；L2 人工确认后写 priority 或 weight；L3 持续自动写，窄版是「一张卡重置前必耗尽、同窗口另一张可服务且剩余不低于 10% 才切换」，广版按策略持续改权重；当时推荐 L2 加 L3 窄 | `SM` 第 5.2 节；`DT`；`PV2` 第 5.3 节 | L1 成立（就是 T6 的页面）；L2、L3 没有代码。今天的范围比 L2 窄：只写凭证优先级，不写权重与别的设置，不做自动路由，不进请求路径（助手仓库项目页「定义」一节） |
| 快照与回滚 | 写前重读并存旧值；一键恢复；偏置 6 小时过期；写后观察窗为一个刷新周期（下限 10 分钟），读回不符自动回滚并熔断。理由：字段审计只记字段名，回滚无法证明 | `SM` 第 5.3、6.1 节；`PV2` 第 3.3 节 | 缺口还在（附录 B：凭证字段无快照、无撤回、审计无值）。观察窗对照附录 D：默认读数 30 分钟一更，自适应模式最慢 2 小时。读回只读 CPA 内存值，落盘失败也一致（附录 A.2、E.6），所以「读回不符」发现不了落盘失败 |
| 乐观锁（CAS） | 写前再读，当前值须等于预览时的改前值，否则 `cas_mismatch`；回滚时当前值须仍是己方所写。理由：不覆盖别人刚做的修改 | `SM` 第 5.3 节；`PV2` 第 4.1 节 | 部分：控制台字段写没有值比对（只有可选的 `auth_index` 身份核对，附录 A.1）；MCP 路径有整条凭证的指纹比对（附录 B.3）；配置写有 `If-Match`；CPA 凭证字段写没有版本号与前置条件（附录 E.2），再读与 PATCH 之间 CPA 的其他写者不受 OMC 写锁约束 |
| 审计 | 值级台账：旧值、新值、依据读数时刻、策略、操作者；先写事件再写 CPA，写不进不许写 | `PV2` 第 2.6、2.7 节 | 「写不进不许写」成立（attempt 先行，附录 A.3）；值级与操作者不成立（附录 B.1：无新旧值、无操作者列） |
| 死区 | 日均可用额度差不低于 1 个百分点每天，或相对差不低于 10%，才动；理由：防止每分钟改一次 | `SM` 第 5.5 节、D9 | 指标已换：现页按「下一次回满」分档，相差不到 24 小时同档（`internal/quota/lending.go` 的 `lendingTierWindowMS`），旧的「日均可用」指标不再用 |
| 驻留、迟滞、每日上限 | 同池两次写至少隔 30 分钟（须长于典型会话）；同一结论连续 2 次才写；每凭证每日最多 4 次（预算表 `quota_lending_write_budget`） | `SM` 第 5.4、5.5 节、D9；`PV2` 第 3.3 节 | 无代码、无预算表。驻留对照附录 E.4：30 分钟短于 CPA 亲和默认的 1 小时绑定 TTL（命中即续期；亲和默认关，线上是否开没核实）。每日次数没有计数来源：现有后台没有写 priority 的循环（附录 C） |
| 熔断 | 连续 3 次写失败、读回不一致、策略变化、依据读数过期，任一出现就停该池写入、人工复位（`quota_lending_breakers`） | `SM` 第 5.3 节；`PV2` 第 4.1 节 | 代码里没有熔断。账号自动管理只有持久化退避（5 分钟起、封顶 6 小时），没有连续失败停机（附录 C.3）；预热有按模型的协议暂停。熔断的两个输入存在：读数过期（`reading_stale`，附录 D.4）、`routing.strategy` 可读（`internal/operations/config_validation.go` 的 `normalizeRoutingStrategy`） |
| 总开关默认关 | `OMCPA_LENDING_AUTOMATION_ENABLED`、`OMCPA_LENDING_L3_ENABLED` 默认 false，环境值压过网页，关闭只停新动作，只读输出照常 | `SM` 第 5.3 节；`PV2` 第 3.4 节 | 这两个变量不存在。范式在：`OMCPA_ACCOUNT_AUTOMATION_ENABLED` 三态（未设听网页，false 网页改不了，true 强开）加网页单行开关默认关（附录 C.2）；`Source` 现在的取值是 `env_enabled`、`env_disabled`、`web`、`default_off`，与 `PV2` 写的 `env`、`env_over_web`、`web` 不同 |
| 通路、锁、边界 | 复用 `patchManagementAuthFileFields`；weight 只在加权轮询下写；不改 `routing_strategy`；写与账号自动管理共用按账户锁（旧稿称现在没有共享锁）；边界改写取方案 B 并草拟 ADR | `PV2` 第 4.3、4.5、8 节；`SM` 第 5.1、7 节 | 通路仍在（附录 A）；weight 出了今天的范围；字段写、删除、MCP、自动管理的启停都过同一把全局写锁（附录 A.1、C.5），按账户锁仍只在 `internal/automation` 里；ADR 没写；`PV2` 第 2.1 节新增的 DTO 字段（如 `objectives`）现在的响应里没有 |

### G.2 从旧设计看，现在多出来的变化

- **粒度**：旧设计的开关是「每池」，今天提的「加入托管」是「按供应商」；现有的「按供应商给默认、按凭证继承或覆盖」结构只有预热有（附录 C.2）。
- **范围**：旧设计写 priority 与 weight，且 weight 只在加权策略下有意义；今天只写 priority（`SM` 的 L2 表写的是 priority 或 weight）。
- **读数新鲜度**：旧设计担心低流量凭证的读数是 2 小时级、周窗口的新鲜界最长 24 小时（`SM` 第 5.6 节）；现在默认间隔模式 30 分钟更新（附录 D.1），拆借页对「读数过期」的卡不动。

**没核实（Q7）**：只读源码与文档；`PV2` 是草稿，后续版本没查；旧设计里「亲和会让比例权重收敛慢」「低流量凭证读数」等论断本次没有逐条复核；`plugin.*`、`feishu.*` 审计 details 没有逐一读。

## 附录 H　出处与命令

### H.1 基线与读法

- OMC 仓库：本工作区，分支从 `dev` tip `c0b11942ee586c6524fb0cebe09e91700e263343`（合并 PR 131）切出；只读源码与文档，没有改代码、配置或数据。
- 路径写法：OMC 的路径照写；CPA 仓库的路径前加 `CPA/`（相对 `E:/works/CLIProxyAPI`）；其余绝对路径是本机其它目录。引用代码写「文件加符号」，不写行号。
- 「看到的」是读到的代码或文档原文；标「（推断）」的是由读到的推出、没有运行验证的结论；没读到的写「没核实」。
- 没有调用任何真实网关或线上管理接口，没有用 cpa-buddy，没有读真实凭证与密钥，没有读 CPA 的 `auths/` 目录与含密钥的配置。

### H.2 跑过的命令（只读）

| 命令 | 用途与关键输出 |
|---|---|
| `rg` 检索 `auth-files/fields`、`PatchAuthFileFields`、`can_edit_priority`、`providerWrites`、`RuntimeOnly` 等 | 定位写通路的全部调用点：只有控制台处理函数、MCP 的 `UpdateCredentialFields`、客户端函数三处 |
| `node scripts/check-docs.mjs --file docs/delivery/2026-11-27-omc-quota-lending-managed/research-write-path.md` | 0 条（缺路径、退役引用、行号引用、缺文档均为 0） |
| `docker --version`；`docker images golang`；`docker volume ls` | Docker 29.5.3；有 `golang:1.27.1`、`golang:1.27.1-alpine`；有 `omc-go-mod`、`omc-gocache` 等卷 |
| `go version`（Git Bash） | `go: command not found` |
| `node --version`；`pnpm --version` | v24.16.0；11.19.0 |
| PowerShell `Get-NetTCPConnection -State Listen`，只看 18400 到 18699 与 5173、5180、5181 | 2026-11-27 15:5x：18641、18642、18643、18651、18652、18653、18488、5173 有进程在监听 |
| `ls` 三份 Q7 旧设计文件；`rg` 抽查其中的参数 | 三份都在（`strategy-model.md`、`impl-plan-v2.md`、`decide-automation-tier.md`）；驻留 30 分钟、死区、每日 4 次、熔断连续 3 次、`cas_mismatch`、总开关变量名均在原文 |
| `git -C E:/works/CLIProxyAPI branch --show-current`、`log -1`、`describe --tags --always`、`status --short` | 分支 `codex/v8-dokploy-update`，提交 `c3ce22a2`，`v8.0.4-32-gc3ce22a2`；工作区只有未跟踪目录 |
| 读 CPA 源码（只读文件，不运行） | `auth_files_fields.go` 的 `PatchAuthFileFields`、`conductor_lifecycle.go` 的 `updateInternal` 与 `persist`、`auth_files.go` 的列表组装、`selector.go` 的 `extractSessionIDs`、`handler.go` 的版本响应头 |
| 4 个并行只读查证（后台、读数、审计与旧设计、CPA 侧） | 只用 `rg`、`git show`、`git grep` 与读文件，没有写文件；全程 `git status --short` 只见本报告的改动 |

### H.3 主要出处

- Q1：`internal/api/management_auth_file_fields.go`、`internal/api/management_auth_files.go`、`internal/api/management_cpa_facade.go`、`internal/api/management_provider_writes.go`、`internal/api/handler.go`、`internal/api/agent_http.go`、`internal/api/agent_wiring.go`、`internal/api/quota_lending.go`、`internal/auth/session.go`、`internal/cpa/management/client_auth_files.go`、`internal/operations/oauth.go`、`internal/operations/service.go`、`web/src/components/authFiles/AuthFileDetailDrawer.tsx`、`docs/delivery/2026-11-25-omc-quota-lending-revamp/prd.md`、`docs/delivery/2026-11-25-omc-quota-lending-revamp/research-priority.md`。
- Q6：`scripts/fake-cpa.mjs`、`scripts/acceptance/lending-experience-env.mjs`、`scripts/acceptance/lending-fixtures.mjs`、`scripts/acceptance/auth-files.mjs`、`scripts/browser-acceptance.mjs`、`scripts/check-ui.mjs`、`internal/timezone/timezone.go`、`Dockerfile`、`go.mod`；本机验收记录（Go 容器配方、二进制验收、端口占用）。
- Q2、Q3、Q4、Q5、Q7：见各自附录的「依据」。

## 变更范围

- 要改的文件：无，只读。本报告是唯一新增文件：`docs/delivery/2026-11-27-omc-quota-lending-managed/research-write-path.md`。
- 要不要建 Issue：否。本报告只陈述现状，不含需求或方案；是否立项、怎么做由产品设计评审之后定。
- 预计几轮：一轮（调研已完成）。评审页若要补查某一题（例如线上只读核对），另开一轮。
- 走哪条路：不适用。本任务不产生代码改动、不派开发；后续是否开发、走自建小队还是别的路，由评审后的需求决定。
