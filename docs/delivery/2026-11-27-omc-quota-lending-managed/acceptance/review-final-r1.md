---
type: acceptance
slug: 2026-11-27-omc-quota-lending-managed
status: fixed-reviewed
updated: 2026-11-30
summary: "T7-S29 独立增量复审（最终集成树 56e078be）：逐条复核 S23 后端 G1～G11/O2/O5/O7/O8/W1/W2 与 S16 前端 F-1～F-16，并对关键保护跑「改坏就红」的突变；只审查，不改代码。范围内要修 1 条（S29-1 每日上限整句），已由 S32（32426eba）修复，复核通过（见 4.5）；观察 V1（状态条有卡名、飞书无卡名）经 PM 裁定为已知观察、不修"
---

# T7-S29 独立增量复审（最终集成树）

## 0. 结论

**结论：本轮「范围内要修」1 条（低，**PM 已裁定要修**），没有高危；其余逐条核过，修好了。**
**本复审收口为「待修复」：S29-1 交另派开发修复，修完后需复审复核（判据见第 4.4 节）；本报告本轮判定不回改，复核结论另提提交。**
**（状态已前进：S32 `32426eba` 修复后经复核通過，见第 4.5 节；观察 V1 经 PM 裁定为已知观察、不修。S29-1 现已收口。）**

- 复审对象：集成分支 `Newoahil/11-30-t7-s11-claude`（从 `Newoahil/11-30-t7-s2-codex` 切出），实测 HEAD **`56e078bef7263e7fda1fc6e75c7f5c7eb8ff1e36`**（与任务书预期一致）。工作区干净，未改任何代码、测试、PRD、用例；只在 git 忽略的 `tmp-s29/` 留一份门禁日志，复制 `node_modules` 进工作区（git 忽略）。
- 规范：PRD **v1.0.5**（`Newoahil/11-30-t7-s9-claude` 的 `d9b1a69d`，用 `git show` 读，未 checkout）；用例 `6283e490` 的 `cases.md`；决策记录两份全文已读。
- 逐条复核的方法与证据：见第 2、3 节。**关键保护都做了「改坏就红」的突变**（不是只有「有人写了」）：`extendLendingWriteDeadline` 去掉 → R-5 接口测试挂掉（连接 `EOF`，**不是编译失败**）；C2 再试结算门 `retrySettled` 短路 → 两条「被跳过必须暂停」测试变红、对照组「applied 仍继续」保持绿；G7 join 忽略可用建议 → `TestJoinWithoutUsableAdviceStillStartsIdle` 红；G1 引擎结算不写基线 → `TestManagedRetryAlreadyAppliedRecordsTheBaseline` 红；G1 join 的 `already_applied` 不进「已写」集 → `TestJoinKeepsTheBaselineOfAnAlreadyAppliedCard` 红；F-16 双击守卫去掉 → 「一次双击只发一个加入请求」红（`called 2 times`）。
- 自跑门禁（离线、只读挂载、钉版 `golang:1.27.1`）：`internal/lending`/`managed`/`feishu`/`app`/`config` 五包全绿；`internal/api` 整包 **ok（250.1s，exit 0）**；`go vet ./...` exit 0；`gofmt -l cmd internal` 只有 **4 个基线文件**（与既有基线逐字一致）。前端 `lending-managed-copy`/`join`/`records` 三文件 **32/32 通过**。

### 0.1 要修的一条

| # | 严重度 | 问题 | 归属 | 详见 |
|---|---|---|---|---|
| S29-1 | 低（**PM 已裁定：要修，按 PRD v1.0.5 补齐；待开发修**） | 每日上限的暂停原因整句**写不全**：现行飞书与状态条只写「{卡名} 今天已被调节 {次数} 次，到了上限」，缺 PRD v1.0.5 明确要求的**上限值**「{上限}」与尾句 **「，明天再调」**（PRD 6.1 用语对照、6.5 每日上限、AC-43 三处都写成「…到了上限 {上限}，明天再调」，且注明「上限是配置值，不写死」）。上一轮 G9 只把写死的「3 次」改成了真实次数，没补上限值与尾句；而现有飞书测试正按缺上限的旧写法钉死。 | 后端飞书 + 前端状态条 | 第 2 节、第 4 节 |

> 这条是「规范明写、实现没写全、测试按缺上限的旧写法钉死」这一种。按 PRD v1.0.5 第 154 行补充表第 ⑩ 条「每日上限文案写实际次数与上限、取配置值」判为范围内要修。**PM 2026-11-30 已裁定：要修（低），按 PRD 原文补齐，不降级成观察；修法与约束见第 4 节。** 本会话是验收/复审角色（派发写死「只当裁判，不改业务代码/测试」），所以这一条由开发修复，不在本会话改；修好后由复审复核并在此行标注提交号。

### 0.2 范围外观察（只记录，不要求本次改）

