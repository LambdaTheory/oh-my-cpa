# T8-S35 复核：P3 repository 读取（用量、TPS、用得少原料）

基线：`2c6eac9f`。被核提交：`3fa7093d`（读取器 `internal/repository/advice_usage.go`）、`04e56135`（测试 `advice_usage_test.go`）。
派发来源：works 2026-11-27#T8-S35。
结论：**2 条范围内要修（1 中、1 低）、3 条范围外观察。** 只读、时间窗全由调用方传入、无全表扫、未归类过滤与 anthropic→claude 别名、测试覆盖、边界不越界都成立，七项门禁全过；要修的两条都在「来源取错」上：`已停用` 取的是 OMC 托管开关而不是凭证的停用标记，`冷却中` 把「错误推送表在」当成「推送连上了」。

---

## 一、门禁（实跑，docker `golang:1.27.1`，`GOPROXY=off`、`--network none`、只读挂载、`ASSISTANT_NO_SEND=1`）

本机没有 `go`，按仓库既有配方在容器里跑：

| 项 | 命令 | 结果 |
|---|---|---|
| 仓库包全测 | `go test -count=1 ./internal/repository/` | `ok … 266.409s` |
| 五条本次测试（按名） | `go test -count=1 -v -run 'TestAdviceUsage\|TestAdviceTPS\|TestAdviceCard' ./internal/repository/` | 5 个 `--- PASS`，`ok … 4.154s`（空读、按卡卡模型桶聚合+窗口边界、未归类混入、TPS 标志、低用标志、断更 vs 无读数） |
| 计划 P3 纯函数 | `go test -count=1 ./internal/advice/` | `ok … 0.009s` |
| 格式 | `gofmt -l internal/repository/advice_usage.go internal/repository/advice_usage_test.go` | 无输出（已格式化） |
| 静态 | `go vet ./internal/repository/` | 无输出 |
| 编译 | `go build ./...` | 无输出、`rc=0` |

按名输出（`-v` 实跑）：
```
--- PASS: TestAdviceUsageEmptyReadsAreNotErrors
--- PASS: TestAdviceUsageAggregatesByCardModelAndBucket
--- PASS: TestAdviceUsageKeepsUnclassifiedProviderOutOfAClass
--- PASS: TestAdviceTPSSamplesKeepTheFlagsTheFilterNeeds
--- PASS: TestAdviceCardEvidenceCollectsLowUseFlags
--- PASS: TestAdviceCardEvidenceSeparatesStaleFromMissing
```

---

## 二、逐项结论（对应任务说明第 1～7 条）

### 1. 只读：通过
`advice_usage.go` 里没有任何写表、没有网关/上游调用、没有 http 客户端。
- 写操作：`grep -nE '\.Exec\(|INSERT |UPDATE |DELETE |CREATE |DROP |REPLACE ' internal/repository/advice_usage.go` 零命中。
- 时钟/网络：`grep -n 'time\.Now\|net/http\|http\.\|httpClient' internal/repository/advice_usage.go` 只命中第 250 行一句注释「It is an argument, not time.Now」。
- 导入只有 `context / database/sql / errors / fmt / sort / strings` 与 `internal/advice`（第 3–12 行），没有任何网络包。
- 依赖的读取函数都是纯读：`QueryUsageFacts`（`usage_facts.go:448`）、`BatchCorrelatedCooldowns`（`quota.go:252`）内只有 `SELECT`；后者文件名是 `quota.go` 但被读的 `BatchCorrelatedCooldowns` 不带 `time.Now`（`quota.go` 唯一一处 `time.Now` 在第 53 行、属于写快照的 `SaveQuotaSnapshot`，不在本读取路径上）。

### 2. 时间窗全由调用方传入：通过
三个查询结构体的 `FromMS/ToMS`、TPS 的 `FromMS/ToMS`、冷却的 `NowMS` 都是调用方字段（第 35–41、151–152、249–251 行），读取器本身不取当前时间。固定假时间实跑：`TestAdviceUsageAggregatesByCardModelAndBucket` 用 `2026-09-01` 的固定基准时间断言桶边界（第 106–116 行），`TestAdviceCardEvidenceCollectsLowUseFlags` 用固定的 `nowMS = baseMS + 2*DayBucketMS`（第 262 行）判冷却，均过。
- 注：`QueryUsageFacts` 内部会调 `LifecycleHorizonMS`（`usage_facts.go:962`），它只读 `data_lifecycle_state` 的 `horizon_ms`，不取当前时间，不违反「窗口由调用方定」。

