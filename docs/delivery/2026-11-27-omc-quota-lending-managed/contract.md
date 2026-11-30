---
type: contract
slug: 2026-11-27-omc-quota-lending-managed
status: draft
updated: 2026-11-27
summary: "额度拆借二期接口契约：按推荐配置的逐张批量写、写前核对、改前快照与撤回、新旧值记录、上次设成几，以及托管与设置的初稿"
---

# 契约：额度拆借二期（写入、撤回、托管、设置）

对应 PRD：`docs/delivery/2026-11-27-omc-quota-lending-managed/prd.md`（5.1、5.2、6.3～6.6、AC-31～AC-45、AC-50）。现状依据：同目录 `research-write-path.md` 附录 A、B、C、E。本文是前端、托管后端、通知、测试几条线并行开发的接口基准；PRD 与本文冲突时以 PRD 为准，本文只把 PRD 落成可编码的形状。

本文分三块，责任不同：

- **S8（本切片负责）**：`/apply`、撤回预览与执行、调节记录、069 数据模型、审计、配置项、写入引擎。
- **S10（契约初稿）**：托管状态、加入 / 退出 / 暂停 / 继续 / 全部暂停、设置。S10 可以在自己的分支上完善字段并通知，不改 S8 已定的形状。
- **S11（契约初稿）**：网页总开关与通知级别。S10 实现后端，S11 接页面。

所有路径挂在 `/api/v1` 下，沿用现有控制台会话 cookie、同源要求与 `requireConsoleOrCapability`，**不新增身份、不新增角色**。非 GET 请求必须同源；写入与读取同一权限，与现有「去设置」保存优先级相同。

---

## 1. 端点总表

| 方法 | 路径 | 归属 | 作用 |
|---|---|---|---|
| `POST` | `/management/quota/lending/apply` | S8 | 按推荐配置，一个池逐张写 |
| `GET` | `/management/quota/lending/batches/{batch_id}/revert` | S8 | 撤回预览：会恢复什么、不会动什么 |
| `POST` | `/management/quota/lending/batches/{batch_id}/revert` | S8 | 执行撤回 |
| `GET` | `/management/quota/lending/adjustments` | S8 | 调节记录，分页 |
| `GET` | `/management/quota/lending/managed` | S10 | 各供应商托管状态 |
| `POST` | `/management/quota/lending/managed/providers/{provider}` | S10 | 加入托管（可先配好） |
| `DELETE` | `/management/quota/lending/managed/providers/{provider}` | S10 | 退出托管 |
| `POST` | `/management/quota/lending/managed/providers/{provider}/pause` | S10 | 暂停一个供应商 |
| `POST` | `/management/quota/lending/managed/providers/{provider}/resume` | S10 | 继续一个供应商 |
| `POST` | `/management/quota/lending/managed/pause-all` | S10 | 全部暂停 |
| `GET` | `/management/quota/lending/settings` | S10/S11 | 读总开关与通知级别 |
| `PUT` | `/management/quota/lending/settings` | S10/S11 | 写总开关与通知级别 |

现有 `GET /management/quota` 与 `GET /management/quota/{authIndex}` 的 `lending` 对象按第 7 节加字段，**不新增读取请求**。

### 1.1 通用错误形状

所有错误都是现有控制台的形状：

```json
{"error": "human readable", "code": "stable_machine_code"}
```

| HTTP | `code` | 含义 | 写了 CPA 吗 |
|---|---|---|---|
| 400 | `invalid_request` | 请求体不合法（字段、范围、重复卡、超过 100 张） | 没有 |
| 404 | `lending_batch_not_found` | 批次不存在 | 没有 |
| 409 | `lending_batch_busy` | 同一个池已有一个批次在写；响应带 `active_batch_id` | 没有 |
| 409 | `revert_expired` | 批次超过撤回有效期 | 没有 |
| 409 | `revert_not_allowed` | 撤回批次本身不能再撤回 | 没有 |
| 409 | `lending_disabled` | 总开关关着（网页关或部署侧强关）：本功能的一切写入，含撤回，都被拒绝；只允许暂停、全部暂停、退出托管与读取 | 没有 |
| 409 | `lending_env_forced` | 部署侧强关时改网页设置或通知级别 | 没有 |
| 409 | `lending_already_managed` | 对一个已在托管的供应商再次加入 | 没有 |
| 400 | `lending_provider_not_manageable` | 供应商不符合 AC-39 资格（没有池；或所有卡都只缺长窗口），或请求里的池 / 卡不属于它 | 没有 |
| 503 | `lending_engine_unavailable` | 写入引擎还没有装配 | 没有 |
| 503 | `lending_advice_unavailable` | 加入托管时读不到建议 | 没有 |
| 409 | `lending_managed_active` | 供应商处于 running / idle 时撤回；提示先暂停 | 没有 |
| 409 | `lending_disabled` | 总开关关着（网页关或部署侧强关）；`/apply`、撤回、加入 / 继续托管一律拒绝，只允许暂停、全部暂停、退出托管与读取 | 没有 |
| 503 | `write_busy` | 全局管理写锁 5 秒内拿不到；什么都没写，可重试 | 没有 |
| 500 | `lending_record_failed` | 批次或快照记录写不进；什么都没写 | 没有 |
| 500 | `lending_store_error` | OMC 自己的库读 / 写失败（不是 CPA）：例如批次、快照或调节记录读不出来 | 不一定（读失败时没有） |

批次已经建立之后的逐张结果一律 HTTP 200，由 `result` 与 `cards[]` 表达；不把「第 3 张失败」变成 HTTP 错误，因为前两张已经写入。

---

## 2. 按推荐配置

`POST /api/v1/management/quota/lending/apply`

### 2.1 请求

```json
{
  "pool_id": "codex:pro",
  "cards": [
    {"auth_index": "codex-a", "name": "codex-a.json", "current_priority": 0, "target_priority": 10},
    {"auth_index": "codex-b", "name": "codex-b.json", "current_priority": 10, "target_priority": 20}
  ]
}
```

| 字段 | 类型 | 必有 | 说明 |
|---|---|---|---|
| `pool_id` | string | 是 | 池 id，`provider + ":" + plan_type`，与拆借页 `lending.pools[].id` 完全一致 |
| `cards` | array | 是 | 确认单上「要写」的卡，**只放 `needs_change == true` 且 `can_edit_priority == true` 的卡**；1～100 张，`auth_index` 不得重复 |
| `cards[].auth_index` | string | 是 | 凭证索引；用于身份核对与读回定位 |
| `cards[].name` | string | 是 | CPA 凭证文件名（PATCH 实际寻址用的名字），不是页面主名称 |
| `cards[].current_priority` | int \| null | 是 | 确认时页面「现在」的数字；`null` 表示页面显示的是「没设」（CPA 侧等价 0）。写入前会与网关现值核对 |
| `cards[].target_priority` | int | 是 | 确认时页面「设成」的数字；**只用于和服务端当场重算的建议核对**，不直接作为写入值 |

不接受 `source`、操作人、任意 CPA 字段。HTTP 入口的写入来源固定为 `manual`。`target_priority` 与 `current_priority` 必须是安全整数（与现有 priority 校验同一范围：正负 9007199254740991）。

### 2.2 响应

```json
{
  "batch_id": "b9d1f0e0-4f4e-4c0e-9d64-2f5d4f0a6a11",
  "pool_id": "codex:pro",
  "provider": "codex",
  "source": "manual",
  "result": "partial",
  "reason_code": "",
  "counts": {"requested": 2, "applied": 1, "failed": 1, "skipped": 0, "not_attempted": 0},
  "cards": [
    {"auth_index": "codex-a", "name": "codex-a.json", "display_name": "ops@acme-labs.example", "status": "applied", "old_priority": 0, "target_priority": 10, "new_priority": 10, "error_code": "", "message": ""},
    {"auth_index": "codex-b", "name": "codex-b.json", "display_name": "spare@acme-labs.example", "status": "readback_mismatch", "old_priority": 10, "target_priority": 20, "new_priority": 10, "error_code": "readback_mismatch", "message": "CPA still reports the old priority"}
  ],
  "revert": {"available": true, "batch_id": "b9d1f0e0-4f4e-4c0e-9d64-2f5d4f0a6a11", "expires_at_ms": 1795828800000}
}
```