| # | 观察 |
|---|---|
| O-1 | `records` 记录行的 `new_priority ?? '—'`（`LendingManagedRecords.tsx`）保留「—」给「写没成、没有读回的新数字」，与 PRD「— 只留给读不到」一致，不是 F-5 残留。对照旧数字 `old_priority ?? 0` 已按 PRD 写 0。 |
| O-2 | `managedCopy.ts` 的 `write_failed_card_anonymous` 中文用「有卡没写进去，读回来还是旧数字」，与 f14 审查里「兜底句不带类别」的意图有细微差别：它是「读回不一致」这一类的无卡名版，语义正确；仅是句首「有卡」略泛，PM 在统一下文案时可一并看。 |
| O-3 | 引擎 `recordSettlements` 的基线补写只在 `internal/api` 的集成测试里被钉住，`internal/lending` 自身套件对它不敏感（我实测把结算基线值改成 0，`./internal/lending` 仍全绿）。行为正确、有上层的钉子；但引擎套件单独跑时看不出这条保护，只记录。 |
| O-4 | 建议排序方向（按回满时间 vs 先耗尽临期余量）是已记录的已知冲突，**本次不评判**，只核「实现与现行 PRD 一致、内部自洽」：`lendingAssignBoard` 现行按 `ResetAtMS` 降序、只往下压、每档差 10，与 HEAD 树里的 `prd.md` 以及 v1.0.5 §4.4 一致。 |
| O-5 | R-5 的「普通路由保留写期限」测试用 DTO 级 `quotaDeadlineRecorder` 直接调 handler，证明了「普通 handler 不调 `SetWriteDeadline`」；正向的「批次路由在预算跑完仍能送回逐张结果」用了真实服务器（`startDashboardTestServerWithWriteTimeout`）。两条合起来覆盖得够；缺的是「普通路由在真实 `http.Server` 30s 期限下不被截断」的集成级钉子，属测试完备度，不影响正确性。 |
| O-6 | 每日上限暂停时，状态条带卡名、飞书事件不带（`pauseEventCards` 只对 `manual_priority_change` 带卡），两处句子都含上限值与「，明天再调」。PM 2026-11-30 裁定：不修、按现状发布，记为已知观察（详见 4.5 V1）。 |

## 1. 复审对象、依据与方法

- **树**：HEAD `56e078be`。这是 `b92194cd`（S19 `2884e8d1` + S28 `181c9eb0` 两批修复合入）之后，再补合 R-5（`8806280e`）、S28 逻辑合同同步（`264b016e`），以及随后三笔只动文档/探针/前端测试的提交（`5c6a23d2` configure-first 清单、`060b8121` 记录含撤回行、`56e078be` check:ui 裁定）。**关键：`4852fd5f…HEAD` 没有改任何 `.go`、`web/src/`、`cmd/`**（`git diff --stat` 只有 `integration-r2.md`、两个探针 `.mjs`、一个前端测试 `.tsx`），所以 `4852fd5f` 的门禁结果覆盖 HEAD 的 Go 树。
- **对上一轮门禁的再利用**：S23 报告在 `b4d28101` 已跑过 `internal/api`（212.8s）与 `internal/repository`（171.6s）；集成 r2 §8.3/§8.5 在 `4852fd5f` 再跑了 `internal/api`（231.6s）。我在 HEAD 又独立跑了 `internal/api` 得 ok（250.1s），与之一致。
- **标准**：PRD v1.0.5（`d9b1a69d`）；契约 `contract.md` 仅参照，冲突以 PRD 为准。决策记录《自动再试采用保守暂停》《额度配平以先耗尽临近重置余量为目标》已读全文。
- **方法**：自己读被审代码与 diff（不转述），关键处做行为/突变核验；重命令用 `golang:1.27.1`、`--network none`、`--cpus=6`、`GOPROXY=off`、`TZ=UTC`、容器名 `heavy-s29`，工作区**只读挂载**；突变在独立副本 `E:/works/omc-s29-mut` 或在本工作区做「先备份→改→跑→还原」（F-16 的后端库链接问题，见第 2 块），结束后工作区 `git status` 干净、无残留标记。前端用现成 vitest 配置，不开 Vite/Chromium。
- **没有**连真实 CPA、没有发真飞书、没有碰线上与真实账号；全部假数据。

## 2. 逐条复核：后端（S23 的 G1～G11、O2/O5/O7/O8、W1/W2、C1/C2、R-5）

「修好」= 行为对、有钉子（突变变红或被明确断言）；「部分」= 修了但没达到「真修好」；「通过（无需改）」= 当场核过。

