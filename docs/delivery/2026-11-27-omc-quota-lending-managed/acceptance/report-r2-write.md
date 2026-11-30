---
type: acceptance
slug: 2026-11-27-omc-quota-lending-managed
status: completed
updated: 2026-11-30
summary: "r2：AC-43 保守再试已同步（2026-11-30 13:35 运营托管授权决定）；第 6 节早期补验 M-61/M-64 通过；第 7 节在最终二进制 58cda758（源码 739f0b44）上复测 R-1～R-5 全部通过、AC-43 隔离单测与三条端到端通过（池间隔 1m 等价缩短，非默认 1h）、S29-1 逐句通过；M-71/M-61/M-64 复用旧证据，界面层、默认 1h 间隔与飞书实发未覆盖。"
---

# 集成测试报告 r2（写入侧）：准备与待跑

## 1. 规范依据与边界

- 新依据：**运营托管授权决定（2026-11-30 13:35，依据 2026-11-26 托管授权）**。产品分支 `Newoahil/11-30-t7-s9-claude` 在 `d9b1a69d` 将保守暂停写入 PRD v1.0.5 的 6.5、AC-43、流程图与第 9 节；仅只读核对，未合产品分支。最终产品收口 HEAD 尚待提供。
- 这是授权范围内的运营决定，**不是新的使用者回复或页面点选**。旧候选读法不追认为已获批；独立复审、最终实测与上线授权仍是分开的事，本轮没有线上操作。
- 自动再试仅在**原失败卡逐张明确 applied / already_applied**时成功；批次级 success、其它卡成功、空清单、原卡缺行或仅重算后的 skipped 都不算。原失败未解决时保留原失败及原因，暂停、通知并提示人工继续。
- 当场重算、原值核对、数字范围、总开关等既有安全保护不放宽；被动过仍按原规则暂停。明确 applied/already_applied 的正常对照必须成功，不能将所有再试改成暂停。
- **限制披露**：交换批次第二张仅临时拒绝一次，也可能因第一张写成使重算结果变化而需要人工继续；不再承诺此场景必然自动恢复。
- 当前仅同步 `cases.md`（第 17.10 节及相关子项）与本准备章节，**新增实测通过数为 0**；没有换二进制、起服务或跑重测试。

## 2. 历史与复测状态分开记录

旧证据以 `report-r1-write.md` 及提交 `c74a0b72` 为准：51 条中通过 39、不通过 10、未测完 2；r1 不因此倒改为通过。下表「新实现」一栏记第 7 节（最终二进制 58cda758）与第 6 节（源码 56e078be）的复测结果，每项写明验到哪一层；修复已接手或只验了接口层，都不等于整条用例通过。

| 范围 | 旧实现 / r1 实测状态 | 新实现复测状态 | 后续必须取的证据 |
|---|---|---|---|
| R-1 / M-70、M-158～M-160、M-162 | 旧实现不通过：不确定结果按读回旧值误判 | **新实现复测通过**（接口层，见 7.1）；界面结果页未重跑 | 字面超时/5xx/断连、停止后续、uncertain 记录、重试/撤回完整链路 |
| R-4 / M-160、M-76 | 旧实现不通过：界面单张重试 null 体 400 | **接口层复测通过**（null 与 0 等价、缺失仍 400）；**真界面仍未测** | 真界面三分支、0/null 原值、结果文字与后续未写卡 |
| R-2 / M-69 | 旧实现不通过：撤回跳过行数字丢失 | **新实现复测通过**（撤回预览接口层）；结果页 DOM 未重测 | 确认单与结果页的当前数一致，未覆盖被改卡 |
| R-3 / M-158、M-161 | 旧实现不通过：K=0 unknown 缺撤回入口 | **新实现复测通过**（响应带 revert、预览 200）；页面按钮显示未测 | 入口与预览/执行均验；已改/未改/被改三类现值 |
| R-5 / HTTP 长批次 | 旧实现不通过：30 秒响应断开；**S19 已接** | **新实现复测通过**：30009 ms 拿到 HTTP 200 与逐张结果 | 真监听器返回逐张结果，核预算和响应余量；不能仅引擎单测 |
| AC-43 / M-101、M-163、M-165 等 | 旧报告按当时规范保留，不重判；本次是规范同步，不是新增旧实现通过 | **隔离单测层 + 端到端复测通过**（7.2 含反向对照；7.2b 三条端到端，池间隔用 1m 等价缩短）；**默认 1h 间隔未实测** | 原失败卡 skipped/缺行仍保留失败；applied 与 already_applied 的明确成功对照；交换第二张临时拒一次的人工继续限制 |
| M-61 | r1 未测完：预测与既有通知为空，不足以覆盖保持 | **第 6 节已补验通过**（源码 56e078be）；最终二进制未重跑 | 纯假数据的非空预测、已有通知、观测及单卡内容的前后三阶段比较 |
| M-64 | r1 未测完：缺已取得建议后凭证列表失败的专门证据 | **第 6 节已补验通过**（HTTP 映射）；**页面映射仍缺** | 准确隔离读取点、错误实现应变红的测试、真实 HTTP 与页面原因映射 |
| 已知 F-1、F-4、F-5 | r1 已记录界面阻塞与显示失败 | **尚未复测** | 界面加入、记录中英原因、没设按 0 显示 |
| M-71 | r1 真等一小时、过期界面探针与生命周期单测已留证 | **复用旧证据**（按派发不重等一小时） | 如相关逻辑未受影响，直接引用原一小时证据，不再多等一小时 |