| 字段 | 类型 | 必有 | 说明 |
|---|---|---|---|
| `batch_id` | string | 是 | 本次批次 id；即使一张都没写也有，用来看记录 |
| `pool_id` / `provider` | string | 是 | 冗余返回，前端不必回查 |
| `source` | string | 是 | 本入口固定 `manual` |
| `result` | string | 是 | `success` / `partial` / `nothing_written` / `interrupted` / `needs_review`，见 2.4 |
| `reason_code` | string | 否 | 批次级原因，见 2.4；`nothing_written` 与 `partial` 会带（如 `batch_timeout`） |
| `counts.requested` | int | 是 | 请求里的卡数 |
| `counts.applied` | int | 是 | 写入并读回一致，或写前已等于本批目标的卡数（`applied` + `already_applied`） |
| `counts.failed` | int | 是 | 已尝试但没成的卡数（`refused`、`readback_mismatch`、`record_failed`、`unknown`） |
| `counts.skipped` | int | 是 | 写前核对 / 建议已变 / 不具备条件而跳过的卡数 |
| `counts.not_attempted` | int | 是 | 前面失败后没有写的卡数 |
| `cards[]` | array | 是 | 与请求同序，每张一张；含 `display_name`；见 2.3 |
| `revert` | object \| null | 否 | 本批次自己有已写入的卡（`applied`），或有结果不确定的卡（`unknown`，可能已写入、快照 `uncertain`）时给；`available == true` 表示撤回条可显示。`already_applied` 不算写入，不单独给撤回（重试批次因此通常没有撤回） |
| `warnings` | string[] | 否 | 稳定代码，不是错误原文：`snapshot_not_recorded` / `outcome_not_recorded` / `baseline_not_updated` / `batch_not_completed`。原文只进服务端日志 |

`cards[]` 顺序与请求一致（前端按确认单逐行展示）；实际写入顺序是「建议数字从小到大」，由引擎决定，不改变响应顺序。

### 2.3 逐张结果取值表

`cards[].status` 是稳定枚举；页面文案键由前端自己定，**不要用 `message` 当机器判断**。

| `status` | 何时 | 写了这一张吗 | 是否继续后面的卡 | `message` 口径 |
|---|---|---|---|---|
| `applied` | PATCH 成功，且读回是本批目标 | 是 | 继续 | 空 |
| `already_applied` | 写前读到现值已经等于本批目标（典型是「结果不确定」之后重试，上次其实已生效） | 否（本次没写，也不发 PATCH） | 继续 | 如「现在已经是这个数，不用再写」；记录里补一条 `success`，原因「重试时读到已是 X」 |
| `skipped_changed` | 写前核对：网关现值与 `current_priority` 不同；或名称 / `auth_index` 已对不上 | 否 | 继续 | 如「刚刚有人改过，这次没写」 |
| `skipped_advice_changed` | 服务端当场重算的建议与 `target_priority` 不同；或池 / 卡已不在建议里 | 否 | 继续 | 如「建议已变，这次没写」 |
| `skipped_not_eligible` | 服务端重算后该卡不是「要改」或「能改」 | 否 | 继续 | 如「这张卡现在不用改」 |
| `refused` | CPA **明确**拒绝：4xx（400/404/405/409/422 等，408 除外），或连接根本没发出（拨号失败） | 否（确定没写） | **停止**，后面的 `not_attempted` | 如「CPA 没有接受这次修改」 |
| `readback_mismatch` | PATCH 回成功，但读回读到旧数字或别的数字 | 否（确定未按目标生效） | **停止** | 如「写进去了，但读回来还是旧数字」 |
| `unknown` | 结果不确定：PATCH 超时 / 5xx / 连接中途断开 / 请求被取消；PATCH 成功但读回读不到；或读回的凭证列表里找不到这张卡 | 不确定（CPA 可能已改） | **停止** | 如「没读到现在的数字，请到卡详情核对」；**不得说「没写进去」**；调节记录与审计记 `uncertain` |
| `record_failed` | 这张卡的「新旧值记录 + 审计 attempt」写不进，按「记不进就不写」中止 | 否 | **停止** | 如「记录写不进，这张没有写」 |
| `not_attempted` | 前面某张失败，这张没有轮到 | 否 | — | 空；前端显示「没写」 |

`display_name`：页面主名称（与拆借页大字一致），前端用它而不是文件名。`old_priority: int | null`：写前读到的值；`null` 表示 CPA 里没有显式优先级（等价 0，撤回时写 0）。`new_priority: int | null`：读回的实际值；未写入或读不到时为 `null`。

### 2.4 批次结果

| `result` | 条件 | `reason_code` |
|---|---|---|
| `success` | 工作集里的卡都 `applied` 或 `already_applied`；被写前核对跳过（`skipped_*`）的卡不算失败，标题仍写「写好了」，每行带自己的原因 | 空 |
| `partial` | 至少有一张 `refused` / `readback_mismatch` / `record_failed` / `unknown`，或有卡 `not_attempted` | 取第一个失败原因；整批超时是 `batch_timeout` |
| `nothing_written` | 没有任何一张 `applied` / `already_applied` | 取下方批次级原因 |
| `interrupted` | 进程中断留下的 `running` 批次，启动时由 `RecoverInterrupted` 收尾 | `interrupted` |
| `needs_review` | 有卡已写成或可能已写成（`applied`，或不确定的 `unknown`/`uncertain`），但快照状态没记上，需要人核对；撤回按现值判 | `snapshot_not_recorded` |

批次级 `reason_code`（`nothing_written` 时）：

| `reason_code` | 含义 |
|---|---|
| `all_changed` | 所有卡都在写前核对时发现被人改过 |
| `none_eligible` | 所有卡在服务端重算后都不需要 / 不能改 |
| `advice_changed` | 池仍在，但部分卡的建议值已变；没有任何一张可写 |
| `advice_unavailable` | 拆借建议读不到，或池已不存在；一张都没写 |
| `gateway_unavailable` | 读不到 CPA 凭证列表；一张都没写 |
| `refused` | 第一张就被 CPA 拒绝 |
| `readback_mismatch` | 第一张写完读回不一致 |
| `record_unavailable` | 第一张的新旧值记录写不进 |
| `unknown` | 第一张结果不确定（超时 / 5xx / 断开 / 取消），读回是写前值、第三个数或读不到；后面的卡没写 |
| `batch_timeout` | 到 `OMCPA_LENDING_BATCH_TIMEOUT` 时还有卡没写完；在途那张 `unknown`，后面的 `not_attempted` |

`requested` 是本批次的工作集：`/apply` 是请求卡数，撤回是可恢复卡数（不可恢复的卡只计 `skipped`，不计入 `requested`）。`partial` 只看失败与没轮到，不看跳过：有已写、有写前跳过、没有失败的批次是 `success`，页面按逐张结果展示跳过原因。

「写入繁忙」与「同池并发」不是批次结果，是 HTTP 503 / 409（1.1），因为这时连批次都不建。

### 2.5 写入规则（引擎行为，测试按此钉）

1. 先检查总开关（`Options.Enabled`）；关着 → 409 `lending_disabled`，不拿锁、不读、不写。未配置（`nil`）按关处理：忘记装配不能等于开着，上线默认关。然后取全局管理写锁；拿不到 → 503，什么都没写。
2. 同一个池同时只允许一个批次；已有 → 409 `lending_batch_busy`，响应带 `active_batch_id`。这是进程内守卫，单副本部署成立。
3. 在锁内读一次 CPA 凭证列表，并让服务端用同一份建议重新计算池与每张卡的建议值。
4. 逐张校验（第 6 节）；不合格的卡跳过，不改写。
5. 按 `target_priority` 从小到大写入（最该省着用的卡先写）；同值按 `auth_index` 升序。
6. 每张写之前，先把「新旧值记录 + 审计 attempt」写进库；写不进就不写这一张，并停止。
7. PATCH 体**只有 `name` 与 `priority`**；身份核对用 `auth_index`，不放进 PATCH 体。
8. 写完读回一次凭证列表，核对这张卡是本批目标。读回是新数字 → `applied`；读回是别的确定值 → `readback_mismatch`；读回读不到、或列表里已经没有这张卡 → `unknown`（结果不确定）。
9. PATCH 报错要分两类。**确定没写**：CPA 明确 4xx 拒绝（408 除外）或连接根本没发出 → `refused`。**不确定**：超时、5xx、连接中途断开、请求被取消 → 快照立刻记 `uncertain`，再尽力读回一次：只有现值等于目标才当作 `applied`（快照转 `written`）；其余一律 `unknown`（现值等于写前值、现值是第三个数、读回读不到都一样），快照保持 `uncertain`，因为请求可能还在路上、迟到的写入随后会落地。`unknown` 的调节记录与审计记 `uncertain`，不记 `failure`。
10. 一张 `refused` / `readback_mismatch` / `record_failed` / `unknown`，后面的卡一律 `not_attempted`；已写的保留。`unknown` 也算这张没成。
11. 记账（快照状态、调节结果、批次汇总）用与请求取消无关的上下文：客户端断开不能让已写的卡失去撤回。快照标不上就重试一次；仍不上时，只有这张卡最终是 `applied` 或 `unknown`（已写成或可能已写成）才把批次记为 `needs_review`，`refused` / `readback_mismatch` 是确定没写、批次结果不变。撤回仍按现值判断。
12. 整批释放写锁；写批次汇总与审计。响应里的 `warnings` 只放稳定代码，错误原文进日志。
13. 整批有总时限 `OMCPA_LENDING_BATCH_TIMEOUT`（默认 2 分钟）。时限只约束写卡，不约束收尾记账；到时限时在途那张 `unknown`、后面 `not_attempted`，批次 `reason_code = batch_timeout`。这条路由的 HTTP 写期限不是服务的 30 秒默认值，而是「批次时限 + 收尾余量」：预算耗尽后还要逐张记账、读回并返回结果页，期限早于预算就会让客户端在约 30 秒收到断连、拿不到任何逐张结果（R-5）。其余路由仍用服务的默认写期限；客户端断开仍然立即停止这一批。
14. 重试：只带这一张重新 `/apply`。写前先读现值——现值已是本批要设的数 → `already_applied`，不写、不发 PATCH，补一条 `success` 调节记录（原因「重试时读到已是 X」）；现值仍是清单上的「现在」→ 写；两者都不是 → `skipped_changed`。
15. 撤回执行里「这一批没写这张」与预览同名：`skipped_not_written`；不确定的卡按 3.1 的现值规则恢复或跳过。