| ID | 结果 | 一手证据 |
|---|---|---|
| **G1** `already_applied` 更新基线 | **修好** | 引擎 `recordSettlements`（`internal/lending/engine.go`）记结算行的同时对每张 `already_applied` 卡 `UpsertBaseline(Priority: target)`；join（`internal/managed/join.go`）的「已写」集 `written` 现在收 `CardApplied, CardAlreadyApplied`，adoption 循环因此不拿加入前的旧值覆盖它。集成测试 `TestManagedRetryAlreadyAppliedRecordsTheBaseline`（`internal/api/managed_lending_engine_test.go`，PATCH 落地、两次读回失败 → `unknown` → 过一轮再试读回已是目标 → 基线 `-10`）；单元 `TestJoinKeepsTheBaselineOfAnAlreadyAppliedCard`。**突变**：把引擎结算的 `Priority: target` 改成 `0` → `TestManagedRetryAlreadyAppliedRecordsTheBaseline` 报 `baseline after already_applied = 0, want -10` 红；把 join 的 `written` 集去掉 `CardAlreadyApplied` → `TestJoinKeepsTheBaselineOfAnAlreadyAppliedCard` 报 `Priority:0` 红。（`./internal/lending` 单独对引擎那处不敏感，见 O-3；行为仍被顶层钉住。） |
| **G7** 符合资格但读数暂不可比 → `idle`、不写、无下次最早 | **修好** | join 结尾 `if !hasUsableAdvice(pools) { state.State = StateIdle; state.ReasonCode = noAdviceReason(pools) }`，且 `idle` 分支不调 `nextEarliestMS`（故 `NextEarliestMS` 为 nil）。`TestJoinWithoutUsableAdviceStillStartsIdle`（`internal/managed/service_test.go`）；无池/全缺长窗仍由更早的 `ProviderEligibility` 拒（`TestJoinRejectsUnmanageableProviders`）；陈旧非空确认单不开启（`TestJoinWithAConfirmedSheetDoesNotStartWhenAdviceExpired`，断言 `StateNotManaged` 且仓储无托管行）；review 批次不开启（`TestJoinDoesNotStartOnAReviewBatch`）。**突变**：`if false && !hasUsableAdvice(pools)` → 落 `running/joined`，`TestJoinWithoutUsableAdviceStillStartsIdle` 红。 |
| **C2 + N1130-05** 再试只看 `applied`/`already_applied`，被跳过保留原失败并暂停；明确成功仍继续 | **修好** | `writePool`（`internal/managed/pass.go`）在 `attempt > 0` 时 `if !retrySettled(card.Status) { continue }`，`retrySettled` 只认 `CardApplied`/`CardAlreadyApplied`；最终按原失败码走 `failLocked` 暂停并通知。三条测试：`TestExchangeRetrySkippedCardStillPauses`（被 `skipped` → `failed/write_failed`，`ErrorCode=refused`，有 `NotifyFailed`）、`TestExchangeRetrySkippedUnknownCardStillPauses`（被跳过 + `unknown` → `failed`，`ErrorCode=unknown`）、对照组 `TestExchangeRetryAppliedStillContinues`。**突变**：把门短路成 `if attempt > 0 && false && !retrySettled(...)` → 两条「必须暂停」红、对照组保持绿。**有几处负面读法一并核过**：被拒、`unknown`、`record_failed`、`not_attempted` 都进 `failed` 集合；「没出现在再试结果里」经 `retryableCards` 仍留在 `remaining`，下一拍仍尝试或按原状态落失败；「记录写不进」是循环级 `lastErr` 分支，同样 1 次重试后 `writeFailure` 暂停。 |
| **C1** Claude 空 kind 候选窗口进建议 | **修好** | `lendingBoard`（`internal/quota/lending.go`）改用独立的 `found bool` 当「是否已有板」哨兵，不再拿空串 `bestKind == ""` 当「没找到」；Claude 适配器只设窗口 ID、`Kind` 恒空，现能成板。`TestLendingClaudeWeeklyWindowsFormABoard`、`TestLendingClaudePicksTheLowestStandardWeeklyWindow`、`TestLendingClaudeFiveHourWindowStaysOffTheBoard`。 |
| **G12 / R-1** 超时/5xx/断连/取消后读回旧值仍 `unknown`（非 `refused`），快照 `uncertain`，可撤回；显式 4xx 仍 `refused` | **修好** | `writeCards` 对非确定性 PATCH 失败先 `recordSnapshot(SnapshotUncertain)` 再读回现值：读回等于目标 → `applied`+`SnapshotWritten`；否则（旧值/第三方值/无应答）→ `CardUnknown`+`ErrorWriteUnknown`，不写「没有接受」。`definitePatchRefusal` 只把非 408 的 4xx 与 dial 失败当确定拒绝。表驱动 `TestApplyAmbiguousPatchErrorsWithOldValueStayUnknown`（timeout/5xx/连接断/取消 四例都断言 `unknown`、`NewPriority` 为读数、消息含「请到卡详情核对」且不含「没有接受」、批次 `nothing_written/unknown`、快照 `uncertain`、可撤回）；对照 `TestApplyHTTP4xxIsRefusedEvenWhenTheReadbackIsUnavailable`（422 → `refused`、快照 `pending`）。 |
| **R-5** apply/revert/join 三条长写路由写期限 = 批次预算 + 30s；其余路由服务默认；客户端取消仍立即停；回归测试靠去掉扩展变红、非编译失败 | **修好** | `extendLendingWriteDeadline`（`internal/api/quota_lending_write.go`）`budget + lendingWriteGrace(30s)`，只在 `postQuotaLendingApply`、`postQuotaLendingRevert`、`postManagedLendingJoin` 三处调用。正向 `TestLendingApplySendsTheCardOutcomesWhenTheBatchBudgetRunsOut`（测试服务器 `writeTimeout=1s`、批次预算 3s：去掉扩展会被连接截断）；`TestOrdinaryRoutesKeepTheirWriteDeadline`（普通 handler 不动期限）；`TestLendingApplyKeepsClientCancellation`（客户端取消仍立即返回、批次不继续写）。**突变**：删 `_ = http.NewResponseController(writer).SetWriteDeadline(...)` 一行 → 正向测试报 `Post ...: EOF`（3.24s）**因连接被截断而红，不是编译失败**，证明钉子有效。 |
| **G9** 每日上限文案取真实次数 | **部分（见 S29-1）** | `pauseReason`（`internal/feishu/lending_card.go`）与前端 `quota.lending.managed.reason.daily_limit_card` 都已改为用真实 `daily_count`（`NotifyEvent.DailyCount` 由 `pauseLocked` 透传），不再写死 3。**但**上限值 `{上限}` 与「，明天再调」仍未补，见 S29-1/第 4 节。 |
| **G4** `internal_error` 用「托管停了，没有继续写」整句 | **修好** | 飞书 `internalErrorText = "托管停了，没有继续写，请到卡详情核对"`，`failureLines` 对 `internal_error` 单独走这句（批次级、不断言没写）；前端 `managedReasonText` 对 `error_code=internal_error` 走 `reason.write_failed_internal`（中文同句、英文对应），不再回退后端英文 `reason`。 |
| **G5** 记录建不出来归 `record_unavailable`，不归 `gateway_unavailable` | **修好** | `writePool` 的 `lastErr` 分支用 `errors.Is(lastErr, lending.ErrRecordUnavailable)` 归 `record_unavailable`（引擎 `CreateBatch` 失败包成 `ErrRecordUnavailable`）。`pass_test.go` 的 G5 测试（writer 返回 `ErrRecordUnavailable` → 归 `record_unavailable`）。 |
| **G6** join 的 `counts` 与引擎同口径 | **修好** | `WriteResult.Counts()`（`internal/managed/managed.go`）按引擎口径：`applied`/`already_applied`→applied，`refused`/`readback_mismatch`/`record_failed`/`unknown`→failed，三种 `skipped_*`→skipped，`not_attempted`→not_attempted；join 直接用 `apply.Counts = result.Counts()`。 |
| **G8** 不认识的卡状态 fail closed | **修好** | `writePool` 对 `!isKnownCardStatus(card.Status)` 归 `CardUnknown`，进失败分支暂停。`TestAnUnknownCardStatusIsTreatedAsUnknown`（writer 回 `"teleported"` → `failed`，`ErrorCode=unknown`，通知同码）。 |
| **G2** needs_review 批次里 `pending` 快照可撤回 | **修好** | `applyPoolRevert`（`internal/api/management_quota_lending_managed.go`）对 `needs_review` 批次把 `SnapshotPending` 也当「可能已写」候选，再用现值判断；`applied_count==0` 时不输出 `revert_card_count`。`TestRevertBarOffersANeedsReviewBatchWithAPendingSnapshot`（SQL 触发器挡住快照状态 → 批次 `needs_review`、卡 `unknown`、`applied_count=0`、页面 `revert_available=true`、`revert_card_count` 省略）。 |
| **G3** join 看批次级 `needs_review` | **修好** | join 的 `if result.Busy || result.Result == WriteNeedsReview || !allCardsSettled(result.Cards)` → `allSuccess=false`，逐张全 `applied` 也不开启。`TestJoinDoesNotStartOnAReviewBatch`。 |
| **G10** 六处行为钉子 | **修好（补齐）** | `internal/managed/g10_fixes_test.go`：`TestJoinWritesTheConfirmedSheetOnly`（按确认单写、`callCount==1`、卡与目标对）、`TestNeedsReviewIsNotRetriedAutomatically`（写 1 次后暂停，后续拍不再调）、`TestJoinDoesNotSpendTheDailyCap`、`TestNotifierErrorDoesNotStopTheLoop`（通知出错循环照走）；`internal/app/app_run_managed_test.go` 的 `TestRunReconcilesTheManagedLoop`（真实 `Run` 启动循环做启动对账）。 |
| **G11** 「欠一次再试」标记过期 | **修好** | 没有尝试写入的一拍让再试标记过期（`pass.go`）；`TestWriteFailureRetryFlagExpiresAcrossIdlePasses`（静几拍后再失败仍得一次再试）。 |
| **O2** 多池「下次最早」把没调过的池按「现在 + 读数间隔」计入 | **修好** | 提交 `d5376234`；`nextEarliestMS` 对没调过的池按现在参与取最小。PRD v1.0.5 第 ③ 条「取各池下界最小值、没调过的池不跳过」已据此写定。 |
| **O5** 写入窗口读建议失败落 `idle/no_advice` | **修好** | 提交 `38094eb0`；`writePool` 的读建议失败分支落 `idle/no_advice`。PRD v1.0.5 第 ④ 条据此写定。 |
| **O7** 契约 5.2 的 `unknown` 整句按 PRD 订正 | **修好（文档）** | 提交 `a061f63c`，契约改成 PRD 的「{卡名} 没读到现在的数字，请到卡详情核对；已自动再试 1 次」。 |
| **O8** 「最后一次快照为准」与「按卡下标」两个性质加钉子 | **修好（测试）** | 提交 `70c35a1e`，`internal/lending` 补两条测试钉住这两条性质。 |
| **W1** 飞书失败发送等可观测尝试信号（去固定等待） | **修好（测试）** | 提交 `50fdd4b5`，`lending_notify_test.go` 改为等 `waitFor` 失败发送被记录、断言仍 `pending` 带错误。 |
| **W2** 等循环真跑过一拍再取消（去固定等待） | **修好（测试）** | 提交 `291f6756`，`TestManagerStopsWithItsContext` 在 advice 回调发信号、等第一拍再 cancel；固定等待从 1 处降为 0。 |