## 3. 新预期的逐项待跑清单

- **M-101 a/b/c**：交换第二张原失败后，重算 skipped/缺行不清失败、不强发旧目标、不要求再消费故障规则；b 的“一次临时拒绝”不再保证自动恢复。
- **M-101 d/e/f**：零再试配置保持；两次预算分开跳过与隔离层真实三次拒绝；f 在第一张故障且没有成功前缀时，明确再次 applied 后恢复，不能一概暂停。
- **M-163 a/b/c/d**：a 保留已读到目标的 already_applied 正对照并证明实际时序；b/d 区分重算跳过和再次实际失败，保留原不确定/确定分类；c 的原值保护不放宽。
- **M-84、M-85**：失败态保留原原因；人工重试用仍需改的独立对照，不拿人工继续的结果倒认此前自动再试成功；撤回、退出保持既有语义。
- **M-165**：故障撤除仍 skipped/缺行不能成功；明确生效的恢复对照必须留着；读建议失败的既有待命规则不变。
- **M-111、M-116**：只同步再试失败来源与人工处理提示；不改通知合并、免打扰、时区和敏感信息边界；无真实飞书发送。

## 4. 现有补验草稿与执行前置

`68ee9534` 的 `write-suite/r2-gaps.go.txt`、`write-suite/r2-gaps.overlay.json` 已在源码 `56e078be` 上编译并执行，两项结果见第 6 节；只覆盖这两项，仍不算整套 r2 覆盖。

- M-61 草稿使用固定时钟、纯假凭证与 25 条观测、一条历史假通知；先断言预测非空，再比较浏览、手动配置、加入托管后的完整内容。若预测变空或通知被删改必须报红，不能只比空列表或行数。
- M-64 草稿先拿真实建议，再只让后续凭证列表读取失败；必须证明故障命中的是该读取点，而不是建议不可读；断言没有 PATCH、原数字不变，保留 HTTP 的原因类别。页面映射和 Orca 实测证据尚缺，不能转为范围外观察。
- 最终二进制到位、版本/SHA 核清并排到资源空档后才开始；全量/大包 Go、整批浏览器、check:ui 等仍由调度分时，不在文档同步期间启动。
- 界面第二轮**先用 Orca 内置浏览器**；若换 Edge，保存具体失败原因、错误码与实际路径。Chromium 或单测结果不能写成 Orca 已测。

## 5. 本次验证范围

本次只做文档静态检查、编号/总数/非目标 AC 关联不变核对及本地提交；不新增任何实测通过。后续运行证据、二进制身份、逐项判定另追加，不覆盖 r1 或本节的尚未复测状态。

## 6. 早期补验 · 源码 56e078be

