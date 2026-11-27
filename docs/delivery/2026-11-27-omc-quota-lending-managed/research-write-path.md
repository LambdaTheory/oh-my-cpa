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

待查。

## 附录 H　出处与命令

待查。

## 变更范围

待查。