## 3. 逐条复核：前端（S16 的 F-1～F-16、T-1/T-2/T-4、O-1/O-2/O-4、`264b016e`）

「修好」= 行为对、有测试钉住；「部分」见具体说明。前端单元/组件测试在本工作区用现成 vitest 配置跑（`web/node_modules` 由离线 `pnpm install` 在本工作区重建，依赖一致）。

| ID | 结果 | 一手证据 |
|---|---|---|
| **F-1** 加入托管请求体不带 `configure_first`、每张卡带 `pool_id` | **修好** | `LendingManagedJoinRequest`（`web/src/api/lendingManaged.ts`）只有 `cards`；`collectJoinCards`（`web/src/pages/quota/managed/managedCopy.ts`）每张生成 `{pool_id, auth_index, name, current_priority, target_priority}`；全仓 `grep configure_first web/src` **0 处**。组件测试 `carries only cards, each naming its pool and the numbers the sheet showed`。 |
| **F-2** 暂无建议的池也有按钮与状态条 | **修好** | `NoAdvicePool`（`web/src/pages/quota/LendingAdviceView.tsx`）现在接收并渲染 `poolHeaderActions`/`poolStatusBar`（调用点 794 行传参，组件 535/537 行渲染），与原 `PoolBlock` 一致；撤回条也接上。组件 `lending-managed-status`（19 用例）与 `lending-advice` 本树通过。 |
| **F-3** 用 `display_name` 不用 CPA 文件名 | **修好** | 结果行、撤回确认单、加入结果页、状态条「最近一次」用 `display_name`（`managedCopy.ts` 的 `managedCardLine`/`displayResultName`）。 |
| **F-4 / F-14** 只渲染稳定码固定句，不拼后端英文、不虚构结果类、兜底不带类别 | **修好** | `managedReasonText`（`managedCopy.ts`）按 `reason_code` + `reason_values.error_code` 选固定 key：`write_failed` 下分 `unknown`/`refused`/`readback_mismatch`/`internal_error`，各含卡名版与匿名版（`write_failed_uncertain_anonymous` 等，**已核 i18n 键都存在**）；不认识的值落到 `reason.write_failed`（不带类别），**从不显示后端 `reason` 自由文本**。`internal_error` 有专句 `write_failed_internal`（状态条）与飞书同句，符合 S23 9.6 判断。组件测试 `lending-managed-copy`/`status` 覆盖。 |
| **F-5** 已知没设的原值显示 0，读不到才「—」 | **修好** | 旧数字一律 `old_priority ?? 0` / `oldPriority ?? 0`（`LendingManagedRecords.tsx`、`managedCopy.ts` 的 `managedCardLineText`）；新数字 `new_priority ?? '—'` 只留给「读不到/写没成没有读回值」。`current_priority: card.priority ?? 0`。 |
| **F-6** 加入结果页复用五类按钮 | **修好** | `LendingManagedJoinDialog` 结果块用应用结果页的 `retryableCards`/`retryEntry` 与撤回入口；组件测试 `offers the apply actions and retries through the apply interface`、`offers all three next steps when no card was confirmed and the response carries a revert`。 |
| **F-7** 撤回条 0 张走降级句 | **修好** | `LendingRevertBar`（`apply/LendingRevertDialog.tsx`）`count != null && count > 0` 才写「刚刚按推荐配置了 N 张」，否则 `bar_plain`「刚刚按推荐配置 · 撤回」；`handleApplied` 不把 0 存进 `revertCounts`（后端 `applied_count==0` 时本就不输出该字段，见 G2）。 |
| **F-8** 记录里包含撤回 | **修好** | 去掉了 `action === 'write'` 过滤，撤回行来源「手动」、原因「撤回」，每条一个 `data-lending-managed-record`。集成 §8.7 把 `check:ui` 两场景的记录数从「=3」改成「>=3 且含撤回行」，`lists every write including a revert, and says an uncertain attempt is uncertain`（`lending-managed-records`）本树通过。 |
| **F-9** 通用失败提示不断言「什么都没写」 | **修好** | `apply.error.network`/`apply.error.unknown` 改为「没能确认结果，请刷新后到卡详情核对」/「The result could not be confirmed; refresh and check the credential detail」，不再断言什么都没写。 |
| **F-10** 在途记录行有状态字 | **修好** | 类型与 `RESULT_KEYS` 补 `in_progress`，行显示进行中状态。 |
| **F-11** 确认单「随时能做」补「暂停之后」 | **修好** | `anytime_body` = 「暂停，或退出托管；暂停之后撤回最近一次调节；看它调过什么。」（PRD 6.4）。 |
| **F-12** 清理孤儿键与样式类 | **修好** | 删除无人引用的 `records_title` 键与六个孤儿样式类。 |
| **F-13** 文档副本同步 | **修好** | `181c9eb0` 补托管界面实现说明；契约/prd 副本问题由合并取终稿解决。 |
| **F-15** settings 探针等开关翻过来再断言 | **修好** | `8e1398d2` 改 `check:ui` settings 探针为等 `aria-checked` 翻转（集成 §8 与 S16 §7.3）。 |
| **F-16** 同一帧与在途双击都被挡住 | **修好** | `LendingManagedJoinDialog` 用 `isJoiningRef`（ref 而非 `isPending`：两击可在首次 render 完成前落地），`join()` 先 `if (isJoiningRef.current) return`；按钮 `loading`/`disabled` 同 `mutation.isPending`。组件测试 `sends one join request when the confirm button is double-clicked`（同帧两击 → `joinMock` 只 1 次）。**突变**：删 `if (isJoiningRef.current) return` → 该测试报 `called 2 times, want 1` 红。 |
| **T-1** 撤回条何时画 | **修好** | `19b97725` 钉住 `running`/`idle` 不出、`revert_available` 为假不出。 |
| **T-2** 总开关关时出错态重试/撤回上次调节 | **修好** | `019cb663` 钉状态条动作（PM 判定以 PRD AC-45 为准，见 S16 9.2 问题 12）。 |
| **T-4** needs-review 标题与无开关时的加入控件 | **修好** | `6a8e4fd5` 钉住。 |
| **O-1 / O-2** 状态条 Hooks 顺序、删走不到的 `needs_review` 分支 | **修好** | `7c99e481`/`bc8f8875` 把 `useMutation` 移到条件返回之前；删死分支。 |
| **O-4** 再删控件已说清的字 | **修好** | `f38be18b`/`bc432647` 删失败页尾「这次什么都没写」、待命举例、记录「原因：」前缀（保留 PRD 明写要留的五个成功提示）。 |
| **`264b016e`** 逻辑套件按 4 参/稳定码合同同步 + `priority_known` 守卫 | **修好（含 PM 裁定的测试更新）** | `264b016e` 给 `collectJoinCards` 加 `priority_known` 守卫：**读不到现在数字的卡不进加入清单**（PM 裁定 PRD v1.0.5）；集成 §8.5 报的陈旧组件断言已在 `5c6a23d2` 改为「读不到的卡不出现、正文无 `{}`」并加一条正向「已知优先级的卡列出 `A 现在 0 → 设成 10`」。本树 `lending-managed-copy` `6/6` 通过（见门禁）。 |