本节只记两项 P0 缺口在**源码层**的补验结果，不代替最终二进制上的 r2 全套，也不改变第 2、3 节里其余项目的「尚未复测」。

- 被测树：集成分支 `Newoahil/11-30-t7-s2-codex` 的 `56e078be` 合入本验收分支，合并提交 `cc9b4437`；合并无冲突，`cases.md`、r1 报告与既有套件保持本分支版本，业务代码未改。
- 测试位置：两项均由 `write-suite/r2-gaps.overlay.json` 经 Go overlay 提供给编译器（`internal/api` 包内），工作区磁盘上没有新增业务测试文件；草稿文件 `write-suite/r2-gaps.go.txt` 随本节更新后提交。
- 命令：`go test -count=1 -v -overlay=docs/delivery/2026-11-27-omc-quota-lending-managed/acceptance/write-suite/r2-gaps.overlay.json -run "^TestS18M61NonemptyStateSurvivesLendingWrites$|^TestS18M64RosterReadFailsAfterAdvice$" ./internal/api`。
- 重命令条件：容器 `heavy-s18`、镜像 `golang:1.27.1`、`--cpus=6`、`--network none`、`GOPROXY=off`、只读挂载工作区；起跑前 `docker ps --filter name=heavy-` 为空（另一小队的 `heavy-s29` 已退出）。17:13:28 开始、17:13:37 结束，测试本体 0.512s。
- 日志：`tmp/gotest-S18-r2-gaps.log`（运行日志不进 git）。

| 草稿测试 | 结果 | 证据要点 |
|---|---|---|
| `TestS18M61NonemptyStateSurvivesLendingWrites` | **通过** | 固定应用时钟；两张纯假凭证、codex-a 的 25 条假观测、一条已发送的历史假通知；先硬断言预测非空且 codex-a 为 used=12、有重置时间，再在浏览、手动配置（1 次 PATCH）、加入托管三个检查点比较完整预测、观测全表、通知全表与单卡原字段，三者均未变化。断言失败会直接报红，不依赖行数或空列表。 |
| `TestS18M64RosterReadFailsAfterAdvice` | **通过** | 真实路由、引擎与适配器；武装后第 2 次读 `/v8/management/credentials` 返回 503（第 1 次正常供重算建议），计得 reads=2、failures=1；响应 HTTP 200、`result=nothing_written`、`reason_code=gateway_unavailable`，卡片为 not_attempted（「这次没有写」）；零 PATCH、原数字不变、`quota_lending_adjustments` 零行；解除故障重试只发 1 次 PATCH 并成功。跳过读取保护或错映成建议不可读的实现会在这些断言上变红。 |

### 6.1 只改测试自身的两处修正

1. M-64 首次运行为 `reads=0` 且立刻 409 `lending_disabled`：草稿的 hook 只设置了引擎开关，没有装配托管主开关，handler 在读取凭证列表前就拒绝了。按产品装配方式补 `SetManaged`（存储、写入器、建议、固定时钟与部署开关），断言未动。
2. 同一条的故障命中前置断言补上 reads/failures/状态码/响应体输出；仍是「故障必须命中建议之后的第二次读取」这一条，判据没有放宽。

两项的断言——预测与通知内容保持、错误类别为 `gateway_unavailable`、零 PATCH 与零逐卡记录——均按原草稿执行，没有为通过而调整预期。

### 6.2 仍未覆盖

- 最终二进制到位后仍需在整条写路径上复测，本节不能替代 r2 全套，也不把 M-61、M-64 之外的「尚未复测」改成通过。
- M-64 的页面映射与内置浏览器实测证据仍缺；页面上的原因文案与状态条显示要另取，单测与 HTTP 结果不能写成页面已验。
- 本节两项不涉及 AC-43 的自动再试判据，保守暂停的待跑项不变（第 2、3 节）。

## 7. r2 复测 · 源码 739f0b44 / 二进制 58cda758

本节是最终二进制上的 r2 写入侧复测。旧 r1 结论（`report-r1-write.md`、`c74a0b72`）与第 6 节早期补验都不改，本节只追加。