### 3. 性能：通过（无全表扫）
用 `sqlite3` 把仓库全部 68 个 `migrations/*.sql` 真建了一个库，对三条查询跑 `EXPLAIN QUERY PLAN`：

```
# TPS 与尝试证据（usage_events，advice_usage.go:190-194 / 399-413）
SEARCH usage_events USING INDEX idx_usage_events_auth_time (auth_index=? AND timestamp_ms>? AND timestamp_ms<?)
# 尝试证据带 GROUP BY
… idx_usage_events_auth_time (auth_index=? AND timestamp_ms>? AND timestamp_ms<?) + USE TEMP B-TREE FOR GROUP BY
# 额度观测（quota_observations，advice_usage.go:351-356）
SEARCH quota_observations USING INDEX idx_quota_observations_credential (auth_index=?)
# 冷却批读（error_events，quota.go:281）
SEARCH error_events USING INDEX idx_error_events_auth_time (auth_index=?)
```

全是 `SEARCH … USING INDEX`，没有 `SCAN`。`INDEXED BY` 用的索引都在迁移里真实存在：`idx_usage_events_auth_time`（`002_usage_ingest.sql:82`，`064` 重建于第 98 行）、`idx_quota_observations_credential`（`041:35`）。`usage_events` 这部分经 `QueryUsageFacts` 的 facts+records 联合语句（`usage_facts.go:567-677`），其中对 `usage_events` 的两条臂也各带 `INDEXED BY idx_usage_events_instance_time` / `idx_usage_events_instance_id`，EXPLAIN 同为 `SEARCH … USING INDEX`。
- 一条观察（非缺陷）：`quota_observations` 那条只吃到 `auth_index` 一个前缀列，`observed_at_ms` 不参与索引查找、窗口过滤靠扫描该凭证的行；索引第三列是 `window_kind` 不是 `observed_at_ms`。单卡行数很小（观测留 365 天、按窗口），可接受，见观察 O-1。

### 4. 归类过滤：通过
未归类 provider 的用量、TPS、尝试数都不计入，anthropic 正常折算进 claude。
- 每行先 `advice.ClassifyProvider(provider) != query.Class → continue`（用量第 109、TPS 第 206、观测第 369、尝试第 424 行）。
- 别名：`ClassifyProvider` 的别名表把 `anthropic→claude`（`classify.go` providerAliases）。
- 实测：`TestAdviceUsageKeepsUnclassifiedProviderOutOfAClass`（第 151–212 行）用插件 provider `some-plugin` 混入 `plugin-1` 凭证，断言用量点数里没有 `plugin-1`、primary 请求总数只要 codex+claude 两条、TPS 样本 2 条、尝试数 `plugin-1=0` 而 `codex-1=1`、`claude-1=1`（anthropic 别名计入）。全过。

### 5. 测试覆盖：通过（抽查 3 条）
- **空数据返回空而非错误的非空切片**：`TestAdviceUsageEmptyReadsAreNotErrors`（第 48–101 行）断言 `points` 非 nil 且长度 0（第 60 行）、`samples` 非 nil 且长度 0（第 68 行）、无凭证时 evidence 是空 map（第 97–100 行）。读取器确实返回 `[]AdviceUsagePoint{}`（第 77 行）等非 nil 空值。
- **部分断更卡 `NewestObservedAtMS=0`**：`TestAdviceCardEvidenceSeparatesStaleFromMissing`（第 339–368 行）——断更卡的唯一读数在窗口前，断言窗口内 `NewestObservedAtMS=0` 且 `Observations` 为空，新鲜卡带时间戳。对。
- **TPS 经 `advice.SummarizeTPS` 后 20 有效样本**：`TestAdviceTPSSamplesKeepTheFlagsTheFilterNeeds`（第 214–256 行）插入 20 条正常、1 条失败(429)、1 条预热(generate=0)、1 条零输出，断言原始样本 23 条，喂 `SummarizeTPS` 后可用样本 = 20、`IsShown` 为真、TPS = 100。与 `SummarizeTPS`（`tps.go:114`）和 `MinTPSSamples=20`（`limits.go:69`）口径一致，对。
- **未归类混入**：同第 4 条，`TestAdviceUsageKeepsUnclassifiedProviderOutOfAClass` 覆盖。