**限制：CPA 回 200 不等于落盘。** CPA 丢弃落盘错误，OMC 的读回读的是 CPA 内存值，所以逐张结果只表示「已生效」，不表示「已保存」；落盘失败 OMC 发现不了。从配置来源加载或标记为运行时凭证的卡，CPA 只改内存，重启后可能回到旧值。页面文案因此写「已生效」，不写「已保存」。
## 3. 撤回

### 3.1 预览

`GET /api/v1/management/quota/lending/batches/{batch_id}/revert`

```json
{
  "batch_id": "b9d1f0e0-4f4e-4c0e-9d64-2f5d4f0a6a11",
  "pool_id": "codex:pro",
  "source": "manual",
  "provider": "codex",
  "expires_at_ms": 1795828800000,
  "expired": false,
  "restorable_count": 1,
  "cards": [
    {"auth_index": "codex-a", "name": "codex-a.json", "status": "restore", "current_priority": 10, "restore_priority": 0, "message": ""},
    {"auth_index": "codex-b", "name": "codex-b.json", "status": "skipped_changed", "current_priority": 25, "restore_priority": 10, "message": "写入之后被改成了 25，不动它"},
    {"auth_index": "codex-c", "name": "codex-c.json", "status": "already_restored", "current_priority": 0, "restore_priority": 0, "message": "现在已经是写之前的数字，不动它"}
  ]
}
```

| 预览 `status` | 何时 | 执行时会写吗 |
|---|---|---|
| `restore` | 现值等于本批次写进去的值 | 是 |
| `skipped_changed` | 现值既不是本批次写的值，也不是写前的值（被别人改过） | 否 |
| `already_restored` | 现值已经等于写前的值 | 否 |
| `skipped_missing` | 凭证已不存在或名称 / `auth_index` 对不上 | 否 |
| `skipped_not_written` | 这一批**确定**没有写这张（写前被跳过、明确拒绝或没轮到） | 否 |
| `skipped_expired` | 撤回已过期 | 否 |

`expired == true` 时预览仍返回 200 和全部卡片，`restorable_count == 0`，页面只显示记录、不显示「撤回」按钮。执行接口此时回答 409 `revert_expired`。

快照有三个写入状态：`pending`（确定没写）、`written`（读回确认）、`uncertain`（可能已写：PATCH 超时或读回读不到）。`uncertain` 的卡，以及 `interrupted` / `needs_review` 批次里状态仍是 `pending` 的卡，都按现值判断：现值等于本批新数字 → `restore`；等于写前值 → `already_restored`；都不是 → `skipped_changed`，文案写明现在是几。

### 3.2 执行

`POST /api/v1/management/quota/lending/batches/{batch_id}/revert`

请求体可以为空或 `{}`。响应与 `/apply` 同形，但卡片用恢复语义：

```json
{
  "batch_id": "0b6e1a1e-6b3e-4f3a-9d2e-2b7f4c1e8a22",
  "revert_of_batch_id": "b9d1f0e0-4f4e-4c0e-9d64-2f5d4f0a6a11",
  "pool_id": "codex:pro",
  "provider": "codex",
  "source": "manual",
  "result": "success",
  "counts": {"requested": 1, "applied": 1, "failed": 0, "skipped": 2, "not_attempted": 0},
  "cards": [
    {"auth_index": "codex-a", "name": "codex-a.json", "status": "applied", "old_priority": 10, "target_priority": 0, "new_priority": 0, "error_code": "", "message": ""}
  ]
}
```

执行规则：

1. 不覆盖被改过的卡：现值不是本批次写进去的值，就 `skipped_changed` / `already_restored`，单独写明。
2. 恢复成写前的数字；写前没设的写 0（CPA 里 0 等于删属性）。
3. 逐张写、按 `target_priority`（恢复值）从小到大；也可能写一半，结果类别与 2.3 相同。3.2 的卡片里「这一批没写这张」用 `skipped_not_written`（与预览同名），其它状态沿用 2.3 的名字。
4. 本批次没有任何一张可恢复的卡时不写且不建快照，批次 `nothing_written`；卡片的 `skipped_*` 原因逐行给。
5. 撤回本身留调节记录（`action: revert`）与审计，来源 `manual`，理由「撤回」。
6. 撤回也更新「上次设成几」基线，因为卡片现在的值就是 OMC 最后一次写的结果。
7. 撤回批次本身不能再一键撤回；原批次在有效期内可以再次点撤回，但已经恢复过的卡会显示 `already_restored`，不会重复写。
8. 撤回占用同一个全局写锁与同池守卫。
9. `interrupted` / `needs_review` 批次同样可撤回：状态不确定的卡按现值判断，不一律说「这一批没有写这张」。

### 3.3 托管中的供应商不能撤回

供应商处于 `running` / `idle` 时，托管循环可能正在写，撤回会和它抢同一张卡。预览与执行都在拿写锁之前拒绝：HTTP 409，`code: lending_managed_active`，响应带 `provider` 与 `state`，提示「先暂停托管再撤回」。`paused` / `failed` / `not_managed`（含退出之后）允许撤回；出错态状态条本身有「撤回上次调节」，退出后最近一次调节仍在有效期内可撤回。

引擎从 `Session.ManagedState` 取这个状态；S8 没有接托管时视为 `not_managed`，S10 接自己的状态表。撤回成功后基线更新为恢复值，所以「继续托管」从现在的数字重新算。

总开关关着时，撤回同样是被拒绝的写入：HTTP 409 `lending_disabled`，检查在托管状态之前——「关着就是不写」优先于「先暂停」。这个检查由 `Options.Enabled` 提供，S10 接到设置表；未配置（`nil`）按关处理；引擎在拿全局写锁与同池守卫、读批次、校验请求之前调用它。
## 4. 调节记录

`GET /api/v1/management/quota/lending/adjustments?limit=50&cursor=&source=&provider=&pool_id=`

| 参数 | 说明 |
|---|---|
| `limit` | 1～200，默认 50 |
| `cursor` | 上一页返回的 `next_cursor`，不透明字符串；没有就是第一页 |
| `source` | `manual` / `auto`，可选 |
| `provider` | 归一化 provider，可选 |
| `pool_id` | 池 id，可选 |

```json
{
  "items": [
    {
      "id": 981,
      "occurred_at_ms": 1795224000000,
      "completed_at_ms": 1795224001500,
      "source": "manual",
      "action": "write",
      "pool_id": "codex:pro",
      "provider": "codex",
      "auth_index": "codex-a",
      "name": "codex-a.json",
      "display_name": "ops@acme-labs.example",
      "old_priority": 0,
      "new_priority": 10,
      "reason": "按推荐配置",
      "result": "success",
      "error_code": "",
      "batch_id": "b9d1f0e0-4f4e-4c0e-9d64-2f5d4f0a6a11"
    }
  ],
  "next_cursor": "1795224000000:981"
}
```

- 最近的在最前（`occurred_at_ms` 降序，同毫秒按 `id` 降序）。
- 一行 = 一次实际尝试写入的卡，或一次「重试时读到已是目标」的结算；写前跳过的卡不进记录（它们没被写）。批次结果与跳过原因在批次响应里。
- `action` 取 `write` / `revert`；`result` 取 `success` / `failure` / `uncertain`；`error_code` 与 2.3 的失败码一致。`uncertain` = 结果不确定（超时、读回读不到），页面显示「结果不确定」，不是失败。
- 读时投影：批次还在 `running` 且没超过 `OMCPA_LENDING_BATCH_TIMEOUT` 的 `attempt` 行显示 `in_progress`（页面轮询不把正在写的那张当失败）；超过时限或读不到批次才是 `failure` + `interrupted`。
- 重试发现现值已是目标时补一条 `success`（`reason` 写「重试时读到已是 X」），不新增 PATCH、不产生 `attempt` 行。
- `old_priority` / `new_priority` 与 2.3 一致：没设为 `null`（CPA 里等价 0），不要用 0 冒充「没设」。
- `display_name` 是页面主名称（与拆借页大字一致），审计里也用它；`name` 是 CPA 文件名。
- 「谁」只有 `source`（自动 / 手动），没有操作人。
- 记录长期保留，与操作审计同口径；不返回凭证密钥、令牌或文件内容。