- 被测二进制：`tmp/omc-lending-58cda758.exe`，65,895,936 字节，SHA-256 `73969937808cd29092b7260412563a67434979a0d9e015cf94075ddea8b58672`（本机复核，与派发值一致）。
- 源码：集成分支 `Newoahil/11-30-t7-s2-codex` 的 `739f0b44`，合入本分支为合并提交 `629f6596`；合并无冲突，业务代码未改。
- 环境：只用假 CPA，端口 18831～18839，每个用例独立数据目录；`TZ=Asia/Shanghai`。
- 重命令：容器 `heavy-s18`、`golang:1.27.1`、`--cpus=6`、`--network none`、`GOPROXY=off`、只读挂载；每次起跑前 `docker ps --filter name=heavy-` 都为空。

### 7.1 逐项判定

| 项 | r1 旧实现 | r2 本次 | 证据 |
|---|---|---|---|
| R-1 结果不确定的分类 | 不通过：超时/5xx 按读回旧值判 refused | **新实现复测通过** | `tmp/r2-probe-uncertain.mjs`：`{nth:1, delayMs:8000}` 与 `{nth:1, respond:{status:502}}` 两种造法都是 HTTP 200 `nothing_written`、该卡 `unknown / write_unknown`、文案「没读到现在的数字，请到卡详情核对」，只发 1 次 PATCH；延迟那条在 60 秒内确实落到 −10，说明「不确定」不是误判 |
| R-2 撤回里被跳过卡的现值 | 不通过：结果页写「被改成了 —」 | **新实现复测通过**（接口层） | 写成功后旁路改卡，撤回预览返回 `current_priority=-10`、`restore_priority=0`、`status=restore`，没有「—」，也不声称覆盖被改的卡 |
| R-3 只有 unknown 的批次也能撤回 | 不通过：K=0 时结果页没有撤回入口 | **新实现复测通过**（接口层） | 一张卡写超时 → HTTP 200 `nothing_written`、`applied=0`、响应带 `revert:{available:true, batch_id, expires_at_ms}`；对同批次调撤回预览 200，得 `already_restored`（卡片未变） |
| R-4 显式 null 原值 | 不通过：界面重试体 null → 400 | **新实现复测通过**（接口层） | 同一状态下分别发一次 `current_priority:null` 与 `current_priority:0`，两次都 HTTP 200、`applied`、各 1 次 PATCH，PATCH 体都是 `{"name":"codex-demo-b.json","priority":-10}`；字段完全缺失仍 400 `invalid_request`，保留「必填」语义 |
| R-5 批次预算耗尽仍有逐张结果 | 不通过：约 30 秒 `UND_ERR_SOCKET`，无逐张 JSON | **新实现复测通过**（接口层） | 预算 30s、`OMCPA_REQUEST_TIMEOUT=45s`、第二张 hang：**30009 ms 拿到 HTTP 200**，`result=partial`、`reason_code=batch_timeout`、`counts={applied:1, failed:1, not_attempted:1}`，逐张 `b=not_attempted / c=unknown(write_unknown) / d=applied` |
| AC-43 保守再试判据 | r1 未按该判据判过 | **新实现复测通过**（隔离单测层 + 端到端，池间隔 1m） | 见 7.2、7.2b |
| S29-1 每日上限整句 | 不属于 r1 五项 | **本次新跑通过**（后端单测 + 前端组件测试） | 见 7.3 |
| M-71 到期与清理 | r1 已真等一小时 | **复用旧证据**，本次未重跑 | r1 报告第 8.1 节；修复不涉及到期逻辑，按派发不再重等 |
| M-61 / M-64 P0 缺口 | r1 未测完 | **复用第 6 节**（源码 56e078be） | 最终二进制到位后未重跑；不写成新通过 |

### 7.2b AC-43 端到端（POOL_INTERVAL=1m 等价缩短，非默认配置）

§7.2 原写「一小时池间隔不可行」，这一半不成立：`OMCPA_LENDING_POOL_INTERVAL` 可配，范围 1m～24h。已在最终二进制上补跑端到端，脚本 `write-suite/r2-ac43-e2e.mjs`（一次跑一条：`node … 1|2|3`）。

**配置与等待，如实标注**