### 6. 边界：通过（未越界）
读取器只交原料，不塞周期切分/窗口策略：
- `AdviceCardEvidence` 明确「stops short of AssessLowUse」，把「读数历史→两个周期末百分比」留给上层（第 256–259 行注释）。
- `AdviceUsageQuery.BucketMS` 由调用方选、读取器只照做（第 38–41 行）；周期折算（月 30/周 7）、高峰取 6 周期在 `advice/limits.go` 与 P3 纯函数，不在读取器。
- 计划把周期策略归 P6/P7（`impl-plan.md` 第 557、569 行），读取器没有把 `AssessLowUse`/`Need` 的判定搬进来。符合。

### 7. 门禁：通过（见第一节）

---

## 三、范围内要修

### P3-1（中）｜`已停用` 取的是 OMC 托管开关 `state='disabled'`，不是 PRD 5.15 规定的凭证停用标记

- 位置：`internal/repository/advice_usage.go:455-474`（`adviceDisabledEvidence`），取值 `SELECT is_adopted, state FROM account_automation_accounts WHERE auth_index = ?`，判据 `state == "disabled"`（第 473 行）。
- 方案原文：PRD 5.15「已停用」的「靠什么数据」一栏写的是「**凭证发现记录**里最近一次同步的停用状态」，v0.7 changelog（`prd.md` 第 779 行）也写明「停用标记的出处改成凭证发现记录（5.15）」。凭证发现记录是 `discovered_resources.details_json` 里的 `Disabled`（解析见 `internal/repository/feishu_report.go:272-280`，`ListFeishuCredentialMetadata` / `ListCredentialMetadataForTypes`），不是托管开关表。
- 为什么是错的、且会判反：
  1. 托管 `state='disabled'` 是 OMC 自己**主动**停用（`automation/service.go:643` 先把 CPA 凭证真的禁掉 `SetDisabled(...true)`，再 `RecordAutomationDisable` 写 `state='disabled'`）。
  2. 而 PRD 这个原因项要识别的是「凭证被停用」，包括**运维在 CPA 侧手工停用**的卡——这种卡在 OMC 托管表里根本没有 `state='disabled'`，甚至在托管判定里会落成 `monitoring`/`externally_disabled`（`automation/policy.go:205-207`）；托管没开启（默认关）时这整张表可能压根没这行。
  3. 更糟的是 OMC 自己停用后调度器**每一轮会重算 state**：`Decide` 见 `credential.Disabled==true` 就走恢复分支返回 `StateMonitoring`/`StateWaiting`（`policy.go:167-172`、`decideRecovery`），`applyMonitor` 用 `RecordAutomationMonitoring` 把 state 改写成 `monitoring`/`waiting`（`service.go:626-638`）。也就是说「这张卡现在被停用」这一事实，在托管表里下一次扫描后就不再是 `disabled` 了。用 `state=='disabled'` 判停用，既漏掉手工停用，又会把 OMC 停用过的卡在下一轮后判回「未停用」。
- 影响：AC-57 的「已停用」是 5.15 次序里的**第一项**——排它错，后面「没额度/冷却/失败/没被轮到/没调用」全跟着错；且违反「没额度、已停用、冷却中、调用失败不能叫额度有余」的硬约束，可能把一张真停用的卡写成「没被轮到（额度有余）」。
- 建议：`adviceDisabledEvidence` 改读凭证发现记录（复用 `ListCredentialMetadataForTypes` 或直接查 `discovered_resources` 解析 `details_json` 的 `Disabled`），`IsDisabledObserved` 用「该凭证在发现记录里有行且同步过」判定；托管 `state` 不该作为停用来源。可保留 `is_adopted` 只用于「读数/数据是否观察到」的其它判断，不用于停用。凭证发现记录确实持久化了 `Disabled`：`UpsertDiscoveredResource`（`repository.go:151-153`）经 `sanitizeResourceDetails` 保留 `Disabled`（`repository.go:447`）后写进 `details_json`，读回见 `feishu_report.go:270-277`，所以这条修法有现成数据可用。
- 复现：造一张 `discovered_resources.details_json = {"disabled":true}`、但 `account_automation_accounts` 无行（未托管）的凭证 → 现读 `IsDisabledObserved=false`（第 465 行 `ErrNoRows` 直接返回未观察），上层只能写「判断不了」，与 PRD 期望的「已停用」相反。