## 5. 托管

S10 已按本节实现。下面这些名字与取值是定稿：前端按此开发，实现只补充了本节明确写出的字段。

### 5.1 状态对象

```json
{
  "provider": "codex",
  "state": "running",
  "reason_code": "awaiting_next_reading",
  "reason": "",
  "reason_values": {},
  "since_ms": 1795224000000,
  "last_adjustment": {
    "occurred_at_ms": 1795220400000,
    "batch_id": "b9d1f0e0-4f4e-4c0e-9d64-2f5d4f0a6a11",
    "source": "auto",
    "reason": "The recommended order changed",
    "cards": [{"name": "codex-a.json", "old_priority": 0, "new_priority": 10}]
  },
  "next_earliest_ms": 1795222200000,
  "daily_limit_reached": false
}
```

| 字段 | 类型 | 说明 |
|---|---|---|
| `provider` | string | 归一化 provider |
| `state` | string | `not_managed` / `running` / `idle` / `paused` / `failed` |
| `reason_code` | string | 稳定枚举，见 5.2 |
| `reason` | string | 可展示的补充说明；不用它做判断 |
| `reason_values` | object | 翻译原因需要的数字：`card_name`、`auth_index`、`current_priority`、`last_set_priority`、`target_priority`、`daily_count`、`daily_limit`、`error_code`；没有的字段省略 |
| `since_ms` | int64 | 进入当前状态的时刻 |
| `last_adjustment` | object \| null | 最近一次自动或手动调节；含 `batch_id`、`source`（`manual` / `auto`）、`reason` 与逐张 `cards`；没有为 `null` |
| `next_earliest_ms` | int64 \| null | 下次最早可能调节的时刻，只是**下界**：取「上次调节时间 + 同池最小间隔」与「现在 + 一个读数间隔」中较晚的那个；没有上次调节时只取后者。待命 / 暂停 / 出错时为 `null` |
| `daily_limit_reached` | bool | 是否已到每卡每日上限 |

`state` 与 PRD 6.4 的四种状态一一对应：`running` 托管中、`idle` 托管中 · 待命、`paused` 已暂停、`failed` 已暂停 · 出错；`not_managed` 表示没加入。

**待命只在「现在没有可用的建议」时用**（暂无建议、读数过期、刚回满读数还没更新、只剩一张能比），原因码 `no_advice` / `reading_stale` / `pool_too_small`。有可用建议、只是在等下一次读数确认（`awaiting_next_reading`）、同池间隔未到（`pool_interval`）、写入繁忙稍后再试（`write_busy`）时是 `running`，原因码照留，状态条的「下次最早」说明还要等多久。一个供应商有多个池时，**至少一个池有可用建议**就是 `running`，所有池都没有才是 `idle`。

### 5.2 原因码

`not_managed`、`no_advice`、`reading_stale`、`pool_too_small`、`awaiting_next_reading`、`pool_interval`、`write_busy`、`manual_priority_change`、`operator_paused`、`operator_pause_all`、`master_switch_off`、`write_failed`、`daily_limit`、`restart_unverified`、`joined`、`adjusted`。

暂停 / 出错的 `reason_code` 必须是稳定枚举；状态条把 `reason_code` 翻成文案，`reason` 只作补充。

- `daily_limit`：每卡每日上限可配（`OMCPA_LENDING_CARD_DAILY_LIMIT`，0～100），文案里的次数取 `reason_values.daily_count` 与通知事件里的 `daily_count`，上限取 `reason_values.daily_limit` 与通知事件里的 `daily_limit`（暂停那一刻生效的配置值），两个数都不写死默认值。

  没有 `daily_limit`（只可能是本次改动之前存下的暂停，正常路径一定有）时，状态条与飞书都退回不带上限的旧句，不按默认值补数；这条回退是唯一的例外，新增的暂停一律带上限。
- `restart_unverified`：启动时发现上次进程停在一个写到一半的批次上；先暂停，等人核对，不接着写。
- `write_failed` 是唯一的出错原因码，`reason_values.error_code` 是**封闭集合**，区分七种情形（状态条与飞书按它选整句）。循环按逐张结果的状态把引擎的卡级错误码归一成下表的名字：引擎自己的 `cpa_rejected`、`write_unknown`、`identity_changed`、`interrupted` 不会出现在状态条或通知里（HTTP 响应里逐张的 `error_code` 保持引擎原值，见 2.2）。

  | `error_code` | 场景 | 整句 |
  |---|---|---|
  | `gateway_unavailable` | 连不上 CPA、拿不到凭证列表、建不了客户端 | 「连不上 CPA，没有改动任何卡」 |
  | `record_unavailable` | 新旧值记录写不进（引擎的 `ErrorRecordUnavailable`，逐张 `status = record_failed`；与「连不上 CPA」分开归因） | 「记录写不进，没有改动任何卡」 |
  | `unknown` | 逐张结果不确定（PATCH 超时、5xx、连接中途断开、请求被取消，或读回读不到） | 「{卡名} 没读到现在的数字，请到卡详情核对；已自动再试 1 次」；**只有这一句带「已自动再试 1 次」**，且不得写成「没写进去」 |
  | `refused` | CPA 明确拒绝（4xx、被拒） | 「{卡名} 没写进去，CPA 没有接受」 |
  | `readback_mismatch` | PATCH 回成功但读回来仍是旧数字 | 「{卡名} 没写进去，读回来还是旧数字」 |
  | `needs_review` | 有卡已写成或可能已写成，但快照没记上（可能一张都没写成） | 「这批的记录没存全，请到卡详情核对现在的数字」 |
  | `internal_error` | 循环自己出错（panic）后停机 | 「托管停了，没有继续写，请到卡详情核对」 |

  - `gateway_unavailable` / `record_unavailable`：确定没写进去。循环第一次遇到时保留 `running`（原因 `awaiting_next_reading`），下一拍再试一次；再失败才进 `failed` 并发通知。
  - `unknown` / `refused` / `readback_mismatch` / `record_unavailable` 这四类逐张失败都是**再试 1 次后**才暂停；只有结果不确定那一句写出「已自动再试 1 次」，其余三句的结果本来就确定，靠「已暂停」说明 OMC 停了。
  - `unknown` 的重试按第 14 条先读现值：现值已是目标数 → 该卡 `already_applied`，记已生效、不再写；仍是清单上的旧值 → 再写一次；再试仍不确定才进 `failed`。状态条与飞书都不能写「没写进去」。
  - `needs_review` 是批次级、要人核对：暂停并发通知。
  - 同一拍的自动再试只看原先失败的那几张卡：它们在再试结果里是 `applied` 或 `already_applied` 才算再试成功；`skipped_*`、`refused`、`unknown`、`record_failed` 或根本没出现在结果里，一律算再试没成，按原失败码暂停并通知。先写的卡会改变这一组「现在的最大数字」，被拒那张再试时可能被判「不用改」而跳过，这不是成功。
  - 读建议失败（`advice_unavailable`）不算写失败，是「没有可用建议」；`already_applied` 当成功，不占每日额度（那一张没有真的写）。
- `joined`：刚加入托管时的原因。只要这个供应商有可用建议就是 `running`，即使没有要改的卡；没有可用建议才落 `idle`。
- `adjusted`：循环自己写完一批之后的运行中原因。

### 5.3 接口

`GET /management/quota/lending/managed` → `{"providers": [<状态对象>]}`，只列已托管的供应商；没有时 `providers: []`。

`POST /management/quota/lending/managed/providers/{provider}`

```json
{
  "cards": [
    {"pool_id": "codex:pro", "auth_index": "codex-a", "name": "codex-a.json", "current_priority": 0, "target_priority": 10}
  ]
}
```

- 加入托管一定**先配好**，没有「不先配」的开关：`cards` 是确认单上的清单，先按 2.1 的形状写这个供应商下这些卡，**清单上的每一张都必须是 `applied` 或 `already_applied` 才开启托管**。批次级 `success` 不够，批次级 `needs_review` 同样不够（那批可能已把数字写进 CPA，但记录证明不了，要人核对）：被写前核对跳过（`skipped_*`）、`refused`、`readback_mismatch`、`unknown`、`record_failed`、`not_attempted` 都算没配上，不开启，已写的保留可撤回，返回 `applies` 结果。清单交给引擎，引擎对着当场重算的建议逐张核对，对不上的卡按 2.3 跳过，不按清单以外自己重算。
- 准入只按 AC-39 判资格，不看这一拍有没有可比读数：没有池、或所有卡都只是缺长窗口（刷新也补不回来）才 400 `lending_provider_not_manageable`。符合资格、只是读数暂时不可比（暂无建议、读数过期、只剩一张能比）的供应商**可以加入**：空确认单时不写任何卡，`managed.state` 直接是 `idle`，原因码复用循环的判定（`no_advice` / `reading_stale` / `pool_too_small`），不填「下次最早」（没有排期）；下一个循环拍会照常把它算成同一状态。有可用建议且没有要改的卡时是 `running`，不受影响。
- `cards` 与 `/apply` 同形，可以包含多个池的卡；每个池分别成批。空清单表示按当场建议写入全部「要改」的卡。
- 响应：`{"managed": <状态对象>, "applies": [<批次响应>...]}`。一个供应商可能有多个池，所以这里是**列表**：每个实际尝试的池一条，形状与 2.2 的批次响应相同（含 `revert` 与逐张 `display_name`），另带 `pool_id`、`provider`、`source`；没有要配的卡时 `applies: []`。一个池失败就停止后面的池，`managed.state` 保持 `not_managed`，已写的卡保留可撤回。