| 项 | 实际值 | 说明 |
|---|---|---|
| `OMCPA_LENDING_POOL_INTERVAL` | **1m** | 配置下限；**不是默认值**，默认 1h。三条结论都在这个值下成立，不能写成默认配置下已验证 |
| `OMCPA_LENDING_LOOP_INTERVAL` | 5s | 同上，短于默认 |
| `OMCPA_LENDING_WRITE_RETRY` | 1 | 与默认一致 |
| 「下一次读数仍成立」 | 每轮把假 CPA 时钟推进 60s 并刷新 | 走 `readingsAdvanced`：只要读数严格更新即确认，没有真等一小时 |
| 单条实际耗时 | 三条各约 77 秒 | 不是一小时 |

四条里没有一条是「真实默认配置下等待一小时」；本节不声称默认配置已验证。

| 场景 | 结果 | 关键断言 |
|---|---|---|
| 1 一次临时拒绝后重试写成 | **通过** | 三次尝试依次 b、b、a：第一次 b 被 422 拒、再试 b 成功、随后 a 写成；b 记录为 `new_priority=-10`；状态停在 `running`（未暂停），最后一条自动调节 `source=auto` 含 b；a=−10、b=−10；12 秒后仍 `running`；**没有发出 failed 通知**（日志无 `feishu lending notification skipped` 的 failed 行） |
| 2 两次都拒绝 | **通过** | 只两次尝试，都在 b；状态 `failed/write_failed`，`error_code=refused`、`card_name=codex-demo-b.json`；a 停在 −10、b 停在 0；**发出 failed 通知事件**（Feishu 未配置，落一条 skipped 日志，未实发）；12 秒后无新增 PATCH |
| 3 交换：第二张只临时拒一次，重算跳过 | **通过** | 两次 PATCH（b 写成、a 被拒），**第三次没有再写**；凭证列表被读 4 次以上 = 第二次 apply 确实执行了、但一张都没写；状态 `failed/write_failed`，`error_code` 仍是 `refused`（原拒因，不是 skip）；`card_name=codex-demo-a.json`，提示人工处理；a 仍 −10、b 仍 −10；没有把 a 记成 applied；发出 failed 通知事件；之后无自动重试 |

场景 3 正是 AC-43 明写的代价项：**交换批次第二张只被临时拒绝一次，重算后变为「不用改」，仍保留原失败并暂停、提示人工继续**，端到端成立。

**仍未覆盖（明写）**

- 默认 `1h` 池间隔下没有实测；本节全部是 1m 等价缩短。若要求默认值证据，需要一次约 1 小时的真实等待。
- 飞书只是「事件已发出」层证据（未配置时落 skipped 日志），**没有真实投递**；消息文案与卡片渲染不归本切片。
- 页面层（状态条文案、按钮）未覆盖。

### 7.2 AC-43：为什么在隔离单测层验

这一节保留隔离层证据（它是最能在错误实现上变红的一层）。原先「一小时池间隔无法在二进制上跑」的说法不成立——池间隔可配到 1m，端到端补跑见 §7.2b。隔离层验的是：

- `go test ./internal/managed`（`TestExchangeRetrySkippedCardStillPauses`、`TestWriteFailureRetrySucceeds`、`TestWriteFailureRetriesOnceThenPauses`、`TestWriteFailureRetryFlagExpiresAcrossIdlePasses`、`TestAnUnknownCardStatusIsTreatedAsUnknown`、`TestPartialWritePausesAsFailure`）**6 条全过**。
- **反向对照（已固化为脚本）**：`write-suite/r2-ac43-negative-control.mjs` 把 `internal/managed/pass.go` 复制一份、只把 `retrySettled` 改成「任何状态都算成功」，再经 `-overlay` 交给编译器跑同一条测试：真树 **PASS**、削弱后 **FAIL**（状态从 `failed/write_failed` 变成 `running/adjusted`）。工作区 `internal/` 下的文件没有被改动。这说明这条测试确实冻结了「仅 applied / already_applied 算再试成功」，不是断言太松而空过。
- 三个分支都有：明确成功仍回 `running`（`TestWriteFailureRetrySucceeds`）、两次都拒绝保留原失败并暂停（`TestWriteFailureRetriesOnceThenPauses`）、重算被跳过仍算失败（`TestExchangeRetrySkippedCardStillPauses`）。
- **端到端**：交换第二张临时拒一次 → 重算 skipped → 暂停提示人工，已在二进制上跑通（§7.2b 场景 3）；仍缺的是**默认 1h 间隔**下的实测。