## 4. S29-1 的具体证据与 PM 裁定（每日上限整句）

**PM 裁定（2026-11-30）**：判**要修（低）**，按 PRD v1.0.5 原文补齐，不降级成观察。

### 4.1 一手证据（现行实现按缺上限的旧句钉死）

- **后端飞书** `pauseReason`（`internal/feishu/lending_card.go`）对 `daily_limit` 只写次数、不含上限值、不含「，明天再调」：
  - `event.DailyCount > 0` 且有卡名 → `「{名}」今天已被调节 {n} 次，到了上限`
  - 有次数无卡名 → `今天已被调节 {n} 次，到了上限`
  - 没次数 → `到了每张卡每天的上限`
- **前端状态条** `quota.lending.managed.reason.daily_limit_card`（`web/src/i18n/index.tsx`）= `{name} 今天已被调节 {count} 次，到了上限，明天再调`——有「，明天再调」，但**同样没有上限值**。
- **测试把旧句钉死**：`internal/feishu/lending_notify_test.go`
  - `assertCardContains(..., "「卡 A」今天已被调节 7 次，到了上限")`
  - `pauseReason(...) != "「卡 A」今天已被调节 7 次，到了上限"`（600～606 行）
  - `findCardText(t, env, "原因：今天已被调节 3 次，到了上限")`（342 行）
  
  上述断言都不含上限值，所以把上限补进句子会让它们失败——这正是「旧写法被钉死」。