`DELETE /management/quota/lending/managed/providers/{provider}` → `{"managed": <状态对象>}`；`state` 变 `not_managed`。退出不改已设的数字。

`POST /.../providers/{provider}/pause`、`/resume` → `{"managed": <状态对象>}`；对 `not_managed` 的供应商回答 409 `lending_not_managed`。

`POST /management/quota/lending/managed/pause-all` → `{"providers": [<状态对象>]}`。只把 `running` 与 `idle` 改成 `paused`，原因 `operator_pause_all`；已经 `paused` 或 `failed` 的保持原状态与原因，不重复写暂停记录。

### 5.4 设置

`GET /management/quota/lending/settings`

```json
{"enabled": false, "enabled_source": "web", "web_enabled": false, "notification_level": "all"}
```

`PUT /management/quota/lending/settings`

```json
{"enabled": true, "notification_level": "pause_failure"}
```

| 字段 | 取值 | 说明 |
|---|---|---|
| `enabled` | bool | 网页总开关；上线默认 `false`。关着时服务端拒绝这个功能发起的一切写入，包括撤回（`/apply`、撤回、加入托管、继续托管、后台循环）：HTTP 409 `lending_disabled`；只允许暂停、全部暂停、退出托管、读状态与记录。托管中的供应商进入「已暂停」，原因 `master_switch_off`，循环不写；**已经暂停与出错的供应商保持原状态与原因**，不被盖上、不重复通知。页面上「按推荐配置」「加入托管」不出现，撤回条也不显示。部署侧强关同理 |
| `enabled_source` | `web` / `env_force_on` / `env_force_off` | 部署侧环境值压过网页；强关时网页打不开、托管全部暂停 |
| `web_enabled` | bool | 网页保存的原始值；部署侧强开时 `enabled` 为 true 而它仍是 false，设置页据此显示网页开关的真实状态 |
| `notification_level` | `all` / `pause_failure` | 飞书通知级别；默认 `all` |

总开关关过再打开，托管不自动恢复：被关停的供应商停在 `paused`，原因 `master_switch_off`；本来已暂停与出错的保持原状态与原因。要逐个「继续托管」（PRD AC-45）。页面按当前 `enabled` 决定这条原因显示「总开关已关」还是「总开关关闭过」，不新增字段。

### 5.5 托管通知事件（S10 发、S11 收）

事件的 Go 类型在 `internal/lending/notify.go`，字段名、类型与取值以该文件为准，S10 / S11 不要另定。类型放在 `internal/lending`：`internal/feishu` 依赖它，反过来不依赖，不会形成循环引用。

```go
type NotifyKind string
const (
    NotifyAdjusted NotifyKind = "adjusted" // 托管循环写成了一批
    NotifyPaused   NotifyKind = "paused"   // 供应商进入已暂停，不论原因
    NotifyFailed   NotifyKind = "failed"   // 供应商进入出错：重试后仍写失败
)

type NotifyLevel string
const (
    NotifyLevelAll          NotifyLevel = "all"           // 每次调节、暂停、出错都发
    NotifyLevelPauseFailure NotifyLevel = "pause_failure" // 只发暂停与出错
)

type NotifyCard struct {
    Name        string // 页面主名称
    OldPriority *int   // 没设时为 null
    NewPriority *int
}

type NotifyEvent struct {
    ID             string       // 稳定唯一；接收方按它去重
    Kind           NotifyKind
    Provider       string
    PoolLabels     []string
    OccurredAtMS   int64
    Source         Source       // auto：循环写的；manual：人点的
    ReasonCode     string       // paused / failed 用 5.2 的码；adjusted 可用 joined 一类
    Cards          []NotifyCard
    NextEarliestMS *int64       // 仅 adjusted
    ErrorCode      string       // 仅 failed：最终失败卡的稳定结果码
    Retried        int          // 仅 failed：自动重试次数
    BatchID        string       // adjusted / failed：相关批次
    DailyCount     int          // 仅 paused 的 daily_limit：这张卡今天已经被调节的次数
    DailyLimit     int          // 仅 paused 的 daily_limit：暂停那一刻生效的每卡每日上限
}

type Notifier interface {
    Notify(ctx context.Context, event NotifyEvent) error
}

type NopNotifier struct{} // 默认实现：没有 S11 也能编译、能跑
```

`Cards` 的填法：

| 事件 | `Cards` |
|---|---|
| `adjusted` | 本批实际写进去的卡，按写入顺序；`Old` 是写前值，`New` 是读回值 |
| `paused`，原因 `manual_priority_change` | 被动过的那张卡；`Old` = OMC 上次设的值，`New` = 现在读到的值 |
| `paused`，其它原因 | 空 |
| `failed` | 写失败的那张卡；`Old` = 原值，`New` = 要设成的值 |

发件方（S10）的规则：

1. 只为已托管的供应商发；没托管的绝不发。
2. 只在状态变化时发：每写成一批发一条 `adjusted`，每进入一次 `paused` / `failed` 发一条；同一个状态里循环的每一拍不重复发。
3. `adjusted` 只为循环自己（`source: auto`）写的批次发；操作员按钮产生的写入（按推荐配置、加入托管时先配好、撤回）不发。
4. `paused` 与 `failed` 不论谁引起都发；事件里的 `source` 区分循环与人。
5. 一批写了几张卡之后又失败：先发一条 `adjusted`（实际写成的那几张），再发一条 `failed`。
6. 总开关关掉导致 N 个供应商进入已暂停，就发 N 条 `paused`（每个供应商一条）。
7. `id` 稳定且唯一：`adjusted` 用批次号；`paused` / `failed` 用「种类 + 供应商 + 进入该状态的毫秒时刻」。
8. 在写锁之外调用 `Notify`；`Notify` 返回错误只记日志，不影响循环、不回滚写入。

收件方（S11）：按 `NotifyLevel` 过滤（`pause_failure` 丢掉 `adjusted`）；免打扰攒到早上，同一供应商的多条 `adjusted` 合并，`paused` / `failed` 不合并；按 `ID` 去重，并在供应商仍处于同一状态时对同 `Kind` / `ReasonCode` 兜底去重；中文渲染，卡名用事件里的 `Name`；`Notify` 只入队，发送在后台。
## 6. 服务端校验（写入目标数字的唯一来源）

PM 在派发里补的规则，S8 按此实现：

1. 写入值永远取**服务端在写的那一刻**用同一份建议（`quota.ProjectLendingAdvice`）重算出的 `suggested_priority`；请求里的 `target_priority` 只用来核对。
2. 不一致 → 这张卡 `skipped_advice_changed`，不写；不是 400，因为其余卡可能仍然可写。
3. 池不在重算结果里、卡不在池里、卡不是 `needs_change == true`、`can_edit_priority == false`、`priority_known == false` → 跳过。
4. `current_priority` 必须等于写前读到的网关现值（`null` 按 0）；不同 → `skipped_changed`。
5. 只接受 `pool_id` + `cards[]` 的固定形状；未知字段**拒绝**（400 `invalid_request`）。这条防止前端把任意 CPA 字段带进来。
6. 一次最多 100 张，`auth_index` 不得重复。
7. 建议算法不改：谁排前面、数字怎么定、哪些卡不动仍由 `internal/quota/lending.go` 唯一决定；三处读取（拆借页、OAuth 入口、凭证详情）继续同源。

## 7. 现有响应的增量字段（页面读取不新增请求）

加在 `GET /management/quota` 的 `lending` 与 `GET /management/quota/{authIndex}` 的 `lending` 上。

### 7.1 `lending` 顶层

| 字段 | 类型 | 必有 | 说明 |
|---|---|---|---|
| `write_enabled` | bool | 是（有 `lending` 时） | 两个写入按钮（按推荐配置、加入托管）是否可以出现：网页总开关开着，且部署侧没有强关。**一个总开关管两个按钮**，没有单独的托管开关 |

### 7.2 `lending.pools[]` 增量