### P3-2（低）｜`冷却中` 把「错误推送表在」当成「推送连上了」，违反 PRD 5.15「推送没连上 → 判断不了」

- 位置：`internal/repository/advice_usage.go:281-283`（`IsCooldownObserved` 注释「always true」）与第 339-341 行（无条件 `card.IsCooldownObserved = true`）。
- 方案原文：PRD 5.15「冷却中」的数据保留栏写「推送只在 OMC 连着时才有」，「判断不了」常见原因里直接列了「**错误推送没连上**」。`advice/lowuse.go:37-40` 的 `LowUseEvidence.IsCooldownObserved` 注释也写着「The push only exists while OMC is connected, so an unread push must not be read as 'no cooldown'」。而读取器把 `IsCooldownObserved` 硬置 `true`。
- 为什么是错的：`error_events` 是 CPA 的 errors 通道推来的、best-effort（`002_usage_ingest.sql` 注释；`runner.go:584`「nothing is retained while we are disconnected」）。当 errors 通道没打开（`CollectErrors=false`）或断线时，表里不会有该卡的 `quota_exceeded` 行，但读取器仍声称「冷却已观察、没在冷却」——于是 `AssessLowUse` 会越过「冷却中」继续往下判（`lowuse.go:132-138`），把一张可能正在冷却的卡判成「没被轮到/没调用」，而不是 PRD 要求的「判断不了」。
- 现实触发面：`CollectErrors` 默认可开，但 errors 通道打开失败时只 `Debug` 降级（`runner.go:585-590`），没有任何持久化的「推送是否连着」信号被写下来——也就是说读取器光看 `error_events` 无法区分「没错误」与「推送没连上」。
- 建议：`IsCooldownObserved` 不应恒真；需要依据「errors 通道这一刻是否连着」或「最近一次成功收错误事件的时间」来判。若本轮没有这样的持久信号（见观察 O-2），至少在注释和上层把这件事说清楚，别把「表在」等同「连着」；这一条属低，因为 `CollectErrors` 默认开、多数部署能连上，但它与 PRD 明文冲突、且会让低用卡的「冷却中」漏判。
- 复现：`CollectErrors=false` 或故意断 errors 通道跑一天，某卡其实在冷却 → `IsCooling=false`、`IsCooldownObserved=true`，`AssessLowUse` 落到后续原因而非「判断不了」。

---

## 四、范围外观察（只记录，不要求改）

- **O-1｜`quota_observations` 读窗口只吃到索引首列**：第 351-356 行的窗口过滤 `observed_at_ms >= ? AND <= ?` 不参与 `idx_quota_observations_credential(auth_index, window_kind, observed_at_ms)` 的查找（第三列被 `window_kind` 占了），EXPLAIN 显示只按 `auth_index` 定位。单卡观测行数小，暂不构成问题；若将来单卡观测量变大，可考虑加 `(auth_index, observed_at_ms)` 复合索引，归 P6/P7 做性能时再看。
- **O-2｜没有持久化的「errors 通道连着」信号**：全仓没有把 errors 通道连通状态落库的地方（`grep` `errors.*connected`/`push_connected` 零命中；`runner.go` 只在打开失败时 `Debug`）。这是 P3-2 的上游根因，但它本身是采集侧的能力缺口，不属本读取提交的范围。
- **O-3｜`instance_id` 只 `QueryUsageFacts` 带、其余三处不带**：`QueryAdviceUsage` 传了 `InstanceID`（第 83 行），但 TPS 样本（第 190-194 行）、额度观测（第 351-356 行）、尝试证据（第 399-413 行）、停用/冷却读都没有 `instance_id` 过滤。目前 OMC 只有一个 `default` 实例（`app.go:897` 写死 `ID:"default"`，仓库里没有建多实例的入口），所以现在正确；若将来多实例，这三处会跨实例读。记录备查，不属本包。

---

## 五、未能核实的缺口

- 没有真实生产库可对照（约束不许碰真实库），性能结论基于「按迁移自建的空库 + EXPLAIN」，没在真实数据量上测过冷/热耗时；索引命中方向是确定的，耗时未测。
- 未与上层 P3/P6/P7 的调用方联调——目前仓库里 `QueryAdviceUsage/QueryAdviceTPSSamples/QueryAdviceCardEvidence` 还没有调用方（`grep` 零命中），只验了读取器本体的输出形态，没验「喂进 `AssessLowUse`/`Need` 后整条链路」。