- **PRD v1.0.5 原文**：6.1 用语对照、6.5「每日上限」、AC-43 三处都写「{卡名} 今天已被调节 {实际次数} 次，到了上限 {上限}，明天再调」，并写明「两个数都取当时的真实值，上限是配置值，不写死」；v1.0.5 补充表第 ⑩ 条「每日上限文案写实际次数与上限、取配置值」。

### 4.2 关键约束：上限值是**后端没有**的数据

- `managed.ReasonValues`（`internal/managed/managed.go`）只有 `DailyCount int`，**没有上限字段**。
- API DTO `managedReasonValuesDTO`（`internal/api/management_quota_lending_managed.go`）只有 `DailyCount int json:"daily_count,omitempty"`。
- `lending.NotifyEvent`（`internal/lending/notify.go`）只有 `DailyCount`，没有上限。
- 上限来自 `managed.Options.CardDailyLimit`（`managed.go`，默认 3、可配 0～100），在 `dailyLimitReached`/`pauseLocked`（`internal/managed/pass.go`、`service.go`）处可达 `s.options.CardDailyLimit`，但**没有随事件或 reason_values 带出**。

### 4.3 PM 给的修法（交开发执行，本会话不改）

1. **后端补值**：`managed.ReasonValues` 增 `DailyLimit int`（或 `*int`）；`dailyLimitReached` 命中时把当时生效的配置上限一并写入；`managedReasonValuesDTO` 增 `daily_limit`（`json:"daily_limit,omitempty"`）；`lending.NotifyEvent` 增对应字段并在 `pauseLocked` 透传；状态条走同一份 `ReasonValues` 投影，前端 `managedReasonText` 加参数。
2. **两处句子都补全**：飞书 `pauseReason` 与前端 `daily_limit_card` 改成「…到了上限 {上限}，明天再调」；**带卡名与不带卡名两条都改**；没有上限值时**退回不带上限的旧句、记一条观察**（只可能出现在旧数据，正常路径一定有配置值），不编造数字。
3. **测试**：`lending_notify_test.go` 钉死的旧句改成新句；补一条「上限改成 5 时句子写 5、不是 3」的用例，证明取配置值不是常量；前端 `managedCopy` 对应断言同步。
4. **范围**：不新增暂停原因、不改暂停时机、不改计数口径，只补这一句。

### 4.4 状态与交接

**本复审收口状态：待修复（S29-1 由开发修复后需复审复核）。** 复审对象树保持为 HEAD `56e078be`；开发修复落在后续提交，不影响本报告已记录的判据与门禁基线。

- [x] **已修并通过复核**：S32 提交 `32426eba`（合并 `58cda758`，集成树 `739f0b44`）。逐条判据与证据见 **4.5**（留观察 V1：状态条与飞书无卡名路径不一致，交 PM 定，不阻断）。本会话未改业务代码。
- 修好的**复核判据**（复审另提提交，不改写本报告本轮结论）：
  1. 飞书与状态条**两句都写「{上限}」与「，明天再调」**；
  2. **带卡名与不带卡名两条都改**；
  3. 上限取**配置值**（有「上限改成 5 → 句子写 5」的用例，证明不是常量）；
  4. **没有为通过放宽断言**（旧句改新句是有意收窄，不是删断言或放水）；
  5. 没上限值时**不编造、退回旧句**（只出现在旧数据）；
  6. 不新增暂停原因、不改暂停时机与计数口径。
- 开发会话建议：提交说明带 `refs works 2026-11-27#T7-S29-1`，改完只跑受影响包（`internal/managed`、`internal/feishu`、`internal/api`）与前端逻辑/组件测试；不推送、不合 dev。
- 复审复核时：在本行勾选并把修复提交号写在这里；结论另起一节或另提报告，**不回改**第 0～3 节的本轮判定。

### 4.5 复核：S32 修复（更新 2026-11-30，另提提交）

**结论：S29-1 在 S32 修复上判「通过」（判据 1、3～6 全通过，判据 2 的飞书无卡名版也通过）；观察 V1（状态条有卡名、飞书无卡名）经 PM 裁定为已知观察、不修、不阻断。** 本节只记复核结果，**不回改第 0～3 节本轮的判定**（那是对 `56e078be` 的结论）；S29-1 状态据此从「待修复」更新为「已修并通过复核」。

- **复核对象**：集成分支 `Newoahil/11-30-t7-s2-codex`，HEAD `739f0b44`（合并提交 `58cda758` ← S32 `32426eba` 及其前置 5 个提交）。`git diff 56e078be 739f0b44` 17 个文件，均在 `internal/managed`、`internal/api`、`internal/feishu`、`internal/lending/notify.go`、`web/src/`、`contract.md`、`provenance.json`，无范围外改动。集成工作区在 `739f0b44`，干净。二进制 `tmp/omc-lending-58cda758.exe` 由派发方独立核过 SHA-256（`73969937808CD29092B7260412563A67434979A0D9E015CF94075DDEA8B58672`），本复核未重编、改用源码级测试。
- **跑法**：对集成工作区 `/e/works/Newoahil__oh-my-cpa/11-30-t7-s2-codex`（= `739f0b44`）**只读挂载**跑；`golang:1.27.1`、`--network none`、`--cpus=6`、`GOPROXY=off`、`TZ=UTC`、容器名 `heavy-s29`（起前 `docker ps --filter name=heavy-` 为空）。前端用该工作区现成 `web/vitest.config.ts`。未推送、未合 dev、未在第一方之外改动任何文件。