| 字段 | 类型 | 必有 | 说明 |
|---|---|---|---|
| `managed_state` | string | 是 | `not_managed` / `running` / `idle` / `paused` / `failed`；该池所在供应商的托管状态 |
| `managed_reason_code` | string | 否 | 暂停 / 出错 / 待命的原因码，见 5.2 |
| `managed_eligible` | bool | 是 | AC-39：该池所在供应商能否加入托管（能否出建议） |
| `managed_eligibility_reason` | string | 否 | 不能托管时的稳定原因：`no_pool`、`no_long_window` |
| `revert_batch_id` | string | 否 | 可以一键撤回的最近一个批次，**手动与自动都算**；它至少有一张快照是 `written` / `uncertain`（`needs_review` 批次里仍是 `pending` 的卡也算），且没有被完整撤回过。供应商是 `running` / `idle` 时省略 |
| `revert_source` | string | 否 | 该批次的来源 `manual` / `auto`；前端据此写「刚刚按推荐配置了 N 张 · 撤回」或「最近一次调节 · 撤回」 |
| `revert_expires_at_ms` | int64 | 否 | 该批次的撤回到期时刻；`revert_batch_id` 有值时才有 |
| `revert_card_count` | int | 否 | 该批次实际写成的张数（批次的 `applied_count`）；`revert_batch_id` 有值且 `applied_count > 0` 时才有，零写成的不确定批次省略、走不带张数的降级句 |
| `revert_available` | bool | 是 | 现在是否可以显示撤回条（有效期内且至少一张可恢复；供应商处于 `running` / `idle` 时一律 false） |

`lending.detail` 里的 `pool` 用同一组字段；没有池时 `pool` 仍为 `null`，不因新字段改变。`running` / `idle` 时托管循环可能正在写，撤回会被 409 `lending_managed_active` 拒绝，所以撤回条不出现；`paused`、`failed`、`not_managed` 才出现。

### 7.3 兼容

- 拆借数据缺失或读取失败：`lending` 整个对象不出现（现有行为），不出现两个按钮、状态条、撤回条（PRD AC-50）。
- 旧网关没有建议数据：`lending` 不出现；页面不出现新元素。
- 网页总开关关着：`write_enabled == false`，前端不显示「按推荐配置」「加入托管」；读取字段仍返回，便于设置页显示。
- 新字段是增量；S8 只实现撤回相关的引擎方法，`write_enabled` / `revert_*` / `managed_*` 由 S10/S11 接到响应上，字段名与取值按本节固定。
- 没有 `managed_enabled`：部署侧强关或网页总开关关着都只体现为 `write_enabled == false`。

## 8. 数据模型（迁移 069 + 070 + 072）

迁移编号分配：**S8 用 `069_*`（初版）与 `072_*`（写入状态与批次结果）；托管用 `070_*`；通知用 `071_*`**，不要互相占用。`072` 是 S8 的修复迁移：SQLite 不能原地扩 CHECK，所以重建批次、快照与调节记录三张表。托管状态表由 S10 在 `070` 里补。

### 8.1 `quota_lending_write_batches`

| 列 | 类型 | 说明 |
|---|---|---|
| `id` | TEXT PK | UUID |
| `pool_id` | TEXT NOT NULL | `provider:plan_type` |
| `provider` | TEXT NOT NULL | 归一化 provider |
| `plan_type` | TEXT NOT NULL | 归一化 plan_type |
| `source` | TEXT NOT NULL | `manual` / `auto` |
| `action` | TEXT NOT NULL | `write` / `revert` |
| `reason` | TEXT NOT NULL | 如「按推荐配置」「撤回」 |
| `result` | TEXT NOT NULL | `running` / `success` / `partial` / `nothing_written` / `interrupted` / `needs_review` |
| `reason_code` | TEXT NOT NULL DEFAULT '' | 批次级原因码 |
| `revert_of_batch_id` | TEXT NOT NULL DEFAULT '' | 撤回批次的来源批次；写批次为空 |
| `requested_count` | INTEGER NOT NULL | 请求卡数 |
| `applied_count` | INTEGER NOT NULL DEFAULT 0 | |
| `failed_count` | INTEGER NOT NULL DEFAULT 0 | |
| `skipped_count` | INTEGER NOT NULL DEFAULT 0 | |
| `not_attempted_count` | INTEGER NOT NULL DEFAULT 0 | |
| `created_at_ms` | INTEGER NOT NULL | 可注入时钟 |
| `completed_at_ms` | INTEGER | |
| `revert_expires_at_ms` | INTEGER NOT NULL DEFAULT 0 | 0 表示不能撤回（如撤回批次） |

索引：`(pool_id, created_at_ms DESC)`、`(created_at_ms DESC)`、`(revert_of_batch_id)`。

### 8.2 `quota_lending_write_snapshots`

| 列 | 类型 | 说明 |
|---|---|---|
| `batch_id` | TEXT NOT NULL | 关联批次 |
| `auth_index` | TEXT NOT NULL | |
| `name` | TEXT NOT NULL | CPA 文件名 |
| `display_name` | TEXT NOT NULL DEFAULT '' | 页面主名称（审计与记录用） |
| `old_priority` | INTEGER | NULL = 写前没有显式优先级（等价 0） |
| `new_priority` | INTEGER NOT NULL | 本批次写进去的值 |
| `write_state` | TEXT NOT NULL DEFAULT `pending` | `pending` = 确定没写；`written` = 读回确认；`uncertain` = PATCH 超时或读回读不到，CPA 可能已写 |
| PRIMARY KEY (`batch_id`, `auth_index`) | | |

快照在第一次 PATCH 之前写入。写成功并读回后置 `written`；PATCH 结果不确定时立刻置 `uncertain`。撤回恢复 `written` 或 `uncertain` 且现值等于 `new_priority` 的卡；`interrupted` / `needs_review` 批次里仍是 `pending` 的卡也按现值判断。

### 8.3 `quota_lending_adjustments`

值级记录，一行 = 一次实际尝试写入的卡；先写 attempt 行，写完补结果。审计与它在同一个事务里写，记不进就不写。重试发现已是目标时直接写一条 `success`（原因「重试时读到已是 X」），没有 attempt 行，也没有 PATCH。

| 列 | 类型 | 说明 |
|---|---|---|
| `id` | INTEGER PK AUTOINCREMENT | 分页游标的一部分 |
| `batch_id` | TEXT NOT NULL | |
| `occurred_at_ms` | INTEGER NOT NULL | 可注入时钟 |
| `completed_at_ms` | INTEGER | |
| `source` | TEXT NOT NULL | `manual` / `auto` |
| `action` | TEXT NOT NULL | `write` / `revert` |
| `pool_id` | TEXT NOT NULL | |
| `provider` | TEXT NOT NULL | |
| `auth_index` | TEXT NOT NULL | |
| `name` | TEXT NOT NULL | |
| `display_name` | TEXT NOT NULL DEFAULT '' | |
| `old_priority` | INTEGER | NULL = 没设 |
| `new_priority` | INTEGER NOT NULL | 目标值 |
| `reason` | TEXT NOT NULL | |
| `result` | TEXT NOT NULL | `attempt` / `success` / `failure` / `uncertain`（`uncertain` = 结果不确定，例如超时；页面显示「结果不确定」，不是失败） |
| `error_code` | TEXT NOT NULL DEFAULT '' | |

索引：`(occurred_at_ms DESC, id DESC)`、`(pool_id, occurred_at_ms DESC)`、`(auth_index, occurred_at_ms DESC)`。

保留：调节记录与操作审计同样长期保留，不做自动清理。

### 8.4 `quota_lending_priority_baseline`

「上次设成几」，供托管判「被动过」。

| 列 | 类型 | 说明 |
|---|---|---|
| `auth_index` | TEXT PK | |
| `name` | TEXT NOT NULL | |
| `provider` | TEXT NOT NULL | |
| `priority` | INTEGER NOT NULL | OMC 最后一次写成的值 |
| `source` | TEXT NOT NULL | `manual` / `auto` |
| `batch_id` | TEXT NOT NULL | |
| `updated_at_ms` | INTEGER NOT NULL | |

每次 OMC 写入（含撤回）成功后 upsert；加入托管时由 S10 用当前值初始化。读取接口在 Go 侧，不直接暴露 SQL。

### 8.5 保留与清理

- 批次 + 快照：撤回有效期（默认 7 天）之后仍保留一段时间供查看，`OMCPA_LENDING_SNAPSHOT_RETENTION` 默认 30 天。清理登记在 `TABLE_LIFECYCLES`（`LifecycleLendingSnapshots`，滚动），由现有小时级维护删除；删除条件是 `MAX(created_at_ms, revert_expires_at_ms)` 已过 `OMCPA_LENDING_SNAPSHOT_RETENTION`，所以绝不会删还在撤回有效期内的批次。没有单独的 prune 调用。
- 调节记录、审计：长期保留；不提供删除接口。
- 基线：每张卡一行，随写入覆盖。

### 8.6 `070` 托管状态（S10）

