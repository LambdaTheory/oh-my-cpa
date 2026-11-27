---
type: research
slug: omc-quota-lending-managed-write-path
status: draft
updated: 2026-11-27
summary: "「一键按推荐写优先级」与「加入托管」要落在的现有地基：写通路、审计快照与撤回、后台自动化、额度读数节奏、CPA 侧写入行为、假 CPA 与验证条件、二期旧设计要点；只陈述事实，不写方案。"
---

# 写优先级与托管的现状事实

## 1. 结论摘要

待查。

## 2. 七个问题的结论

| 题 | 一句话结论 | 依据 |
|---|---|---|
| Q1 现有写优先级的通路 | 待查 | 附录 A |
| Q2 审计、快照与撤回 | 待查 | 附录 B |
| Q3 后台自动化 | 待查 | 附录 C |
| Q4 额度读数的节奏与缺口 | 待查 | 附录 D |
| Q5 CPA 侧写入的行为与限制 | 待查 | 附录 E |
| Q6 假 CPA 与验证条件 | 待查 | 附录 F |
| Q7 二期旧设计的要点 | 待查 | 附录 G |

## 3. 给产品的三个要点

待查。

## 4. 没核实的

待查。

## 附录 A　Q1 现有写优先级的通路

**一句话结论**：写优先级只有「一次一张卡」这一条通路，控制台抽屉与 MCP 各有一个入口、共用同一个应用函数；没有批量接口，审计只记字段名不记新旧值，控制台入口不做版本比较。路径写法：OMC 仓库的路径照写，CPA 仓库的路径前加 `CPA/`。

### A.1 调用链（看到的）

| 环节 | 事实 | 出处（文件加符号） |
|---|---|---|
| 前端 | 抽屉里的优先级是 antd `InputNumber`（精度 0，范围正负 9007199254740991）；保存只发与基线不同的字段；输入框清空按 0 发，不发 null；`runtime_only` 或 `canEdit` 为假时整张表单禁用；调用 `patchManagementAuthFileFields(name, patch, authIndex)`，成功后用响应里的 `file`、`fields` 重设基线并关抽屉 | `web/src/components/authFiles/AuthFileDetailDrawer.tsx` 的 `handleFinish`、`saveMutation`；`web/src/api/client.ts` 的 `patchManagementAuthFileFields` |
| 路由 | `PATCH /management/auth-files/fields` 挂在 `/api/v1` 下，先过 `requireConsoleOrCapability` | `internal/api/handler.go` 路由表 |
| 鉴权 | 控制台是带过期的签名会话 cookie，只有「有效 / 无效」两态，没有角色字段；非 GET 请求还要求同源，否则 403 | `internal/auth/session.go` 的 `Manager.Valid`；`internal/api/handler.go` 的 `requireAuthentication`、`sameOrigin` |
| 写锁 | 进程内容量为 1 的许可，凭证字段、凭证删除、配置写与备份恢复、OAuth 排除模型与别名、插件及其设置、MCP 的写入（经 `Service.Acquire`）共用；等许可最多 5 秒，等不到回 503 `management write busy`，此时没有写 CPA | `internal/api/management_provider_writes.go` 的 `providerWriteGate`、`providerWriteAcquireTimeout` |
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
| CPA 回 404 或 405 | 501 `capability_missing` | 没有 |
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

- `can_edit_priority` 在 `lendingCardInputs` 里算：该卡能按 `auth_index` 匹配到 CPA 的凭证，类型不是 `openai-compatibility`，`runtime_only` 为假，名称非空且在全部凭证里唯一（CPA 按名称寻址）。四条缺一条即为假；匹配不到凭证时也为假（`internal/api/quota_lending.go`）。
- `runtime_only` 是 CPA 凭证列表里的字段，OMC 只透传（`internal/cpa/management/client_auth_files.go` 的 `AuthFile.RuntimeOnly`）。CPA 侧对插件虚拟凭证回 409，出自 T6 调研读的 CPA 代码，本次由附录 E 核对。
- 前端另有一层：`runtime_only` 凭证抽屉整表禁用，能否编辑取决于 `canEditFile`（`web/src/pages/oauthManagement/oauthWorkspaceLogic.ts`）。

### A.6 「CPA 写盘失败也回成功」的 OMC 侧细节

- 出处：PRD 风险节「CPA 写盘失败也会回成功」，原话是「写优先级时内存里立刻生效，落盘失败返回值被丢弃」（`docs/delivery/2026-11-25-omc-quota-lending-revamp/prd.md` 第 8 节）；T6 调研同样写「看到的」（`research-priority.md` 附录 B 的 f 项）。CPA 侧由附录 E 重新核对。
- OMC 侧：priority 的读回只读列表投影（A.2），不读磁盘文件。（推断）CPA 若只改内存、落盘失败，读回仍一致，页面照报成功；是否真如此取决于 CPA 的列表读的是内存还是磁盘，见附录 E。

### A.7 另一条会写 priority 的路径（只确认存在）

供应商条目（API key 类、兼容条目）自己的 `priority` 走供应商配置写：`internal/api/management_providers.go` 的 `Priority`，MCP 工具 `providers_update`（`internal/operations/provider_mutations.go`）。它是整份供应商列表的写入，与凭证字段写不是同一接口；本次没有展开读它的校验与回读。

**没核实（Q1）**：CPA 回的状态码与错误体的逐项形态（只读了 OMC 侧的映射）；请求体超过 256 KiB 时的状态码；`oauthWorkspaceLogic.ts` 里 `canEditFile` 的完整条件；供应商条目写通路的校验。

## 附录 B　Q2 审计、快照与撤回

待查。

## 附录 C　Q3 后台自动化

待查。

## 附录 D　Q4 额度读数的节奏与缺口

待查。

## 附录 E　Q5 CPA 侧写入的行为与限制

待查。

## 附录 F　Q6 假 CPA 与验证条件

待查。

## 附录 G　Q7 二期旧设计的要点

待查。

## 附录 H　出处与命令

待查。

## 变更范围

待查。