逐条判据：

| 判据 | 结果 | 证据 |
|---|---|---|
| ①飞书两句含「{上限}」与「，明天再调」 | **通过** | `pauseReason`（`internal/feishu/lending_card.go`）`DailyCount>0 && DailyLimit>0` 时返回「「{名}」今天已被调节 N 次，到了上限 L，明天再调」/「今天已被调节 N 次，到了上限 L，明天再调」。`TestDailyLimitCopyNamesTheConfiguredCap`、`TestLendingPauseCopyCoversEveryReasonCode` 全过。 |
| ①状态条两句含「{上限}」与「，明天再调」 | **通过** | `quota.lending.managed.reason.daily_limit_card` = 「{name} 今天已被调节 {count} 次，到了上限 {limit}，明天再调」；`managedReasonText` 在 `daily_limit` 且 `daily_limit` 存在时走该键。`lending-managed-status` 全文件 **21/21** 通过。 |
| ②带卡名一条改 | **通过** | 飞书卡名版、状态条卡名版均有 `limit` 占位与测试。 |
| ②不带卡名一条改 | **部分（见观察 V1）** | 飞书**无卡名版**已改（`TestLendingPauseCopyCoversEveryReasonCode` 的 `counted` 断言「今天已被调节 5 次，到了上限 5，明天再调」）。**状态条无卡名版**走的是通用键 `reason.daily_limit`「到了每张卡每天的上限」，不带次数/上限/尾句——`managedReasonText` 只在 `card_name != null` 时用带数字句。 |
| ③上限取配置值（「改 5 写 5」用例） | **通过** | `DailyLimit` 由 `s.options.CardDailyLimit` 写入 `ReasonValues`（`pass.go`）→ `NotifyEvent`（`service.go`）→ DTO（`management_quota_lending_managed.go`）；`TestDailyLimitCarriesTheConfiguredCap`（cap=5 → `DailyCount=5, DailyLimit=5`，并核通知事件同值）、前端 `names the cap this deployment configured`（5→5、且不出现「3」）。**突变**：把 `DailyLimit: s.options.CardDailyLimit` 改成常量 `3` → `TestDailyLimitCarriesTheConfiguredCap` 报 `DailyLimit:3` 红，证明取值来自配置而非常量。 |
| ③DTO 白名单放行 `daily_limit`；旧数据省略不发 0 | **通过** | `managedReasonValuesDTO` 增 `DailyLimit int json:"daily_limit,omitempty"`；`TestManagedStatusCarriesTheDailyLimitCap` 核「带 cap 时在线上、缺 cap 时 `daily_limit` 键不出现（不是 0）」。 |
| ④没上限值不编造、退回旧句 | **通过** | 飞书与状态条都有一条「缺 `daily_limit` → 旧句」：飞书 `TestDailyLimitCopyNamesTheConfiguredCap` 的 `legacy` 断言；前端 `keeps the older daily-limit sentence for a pause stored without the cap`。 |
| ⑤没为通过放宽断言 | **通过** | 删掉的断言行全部是**收紧**（旧句「到了上限」→新句「到了上限 N，明天再调」），无 `t.Skip`/`.skip(`/`.only(`/`it.todo` 新增；新增 3 条飞书/前端用例 + 1 条配置值用例。`gofmt -l` 改动的 9 个 Go 文件为空。 |
| ⑥不新增暂停原因、不改时机与计数口径 | **通过** | diff 只补了上限字段与句子；`pauseLocked`/`dailyLimitReached` 的判定与计数逻辑未动（`pass.go` 仅在 `values` 里多带 `DailyLimit`）。契约 5.1/5.2/5.3 与 `NotifyEvent` 同步写明上限值来源与旧数据回退。 |

**观察 V1（已定：不修，记为已知观察，不阻断通过、不进项目待办）。** 生产上 `pauseEventCards`（`internal/managed/service.go`）对 `daily_limit` 返回 `nil`（只对 `manual_priority_change` 带卡），所以**真实**每日上限暂停的飞书事件是「无卡名」→ 飞书发「今天已被调节 5 次，到了上限 5，明天再调」；而状态条同一次暂停因 `reason_values.card_name` 非空，走**卡名版**「{卡} 今天已被调节 5 次，到了上限 5，明天再调」。两者**都含上限值与「，明天再调」**（判据 1、2 均满足），差别仅在**有没有卡名**。**PM 裁定（2026-11-30）：不修、按现状发布。** 理由：①差在有没有卡名、不在「有没有上限值和尾句」，PRD 要的信息都在；②状态条知道是哪张卡、飞书事件没带卡，是两条通道掌握的信息不同而非写法不同；让 `pauseEventCards` 对 `daily_limit` 也带卡会改动「通知里点名哪张卡」的既有口径，超出 S29-1 范围；③反方向（状态条无卡名时塞数字）没有对应场景（真实暂停总有卡名）。因此记为已知观察，列入完成汇报的「范围外观察」，不进项目待办、无需谁修。

> 由于本节复核对象是 `739f0b44` 而非第 1 节记录的 `56e078be`，第 5 节的门禁计时与第 6 节的突变是 `56e078be` 的基线；本轮 S32 的 `internal/managed`/`lending`/`feishu` 全绿、`internal/api` 整包（集成 §10.2，191.6s）与 `lending-managed-status` 21/21、目标 api 用例均通过，见上表与集成 §10。

## 5. 自跑门禁（HEAD `56e078be`）

Go 全在容器 `golang:1.27.1`、`--network none`、`--cpus=6`、`GOPROXY=off`、`TZ=UTC`、工作区**只读挂载**；重命令容器名 `heavy-s29`。前端用现成 `web/vitest.config.ts`。