| 表 | 内容 |
|---|---|
| `quota_lending_managed_providers` | 每个托管供应商一行：`provider` PK、`state`、`reason_code`、`reason`、`reason_values_json`、`since_ms`、`last_adjustment_json`、`next_earliest_ms`、`daily_limit_reached`、`rebaseline`、`updated_at_ms` |
| `quota_lending_managed_pools` | 每个池一行：`pool_id` PK、`provider`、`last_adjustment_at_ms`、`last_batch_id`、`updated_at_ms`；同池间隔取调节记录里最近一次成功写入（手动、自动、撤回都算） |
| `quota_lending_managed_proposals` | 待确认的提议：`pool_id` PK、`provider`、`cards_json`、`confirmed`、`created_at_ms`、`updated_at_ms` |
| `quota_lending_daily_counts` | 每张卡每天被调次数：`(auth_index, day)` PK、`count`、`updated_at_ms` |
| `quota_lending_settings` | 单行 `id = 1`：`web_enabled`（默认 0）、`notification_level`（默认 `all`）、`updated_at_ms` |

`quota_lending_priority_baseline` 属于 069（S8 的引擎写），070 不声明也不改动它。设置表归 S10；S11 通过 `Service.NotifyLevel` 读通知级别，不直接读表。
## 9. 审计

新事件名：

| 事件 | `target_type` / `target_id` | `result` |
|---|---|---|
| `lending.priority_write` | `auth_file` / CPA 文件名 | `attempt` / `success` / `failure` / `uncertain` |
| `lending.priority_revert` | `auth_file` / CPA 文件名 | `attempt` / `success` / `failure` / `uncertain` |
| `lending.batch` | `lending_batch` / 批次 id | 批次结果 |
| `lending.managed.join` / `pause` / `resume` / `exit` / `pause_all` | `provider` / 供应商 | `success` |

`details` 固定字段：

```json
{
  "batch_id": "b9d1f0e0-…",
  "pool_id": "codex:pro",
  "provider": "codex",
  "source": "manual",
  "action": "write",
  "display_name": "ops@acme-labs.example",
  "old_priority": 0,
  "new_priority": 10,
  "reason": "按推荐配置",
  "error_code": "",
  "client_request_id": "…"
}
```

- 卡的主名称用 `display_name`；`target_id` 用 CPA 文件名，与现有 `auth_file.fields_update` 一致。
- `lending.managed.*` 是暂停、继续、退出、全部暂停各写一条的操作审计，`details` 带 `source`（`manual` / `auto`）、`reason_code` 与供应商；它们不进状态条「记录」里的调节记录列表。`lending.managed.pause` 同时记录**自动暂停**（被动过、每日上限、总开关关闭、重启未核实），此时 `source=auto`，有两类写失败时再带 `error_code`；`pause_all` 只为真正改了的供应商各记一条，已暂停与出错的不记。
- 不放凭证密钥、令牌、认证文件内容、请求头或 CPA 响应体；details 走 `security.RedactJSON`，文本走 `security.RedactText`。
- 「记录写不进就不写」对所有实际写入生效：调节记录与审计 attempt 同一事务；失败时这张卡不写。
- HTTP 触发时带 `request_id` / `source_summary`（IP 掩码与精简 UA）；后台循环没有 HTTP 请求时这两项为空。

## 10. 配置与时间接缝

所有示意数都是环境变量；默认值与范围固定如下。写入 `docs/operations.md`。

| 环境变量 | 默认 | 范围 | 用途 |
|---|---|---|---|
| `OMCPA_LENDING_REVERT_RETENTION` | `168h`（7 天） | 1h～720h | 撤回条有效期 |
| `OMCPA_LENDING_SNAPSHOT_RETENTION` | `720h`（30 天） | 24h～8760h | 批次与快照保留；过期后记录还在、不能撤回 |
| `OMCPA_LENDING_POOL_INTERVAL` | `1h` | 1m～24h | 同一个池两次自动调节的最小间隔（S10） |
| `OMCPA_LENDING_CARD_DAILY_LIMIT` | `3` | 0～100（0 = 不限） | 每张卡每天最多被**自动**调节的次数（S10）；人工写入不计 |
| `OMCPA_LENDING_WRITE_RETRY` | `1` | 0～5 | 写失败自动再试次数（S10） |
| `OMCPA_LENDING_LOOP_INTERVAL` | `30s` | 5s～10m | 托管后台循环拍长；测试可缩到秒级 |
| `OMCPA_LENDING_BATCH_TIMEOUT` | `2m` | 30s～10m | 一整批写卡的总时限；只约束写卡，不约束收尾记账。到时限时在途那张 `unknown`、后面 `not_attempted`、批次 `reason_code = batch_timeout`。写卡路由的 HTTP 写期限跟着这个值放宽（加收尾余量），见 2.3 第 13 条 |
| `OMCPA_LENDING_ENABLED` | 未设 | `true` / `false` / 未设 | 部署侧总开关：未设跟随网页；`true` 强开；`false` 强关（S10） |

- 每日上限只统计 `source = 'auto'` 且成功的写入；人工点「按推荐配置」不占托管预算。同池「最近一次调节」则统计**所有**成功写过卡的批次（手动、自动、撤回都算），托管循环据此判断 1 小时间隔，人刚改完不会马上再写。
- 时间一律从可注入的时钟取：引擎的 `Now func() time.Time`，仓储只接收调用方给的毫秒，不自己调 `time.Now()`。
- 引擎不读环境变量；`internal/config` 解析后注入 `lending.Options`，测试直接构造 `Options`。
- HTTP 的超时沿用 `OMCPA_REQUEST_TIMEOUT`；写锁等待沿用现有 5 秒。

## 11. 锁与并发语义

- **总开关先于锁**：`/apply` 与撤回在拿全局写锁和同池守卫之前检查 `Options.Enabled`；关着直接 409 `lending_disabled`，不等待锁、不读、不写。未配置（`nil`）按关处理。HTTP 处理函数在解请求体、查批次之前也先查一次，所以关着时坏请求也是 409。暂停、全部暂停、退出托管与读取不走这个检查。
- **整批持锁**：引擎在预检、逐张写、读回、记录期间一直持有全局 `providerWriteGate` 的许可；不是逐张取放。理由：逐张取放会让别的管理写插进来，且后面的卡拿不到锁时前面的已经写了，违背「写入繁忙时什么都没写」。
- **拿不到锁**：5 秒内拿不到 → HTTP 503 `write_busy`，此时还没读、没建批次、没写 CPA。
- **别的管理写**：批量期间控制台里保存别的设置会等待最多 5 秒，等不到就 503「写入繁忙」；这是 PRD 6.3 已写明的预期行为，不是错误。
- **同池并发**：进程内 `pool_id` 守卫；第二个请求在拿全局锁之前就被拒绝，HTTP 409 `lending_batch_busy`，带第一个批次的 `active_batch_id`。单副本部署下成立；多副本不在本项目边界内（Tier 1：一份数据目录一个副本）。
- **不重入**：已经在批量里的代码不再调用 `gatedProviderListWrite` 或再次 `Acquire`，否则单许可会自我死锁。
- **释放**：`defer` 释放，任何 panic / 提前返回都不得泄漏许可。

## 12. Go 接口骨架（S10 按此编译）

写入引擎在 `internal/lending`（`types.go`、`engine.go`、`notify.go`），下面是公开面。接口以文件为准；S10 只依赖这些类型，不直接写 SQL。