### 7.3 S29-1 每日上限整句

写入侧用例能顺带覆盖一部分，已跑：

- 后端 `TestDailyLimitCarriesTheConfiguredCap`、`TestDailyLimitWaitsForTheConfirmationBeforePausing`、`TestDailyLimitLetsTheThirdAdjustmentFinish`、`TestDailyLimitNoticeIsNotRepeatedAfterResume` **4 条全过**（暂停时 `reason_values` 带当时的配置上限）。
- 前端 `web/tests/lending-managed-status.component.test.tsx` **21 条全过**，其中三条正是本项：`codex-b.json 今天已被调节 3 次，到了上限 3，明天再调`、把上限从默认 3 改成 5 时句子跟着变且不再出现「到了上限 3」、以及旧数据没有上限值时回退到不带数字的旧句。
- **不归本切片**：飞书那条消息的 Actual 发送与卡片渲染不在写入侧范围内，本次没有真实发送，也没有跑飞书套件；这条要由 S29 的复核覆盖，不在这里记通过。

### 7.4 本次新增观察（非缺陷）

| 编号 | 现象 | 判定 |
|---|---|---|
| OBS-15 | 撤回预览对「写超时、其实从没写进去」的卡返回 `status=already_restored`、`current_priority=null`，文案「现在已经是写之前的数字，不动它」 | 不是缺陷：卡片确实没变，按现值判定正确；只是 `null` 在页面上会显示为「没设」。不写成 r1 的 R-2 复发 |

### 7.5 本轮明确没做

- 没有在默认 1h 池间隔下实测 AC-43 的端到端时序（§7.2b 用 1m 等价缩短）。
- 没有真实投递飞书消息（只核到事件已发出、未配置时落 skipped 日志）。
- 没有在最终二进制上重跑 M-61、M-64（第 6 节结果保留，不冒充最终二进制结论）。
- 没有重等 M-71 的一小时。
- 没有跑整套 r1 用例，也没有重判 r1 的 39/10/0/2。
- 没有经界面点「重试失败的那张」走完整 UI 路径（R-4 只验到接口层接受 null，界面层仍要另测）。
- 没有推送、没有合 dev、没有连接任何真实 CPA。

### 7.6 复现命令

```bash
# R-1 / R-2 / R-3（接口层）
OMCPA_BROWSER_BINARY=tmp/omc-lending-r2.exe node docs/delivery/2026-11-27-omc-quota-lending-managed/acceptance/write-suite/r2-uncertain-revert.mjs
# R-4 / R-5（接口层）
OMCPA_BROWSER_BINARY=tmp/omc-lending-r2.exe node docs/delivery/2026-11-27-omc-quota-lending-managed/acceptance/write-suite/r2-null-deadline.mjs
# AC-43（隔离单测 + 反向对照）
node docs/delivery/2026-11-27-omc-quota-lending-managed/acceptance/write-suite/r2-ac43-negative-control.mjs
# AC-43 端到端（POOL_INTERVAL=1m，一次跑一条，各约 77 秒）
OMCPA_BROWSER_BINARY=tmp/omc-lending-r2.exe node docs/delivery/2026-11-27-omc-quota-lending-managed/acceptance/write-suite/r2-ac43-e2e.mjs 1
OMCPA_BROWSER_BINARY=tmp/omc-lending-r2.exe node docs/delivery/2026-11-27-omc-quota-lending-managed/acceptance/write-suite/r2-ac43-e2e.mjs 2
OMCPA_BROWSER_BINARY=tmp/omc-lending-r2.exe node docs/delivery/2026-11-27-omc-quota-lending-managed/acceptance/write-suite/r2-ac43-e2e.mjs 3
```

脚本都在 `acceptance/write-suite/`，只用假 CPA、端口 18831～18839；`tmp/` 下的二进制与日志不进 git。