| 门禁 | 结果 | 备注 |
|---|---|---|
| `go test -count=1 ./internal/lending ./internal/managed ./internal/feishu ./internal/app ./internal/config` | **全绿**（lending 0.068s、managed 0.037s、feishu 20.3s、app 9.8s、config 0.05s） | 与 S23 基线一致 |
| `go test -count=1 ./internal/api` | **ok，250.1s，exit 0** | 整包；与集成 r2 §8.5 的 231.6s 同量级 |
| `go vet ./...` | exit 0 | |
| `gofmt -l cmd internal` | 4 个**基线**文件（`cmd/oh-my-cpa/main.go`、`internal/automation/lifecycle_test.go`、`internal/fontasset/fontasset_test.go`、`internal/release/stargazers_test.go`） | 与既有基线一致，本需求 0 新增 |
| 前端 `vitest run lending-managed-copy / join / records` | **32/32 通过**（3 文件） | copy 6、join、records 含 F-16 与 configure-first 新用例 |

- **基线红不重复计**：Windows 无 go、symlink/tar、旧 2026-11-12 文档 9+22、四条 gofmt、时区相关 `internal/quota`（`TestParsePluginQuotaWindowsOllamaCookie`，`TZ=UTC` 绿）——这些是已记录的基线红，本次不复跑整轮 `check:ui`/`test:self`（在 `4852fd5f…HEAD` 未动 Go/前端源码的前提下，其结论仍成立），也不计为新问题。
- **`check:ui` 两条探针改动**（§8.7）属自验，不作产品证据，只在观察里记一句。

## 6. 突变核验（「改坏就红」，编译失败不算）

| 保护 | 改法 | 结果 | 说明 |
|---|---|---|---|
| R-5 三条长写路由的写期限 | 删 `_ = http.NewResponseController(writer).SetWriteDeadline(budget+grace)` | `TestLendingApplySendsTheCardOutcomesWhenTheBatchBudgetRunsOut` 报 `Post ...: EOF`（3.24s）**因连接截断而红** | 不是编译失败，证明钉子有效 |
| C2 交换批次再试结算 | `retrySettled` 门短路为 `attempt>0 && false && !retrySettled` | `TestExchangeRetrySkippedCardStillPauses`、`...SkippedUnknownCardStillPauses` 红；对照组 `...AppliedStillContinues` 绿 | 门位置正确 |
| G7 join 落 idle | `if false && !hasUsableAdvice(pools)` | `TestJoinWithoutUsableAdviceStillStartsIdle` 红（落 `running/joined`） | |
| G1 引擎结算写基线 | 结算 `UpsertBaseline` 的 `Priority: target` 改 `0` | `TestManagedRetryAlreadyAppliedRecordsTheBaseline` 红（`baseline = 0, want -10`） | `./internal/lending` 单独不敏感（见 O-3） |
| G1 join 的 `already_applied` 进「已写」集 | `written` 集去掉 `CardAlreadyApplied` | `TestJoinKeepsTheBaselineOfAnAlreadyAppliedCard` 红（`Priority:0`） | |
| F-16 双击守卫 | 删 `if (isJoiningRef.current) return` | `sends one join request when the confirm button is double-clicked` 红（`called 2 times`） | |

突变在独立副本 `E:/works/omc-s29-mut` 或本工作区「先备份→改→跑→还原」进行，结束后工作区 `git status` 干净、`web/src` 无残留标记、HEAD 仍为 `56e078be`。

## 7. 没核实 / 没覆盖

- **没有连真实 CPA、没有发真飞书、没有在飞书客户端看卡片渲染**；PATCH 超时/落地/读回丢失、记录写不进、快照写不进都用假 CPA + SQL 触发器模拟。
- **没有整轮跑 `check:ui --all`（88 场景）、`test:self`、`verify:full/e2e/race`**：在 `4852fd5f…HEAD` 只动文档/探针/前端测试的前提下，这些的既有结论成立；我独立跑了 Go 五包 + `internal/api` 整包 + `go vet` + 前端受影响 3 文件。
- **没有真做界面截图真点**：前端改动用组件测试与源码核对覆盖，未起 Vite/Chromium；`check:ui` 的探针改动按简报不作产品证据。
- **没有跑 `internal/repository` 整包**（S23 已跑 171.6s；本次只读了相关仓储方法如 `LatestRevertableLendingBatch`/`LendingSnapshots`）；没有 `-race`（S23 F11 已跑三包）。
- **并发长跑**：30 秒一拍、每日上限、间隔都用可注入时钟或单拍调用验证，没有长时间无人值守实跑。
- **S29-2 候选现象（已静止太久等确认标记过期）**：我一度怀疑，但读 `processProvider` 的 `saveProposal`/`sameProposal`/`readingsAdvanced` 后**未复现**——无可行建议时走 `idle/none`，不进 proposal 记录，故**不成立、未上报**（列此以免被当成漏项）。
- **S29 的结算基线是否要在引擎套件单独加钉子**：见 O-3，行为有上层钉子，未要求加。

## 8. 环境与清理

- 本会话未改任何业务代码/测试/PRD/用例（仅在 git 忽略的 `tmp-s29/` 留门禁日志；F-16 突变中途改过 `LendingManagedJoinDialog.tsx`，**已还原**，`git status` 干净）。
- 为跑前端测试，在本工作区 `pnpm install --offline` 重建了 `node_modules`（git 忽略）；复制脚本与突变副本 `E:/works/omc-s29-mut` 是工作区外的临时物，可随时删。
- Docker：`heavy-s29` 带 `--rm` 自退；`probe-s23` 等他人容器未动；没有碰任务书指定端口段。未用任何删除类危险命令删工作区文件。
- 没有推送、没有合 dev、没有重写历史。