```go
package lending

type Source string
const (
    SourceManual Source = "manual"
    SourceAuto   Source = "auto"
)

type ManagedState string
const (
    ManagedNotManaged ManagedState = "not_managed"
    ManagedRunning    ManagedState = "running"
    ManagedIdle       ManagedState = "idle"
    ManagedPaused     ManagedState = "paused"
    ManagedFailed     ManagedState = "failed"
)

type Options struct {
    RevertRetention   time.Duration
    SnapshotRetention time.Duration
    PoolInterval      time.Duration
    CardDailyLimit    int
    WriteRetry        int
    LoopInterval      time.Duration
    BatchTimeout      time.Duration // 一整批写卡的总时限；0 = 2m
    Enabled           EnabledFunc // nil = 关（上线默认关）；S10 用设置表实现
    Logger            *slog.Logger // nil 用 slog.Default；错误原文进日志，响应只放稳定码
}

// EnabledFunc 报告现在能不能写，以及不能写时的稳定原因码。
type EnabledFunc func(context.Context) (bool, string)

func New(store Store, gate Gate, now func() time.Time, options Options) *Engine
func (e *Engine) Options() Options

func (e *Engine) Apply(ctx context.Context, session Session, request ApplyRequest) (ApplyResult, error)
func (e *Engine) PreviewRevert(ctx context.Context, session Session, batchID string) (RevertPreview, error)
func (e *Engine) Revert(ctx context.Context, session Session, batchID string) (ApplyResult, error)
func (e *Engine) Adjustments(ctx context.Context, query AdjustmentQuery) (AdjustmentPage, error)
func (e *Engine) LatestRevertableBatch(ctx context.Context, poolID string) (*Batch, error)
// 批次与快照的保留由 TABLE_LIFECYCLES 的滚动清理负责，没有引擎侧的 prune 调用。
// RecoverInterrupted 由 S10 在启动流程里调用一次：把上个进程留下的 running 批次
// 收尾成 interrupted，其卡按现值判断能否撤回。
func (e *Engine) RecoverInterrupted(ctx context.Context) (int, error)
// CheckWriteAllowed 供 HTTP 层在解请求体、查批次之前检查总开关。
func (e *Engine) CheckWriteAllowed(ctx context.Context) error

// S10 helpers.
func (e *Engine) LastSet(ctx context.Context, authIndex string) (Baseline, bool, error)
func (e *Engine) LastAdjustmentAt(ctx context.Context, poolID string) (*int64, error)
func (e *Engine) CardAdjustmentCounts(ctx context.Context, authIndexes []string, sinceMS int64) (map[string]int, error)

type Gateway interface {
    AuthFiles(context.Context) (management.AuthFilesResponse, error)
    // SetPriority 只写这一个字段；发给 CPA 的 {name, priority} 由适配器组装。
    SetPriority(ctx context.Context, name string, priority int) error
}
type AdviceFunc func(context.Context) (quota.LendingResult, error)
type Gate interface {
    Acquire(context.Context) error
    Release()
}
type Session struct {
    Gateway      Gateway
    Advice       AdviceFunc
    Audit        AuditMeta
    ManagedState func(context.Context, string) (ManagedState, error) // nil = not managed
}
type AuditMeta struct {
    RequestID       string
    SourceSummary   string
    ClientRequestID string
}

// Snapshot 的 WriteState 是 pending / written / uncertain；uncertain 表示 CPA
// 可能已写。Batch.Result 额外有 interrupted / needs_review。
type Snapshot struct {
    BatchID     string
    AuthIndex   string
    Name        string
    DisplayName string
    OldPriority *int
    NewPriority int
    WriteState  string
}

type Store interface {
    CreateBatch(context.Context, Batch, []Snapshot) error
    CompleteBatch(context.Context, string, BatchSummary, int64) error
    Batch(context.Context, string) (Batch, error)
    Snapshots(context.Context, string) ([]Snapshot, error)
    SetSnapshotWriteState(context.Context, string, string, string) error
    RunningBatches(context.Context) ([]Batch, error)
    InterruptAdjustments(context.Context, string, int64, string) error
    BeginAdjustment(context.Context, Adjustment, AuditMeta) (int64, error)
    RecordSettledAdjustment(context.Context, Adjustment, AuditMeta) error // 重试已生效：一条 success，无 attempt、无 PATCH
    CompleteAdjustment(context.Context, int64, string, string, AuditMeta, int64) error
    LatestRevertableBatch(context.Context, string, int64) (*Batch, error)
    Adjustments(context.Context, AdjustmentQuery) (AdjustmentPage, error)
    UpsertBaseline(context.Context, Baseline) error
    Baseline(context.Context, string) (Baseline, bool, error)
    LastAdjustmentAt(context.Context, string) (*int64, error)
    AdjustmentCounts(context.Context, []string, int64) (map[string]int, error) // 只数 source = 'auto'
}

var (
    ErrWriteBusy         = errors.New("lending write busy")
    ErrPoolBusy          = errors.New("lending batch already running for this pool")
    ErrBatchNotFound     = errors.New("lending batch not found")
    ErrRevertExpired     = errors.New("lending revert expired")
    ErrRevertNotAllowed  = errors.New("lending batch cannot be reverted")
    ErrLendingDisabled   = errors.New("lending is disabled")
    ErrRecordUnavailable = errors.New("lending record unavailable")
    ErrStoreUnavailable  = errors.New("lending store unavailable") // OMC 的库，不是 CPA
    ErrManagedActive     = errors.New("lending managed loop is active; pause it before reverting")
)

type PoolBusyError struct {
    PoolID        string
    ActiveBatchID string
}
```

`SnapshotRetention` 配得比 `RevertRetention` 短时启动会报错。批次与快照的删除由生命周期滚动清理执行（见 8.5），引擎不再提供 `DeleteBatchesBefore` / `PruneBatches`。

HTTP 层把 `ErrWriteBusy` 映射为 503，把 `*PoolBusyError` 映射为 409 `lending_batch_busy`，把 `ErrManagedActive` 映射为 409 `lending_managed_active`，把 `ErrLendingDisabled` 映射为 409 `lending_disabled`，把 `ErrRecordUnavailable` 映射为 500 `lending_record_failed`，把 `ErrStoreUnavailable` 映射为 500 `lending_store_error`。适配器 `internal/api/lending_store.go` 负责把仓储错误包成 `ErrStoreUnavailable`，所以库读失败不会被说成 CPA 出错。

S10 提供 `Session.ManagedState`（`managed.Service.ManagedState`），并由自己的设置表加 `OMCPA_LENDING_ENABLED` 三态实现总开关：`managed.Service.WriteEnabled` 接到引擎的 `Options.Enabled`，加入托管与继续托管用同一个判定，S10 不另写一份。托管通知的 `NotifyKind`、`NotifyLevel`、`NotifyCard`、`NotifyEvent`、`Notifier` 与 `NopNotifier` 见 5.5 与 `internal/lending/notify.go`；S10 发射、S11 接收。
## 13. 验收对照

| PRD | 本契约/实现 |
|---|---|
| AC-31 确认单 | 前端按 2.1 组装；服务端不写直到 `POST /apply` |
| AC-32 写前核对与顺序 | 2.5、6、11 |
| AC-33 结果（v1.0.1） | 2.2、2.3、2.4；逐张三态：`applied`/`already_applied` 已生效、`refused`/`readback_mismatch` 没写进去、`unknown` 结果不确定；`unknown` 也算没成并停止后续卡；重试已等于目标记 `already_applied` |
| AC-34 写完页面 | 前端用响应里的 `new_priority` 更新；不额外读 |
| AC-35 改前快照与撤回 | 3、8.2 |
| AC-36 只写优先级 | 2.5 第 7 条；测试断言 PATCH 体只有 `name`、`priority` |
| AC-37 调节记录 | 4、8.3、9 |
| AC-38 加入托管 | 5.3；先配好全部成功才开启，逐池 `applies[]`，失败保留可撤回 |
| AC-39 可托管判定 | 7.2 `managed_eligible` / `managed_eligibility_reason`；`managed.ProviderEligibility` |
| AC-40 托管状态条 | 5.1、5.2；`reason_values` 提供文案里的数字 |
| AC-41 后台自动调节（D3） | `internal/managed` 循环；提案等下一次读数确认后才写 |
| AC-42 被动过暂停（D4） | 5.2 `manual_priority_change`；`reason_values` 写明现在是几、上次设的几 |
| AC-43 保护线与出错 | `OMCPA_LENDING_POOL_INTERVAL` / `OMCPA_LENDING_CARD_DAILY_LIMIT` / `OMCPA_LENDING_WRITE_RETRY`；`pool_interval`、`daily_limit`、`write_failed` |
| AC-44 退出托管 | 5.3 的 `DELETE`；不写、不改已设数字、不碰撤回条 |
| AC-45 紧急停止与总开关 | 5.4、11；关着时一切写入（含撤回）409 `lending_disabled`，只允许停下来与读取；关过再开不自动恢复 |
| AC-46 通知级别与事件 | 5.5；只有 `all` / `pause_failure`，只影响飞书，不影响页面调节记录 |
| AC-50 降级 | 7.3 |

## 14. 已确认（2026-11-27，PM 代产品定）

1. **撤回条的批次选择**：指向最近一次可撤回批次，**手动与自动都算**；响应给来源（`revert_source`）。该批次里没有任何一张还能恢复（整批撤回过，或现值都已被改）就不显示；7 天内的更早批次在调节记录里仍可查，不再给一键撤回。
2. **跳过的卡是否进调节记录**：不进；写前核对跳过的卡留在批次结果里，批次记录本身可查。AC-37 的「写入」按实际尝试写入理解。
3. **同池 1 小时间隔是否约束手动按钮**：不约束。间隔只写在托管规则里（6.5、AC-41、AC-43）。
4. **每卡每日 3 次上限是否把人工写入算进去**：不算，只统计自动写入，只作托管保护线；同池「最近一次调节」则手动、自动、撤回都算。
5. **「没设」在确认单上的写法**：显示 0（AC-20：没设按 0 显示，不另写字）；接口仍用 `current_priority: null` 表示没设。
6. **撤回后基线**：撤回成功后把「上次设成几」更新为恢复值（见 3.3），托管继续时从现在的数字重新算。

契约与最终代码不一致时以代码为准，并在提交前回头改这份契约，保证 S10/S11 按它写不会落空。
