---
type: acceptance
slug: 2026-11-27-omc-quota-lending-managed
status: in-progress
updated: 2026-11-30
summary: "额度拆借二期第二轮本地合并的合并记录与门禁结果：S19 2884e8d1 与 S28 181c9eb0 两次合并、冻结源码树的构建证据、Go 全量与前端/仓库/demo/浏览器门禁、基线对照与未跑项目"
---

# 集成记录 r2：额度拆借二期第二轮合并

工作区 `E:/works/Newoahil__oh-my-cpa/11-30-t7-s2-codex`，集成分支 `Newoahil/11-30-t7-s2-codex`。
本报告分两段，各自写明被测源码 HEAD：第 1～7 节是冻结树 **`b92194cd`**（`b92194cdec18e90eed3161a23f164038a28b7293`）的结果，门禁运行期间没有向分支合入后续修复；第 8 节是随后补合 R-5（`8806280e`）与 S28 逻辑合同同步（`264b016e`）后的 **`226ac296`**（`226ac29679b5414127a7b3887b9de59097bab394`），两段的通过证据不互相冒充。

## 1. 合并的提交

| 顺序 | 来源提交 | 合并提交 | 冲突 |
| --- | --- | --- | --- |
| 1 | `2884e8d1`（S19 复核修复，含 G7 纠正、G10 行为钉子、O7/O8、W1/W2、G9、record_unavailable 归因、null current_priority、needs_review/unknown 撤回入口等 21 个提交） | `ca5aea7e` | 无 |
| 2 | `181c9eb0`（S28 前端复核修复，含 F-3～F-16、R-2～R-4、O-1/O-2/O-4 共 20 个提交） | `b92194cd` | 无 |

两次都是 `--no-ff`，按提交号合，没有合任何来源分支之后的 tip；来源分支未动，未推送，未合 dev，没有合产品或用例分支。

## 2. 构建与二进制

- `pnpm build` 通过（低优先级起，`web/dist` 已同步进 `internal/web/dist`）。
- Windows 二进制 `tmp/omc-lending-b92194cd.exe`：docker `golang:1.27.1`、`CGO_ENABLED=0 GOOS=windows GOARCH=amd64`、`-trimpath -tags timetzdata`、原卷、`--network none`。大小 65,899,520 字节，SHA-256 `E41E3DB33DEFC29F2255293090A90D1C001FC70CCAE19D2F553C795B643B47B9`。旧 `tmp/omc-lending.exe`、`tmp/omc-lending-69bd063a.exe` 均未覆盖。

## 3. 应用起得来的三项证据（只连进程内假 CPA）

- 全新数据目录 `tmp/lending-r2-data`：`schema_migrations` 共 67 条，末八条 `65,66,67,68,69,70,71,72`，069～072 都在。
- `node scripts/acceptance/lending-experience-env.mjs --check`（18811/18812/18813，`OMCPA_BROWSER_BINARY=tmp/omc-lending-b92194cd.exe`）：22/22 全过，日志 `tmp/r2-evidence-check.log`。
- 全新库总开关默认关：`GET /api/v1/management/quota/lending/settings` → `{"enabled":false,…}`，`/quota-lending` 上「按推荐配置」「加入托管」两个按钮都是 0 个。
- 打开总开关后：`PUT` 得 `enabled:true`，刷新后标题行出现「按推荐配置」与「加入托管」，截图 `tmp/lending-proof/switch-on.png`，日志 `tmp/r2-evidence-switch.log`。
## 4. 门禁结果（`b92194cd` 源码树）

| 门禁 | 结果 | 说明 |
| --- | --- | --- |
| `go test -count=1 ./...` | 44 包通过，0 失败 | 容器 `heavy-s17`，限 6 核，`TZ=Asia/Shanghai` |
| `go vet ./...` | 0 | 同上 |
| `gofmt -l` | 4 个基线文件 | 与基线一致，无本需求新增 |
| G7 定向（钉版 `golang:1.27.1`） | 全过 | 见第 6 节 |
| C2/M-101 与 needs_review 相关 | 全过 | `TestNeedsReviewIsNotRetriedAutomatically`、`TestStartupClosesTheEnginesInterruptedBatch`、`TestRecoverPausesAnInterruptedWrite`、`TestManagerDoesNotWriteWhenRecoveryFails` 等 |
| API 行为钉子 | 全过 | null `current_priority`、needs_review 撤回入口、unknown 卡、自动批次、撤回计数 |
| `pnpm type-check` | 0 | |
| `pnpm lint:antd` | deprecated/a11y/usage/performance 均 0 | |
| `pnpm check-i18n` | 4546 键，无缺口 | |
| `pnpm check-css-modules` / `check:motion` / `check:style-tokens` / `check:feedback` | 全过 | |
| `pnpm verify:secrets` | 通过 | |
| `pnpm check:bundle` | 通过 | 加载边界与体积阈值 |
| `pnpm test:components` | 60 文件 / 479 测试通过 | 全量 |
| `pnpm check:ui`（逐场景） | 7/9 通过 | `quota-lending`、`oauth-management`、`omc-settings`、`quota-lending-managed-entry/settings/idle/paused/failed` 通过 |
| `pnpm check:ui` 剩余 2 条 | **红（非基线）** | `quota-lending-managed-running`、`quota-lending-managed-narrow`：探针仍断言记录列表 3 行，页面上 F-8 起把撤回也算一次写入，实际 4 行；属于探针与产品合同的规格差，待 S28/PM 定，未自行放宽断言 |
| `pnpm demo:generate --check` / `pnpm check:demo` | 通过 | 数据集 157 响应 / 20 条路由 |
| `pnpm check-docs` | 9 missing-path + 22 line-reference | 与基线 9+22 完全相同，无新增 |
| `pnpm test:self` | 530/540，10 条红 | 全部为基线（见第 5 节） |

## 5. 基线红对照与未跑项目

- **`test:self` 10 条红**，与基线 `c0b11942` 上的同一命令同样失败：`scripts/fixed-waits.test.mjs:82`、`scripts/native-release.test.mjs:47/89/127`、`scripts/prebuilt-web.test.mjs:52/94/107/118/136`、`scripts/usage-tps.test.mjs:6`。后八条的直接原因是本机没有 `go` 与 Windows 上的 `symlink`/`tar` 权限，属环境基线。`fixed-waits` 的一条是既有计数棘轮。
- **`check-docs` 9 + 22**：全部落在 `docs/delivery/2026-11-12-omc-three-credential-quota/impl-plan.md`，与基线相同。
- **`internal/quota` 的 `TestParsePluginQuotaWindowsOllamaCookie`**：默认本机时区下红，`TZ=UTC` 绿；基线红。`TZ=UTC` 复跑该包通过。
- **未跑**：`check:ui --all`（88 个场景）本轮没有整轮跑；逐场景覆盖了本需求相关的 9 个，其余与本次改动无关。`verify:full` / `verify:e2e` / `verify:race` 按简报不在本轮范围。

## 6. G7 在钉版 1.27.1 上的重验

全部在 `golang:1.27.1` 容器内、`TZ=Asia/Shanghai`、`--cpus=6` 跑：

- 符合资格但读数暂不可比：`TestJoinWithoutUsableAdviceStillStartsIdle` 通过——加入后是 `idle` + `reading_stale`，不写任何卡（writer 调用 0），`NextEarliestMS == nil`。
- 空清单加入进待命、0 PATCH、无下次最早：同上一条断言（`env.writer.callCount() == 0`、`len(result.Applies) == 0`、`NextEarliestMS == nil`）。
- 无池与全缺长窗拒绝：`TestJoinRejectsUnmanageableProviders` 通过（无池 → `ErrProviderNotManageable`；全部 `no_long_window` → `ErrProviderNotManageable`）。
- 陈旧的非空确认单不开启：`TestJoinWithAConfirmedSheetDoesNotStartWhenAdviceExpired` 通过。
- 与 G3/needs_review 的保护不冲突：`TestJoinDoesNotStartOnAReviewBatch`、`TestNeedsReviewIsNotRetriedAutomatically`、`TestJoinDoesNotStartWhenACardWasSkipped` 均通过。
- 应用请求 null、结果不确定与撤回入口：`TestLendingApplyAcceptsAnExplicitNullCurrentPriority`、`TestAnUncertainCardIsRetriedByReadingTheLiveValue`、`TestJoinReturnsTheRevertPointer` 与 `internal/api` 的撤回测试均通过。

## 7. 本轮之后

- S18 报的 R-5（HTTP `WriteTimeout=30s` 与批次写预算相撞）已交 S19；S28 的逻辑合同同步（`264b016e`）也在同一受控窗口补合。两者都已收口并进入第 8 节，`tmp/omc-lending-b92194cd.exe` 只代表本节点的冻结树。

## 8. 补合轮：R-5 与 S28 逻辑合同同步（源码 HEAD `226ac296`）

`b92194cd` 冻结树之后，按两个精确提交号补合，未动来源分支、未推送、未合 `dev`：

| 顺序 | 来源提交 | 合并提交 | 冲突 |
| --- | --- | --- | --- |
| 1 | `264b016e`（S28：逻辑套件同步 4 参/稳定码合同，加 `priority_known` 守卫） | `29a2209c` | 无 |
| 2 | `8806280e`（S19：R-5，三条批次写路由的 HTTP 写期限按批次预算放宽） | `68836a75` | 无 |
| 3 | `226ac296`（数据集输入摘要：R-5 改了清单内的 `management_quota_lending_managed.go`） | 直接提交 | — |

### 8.1 二进制

- 重编：`cmd /c start /belownormal /wait cmd /c pnpm build`（`web/dist` 同步进 `internal/web/dist`，`index.html` 字节一致），再用 `golang:1.27.1`（`go1.27.1 linux/amd64`）、`CGO_ENABLED=0 GOOS=windows GOARCH=amd64`、`-trimpath -tags timetzdata`、原卷、`--network none`、`--cpus=6` 编译。
- 产物 `E:\works\Newoahil__oh-my-cpa\11-30-t7-s2-codex\tmp\omc-lending-226ac296.exe`：65,895,424 字节，SHA-256 `57A4DDAC866A26BD765244A318A3DE13FA0957C83C159316696D53809230F33B`。
- 先在 `68836a75` 编过一次，两产物字节完全相同（`226ac296` 只改 `deploy/cloudflare/data/provenance.json`，不进二进制），因此最终文件名按实际源码 HEAD 记。
- 旧产物 `tmp/omc-lending.exe`、`tmp/omc-lending-69bd063a.exe`、`tmp/omc-lending-b92194cd.exe` 均未覆盖。

### 8.2 应用起得来的三项证据（只连进程内假 CPA，端口 18811/18812/18813）

- 全新数据目录 `tmp/lending-r2c-fresh3`：`schema_migrations` 67 条，末八条 `65,66,67,68,69,70,71,72`。
- 默认：`GET /api/v1/management/quota/lending/settings` → `{"enabled":false,…}`；`/quota-lending` 上「按推荐配置」0 个、「加入托管」0 个。
- `PUT enabled:true` 后：`apply=1`、`join=1`，`first text="按推荐配置"`，页面无错误。日志 `tmp/r2c-two-buttons-fresh.log`，截图 `tmp/lending-proof/switch-off.png` / `switch-on.png`（14:30，新二进制；旧基点同名截图另存 `*-b92194cd.png`）。
- `node scripts/acceptance/lending-experience-env.mjs --check` 用新二进制：22/22 通过，日志 `tmp/r2c-evidence-check.log`。

### 8.3 本轮重跑的门禁

| 门禁 | 结果 | 说明 |
| --- | --- | --- |
| `scripts/test-lending-managed.ts` | 7/7 通过 | 冻结树两条红消除（4 参调用、pool_id 断言、稳定码） |
| `pnpm test:logic` | 92 套通过 | |
| `web/tests` 受影响 13 文件（逐个单跑） | 12 文件通过，`lending-managed-copy` 4 过 1 红 | lending-advice 27、lending-apply 25、entry 6、join 18、pause-all 3、records 8、settings 8、status 19、tag 4、degraded 2、mount 6、page 4；红的那条见 8.5 |
| `pnpm type-check` | 0 | |
| `pnpm lint:antd` | 全 0 | |
| `pnpm check-i18n` | 4546 键 | |
| `go test ./internal/quota ./internal/lending ./internal/managed` | `quota` 默认时区红（基线 `TestParsePluginQuotaWindowsOllamaCookie`，`TZ=UTC` 绿），`lending`、`managed` ok | 容器 `heavy-s17`，6 核 |
| `go test -count=1 ./internal/api` | ok（198.5s） | R-5 改了 api，整包重跑 |
| `go vet` 受影响 4 包 | 0 | `quota`、`lending`、`managed`、`api` |
| `gofmt -l` 变更文件 | 空 | |
| `pnpm check:demo` / demo 输入摘要 | 通过 | 157 响应 / 20 路由；`responses.json` 重导字节一致（`D0E9C699…`），只更新 digest |
| `pnpm test:self` | 530/540，10 条红 | 与冻结树相同的基线集合，无新增 |
| `pnpm check-docs` | 9 + 22 | 与基线一致 |
| `pnpm check:ui` 本需求 9 场景 | 7 通过 / 2 红 | 两条红与冻结树同因：`quota-lending-managed-running`、`quota-lending-managed-narrow` 的探针仍等 3 行记录，而 S28 起撤回也算一次写入、夹具是 4 行；未放宽断言，待 S28/PM 定 |

### 8.4 本轮结论

- R-5 与 S28 逻辑补丁都已进入源码树，R-5 的 API 定向与整包测试均通过；前端逻辑两条红已修。
- 二进制 `tmp/omc-lending-226ac296.exe` 含 `264b016e`，可用作后续验收的构建产物；但 `check:ui` 的 2 条规格红、独立复审与最终复测尚未完成，**仍不是最终验收版**。

### 8.5 补合窗口复验（源码 HEAD `4852fd5f`，模型 `group/deepseek-v41f`）

本轮只复验受影响面，不重复跑已通过的整包：Go 四个受影响包（含 `internal/api` 整包）与前端受影响的组件、静态门禁。

| 检查 | 结果 |
| --- | --- |
| `pnpm build`（低优先级）+ 同步 | 通过，`web/dist/index.html` 与 `internal/web/dist/index.html` 同为 `E9484DAF…981B` |
| 二进制 `tmp/omc-lending-4852fd5f.exe` | 65,895,424 字节，SHA-256 `57A4DDAC866A26BD765244A318A3DE13FA0957C83C159316696D53809230F33B`，与 8.1 的 `226ac296` 产物字节一致（本节点只多了一份报告提交，不进二进制） |
| `go test -count=1 ./internal/quota ./internal/lending ./internal/managed` | `quota` 默认时区 1 条基线红（`TestParsePluginQuotaWindowsOllamaCookie`；`TZ=UTC` 复跑 ok 0.05s），`lending`/`managed` ok |
| `go test -count=1 ./internal/api` | ok，231.6s |
| `go vet` `quota`/`lending`/`managed`/`api` | 退出 0 |
| R-5 定向 | `TestLendingApplySendsTheCardOutcomesWhenTheBatchBudgetRunsOut`（3.18s）、`TestOrdinaryRoutesKeepTheirWriteDeadline`、`TestLendingApplyKeepsClientCancellation` 全 PASS |
| `pnpm type-check` / `pnpm lint:antd` / `pnpm check-i18n` | 0 / 全 0 / 4546 键 |
| `web/tests` 受影响 13 文件 | 12 文件通过；`lending-managed-copy.component.test.tsx` 4 过 1 红 |

**新红（本轮由 `264b016e` 带出，非基线）**

- `web/tests/lending-managed-copy.component.test.tsx:151` `does not print braces when a configure-first card cannot be read`：期望加入清单仍列出 `priority_known: false` 的卡（`A 现在 — → 设成 10`），但 `264b016e` 给 `collectJoinCards` 加的 `priority_known` 守卫把这排除了，`LendingManagedJoinDialog` 读的就是这个函数，所以该卡不再出现在对话框里。
- 判定依据：同一个文件在 `b92194cd` 的 detached worktree 上 5/5 通过，在 `4852fd5f` 上稳定 4 过 1 红（连跑两次同结果）。
- 这是测试与已收口的算法取舍不一致：`264b016e` 的提交说明写明「读不到优先级的卡一律不进清单」，被测代码行为正确，过时的是这条组件断言。按简报不改别人的断言，留待 S28 改这条用例（预期改为不出现在清单、页面正文仍无 `{}`），或由 PM 裁定。

### 8.6 PM 裁定后的测试更新（源码 HEAD `5c6a23d2`）

PM 裁定（PRD v1.0.5，`d9b1a69d`）：加入托管的确认单**一律不列**「现在数字读不到」的卡；`264b016e` 的 `priority_known` 守卫正确，要改的是 8.5 报出的那条陈旧组件断言。

- 只改 `web/tests/lending-managed-copy.component.test.tsx`，`managedCopy.ts`、`collectJoinCards`、AC-38 与 PRD 均未动。
- 「does not print braces when a configure-first card cannot be read」改为「leaves a configure-first card out of the list when its priority cannot be read」：断言该卡不出现（`[data-lending-managed-join-card="a1"]` 为 null、`/A 现在/` 查不到）、清单落到「加入后只在先后变了才调」，并保留正文不含 `{`。
- 新增正向用例「names a known card in the configure-first list with its two numbers」：已知优先级的卡仍列出，文案为 `A 现在 0 → 设成 10`，正文无 `{`。
- 突变核验：临时去掉 `priority_known` 守卫后，新用例变红（6 过 1 红），恢复后 6/6 绿；说明断言确实钉住了这条行为。
- 复跑：该文件 6/6、`lending-managed-join` 18/18、`lending-managed-status` 19/19、`pnpm type-check` 0。
- 二进制重编 `tmp/omc-lending-5c6a23d2.exe`：65,895,424 字节，SHA-256 `57A4DDAC…30F33B`，与 8.1/8.5 相同——本提交只改测试，不进二进制。

按 PM 的归类，8.5 的那条新红记为**测试陈旧**，不计入源码缺陷。

### 8.7 check:ui 两条红：探针陈旧（源码 HEAD `060b8121`）

PM 裁定为探针陈旧：记录无条件列出撤回行（PRD v1.0.5「记录只列写入、包含撤回」），`data-lending-managed-record={item.id}` 仍是每行一个，折三行的结构断言不变。

改动只在 `scripts/acceptance/lending-managed-probes/`：

| 场景 | 旧断言 | 新断言 |
| --- | --- | --- |
| `quota-lending-managed-running` | `until(count() === 3)`；`rows.nth(2)` 索引取「结果不确定」 | `until(count() >= 3)`；按内容找不确定行（`filter({hasText:'Result uncertain'})`，仍核 `data-lending-managed-record==='3'` 与 `credential-03`）；新增「撤回行在列且写的是 `10 → 0 · Applied`」，同样按内容找，不用下标 |
| `quota-lending-managed-narrow` | `until(count() === 3)` | `until(count() >= 1)`，随后仍断言首行三行堆叠（`tops.length === 3` 不变） |

- 顺带修夹具两条原因串：`a card refilled and the order flipped` → `The recommended order changed`、`undone from the revert bar` → `撤回`。前端自 F-4 起只渲染后端真实写入的固定串，旧夹具写的是英文自由文本，页面上本来就不会出现，`running` 的第一条断言也因此一直靠旧探针的下标侥幸成立。
- 未新增 `sleep`、未调大超时、未删除断言。
- 突变核验：把撤回行的内容过滤改成永不匹配 → `the log carries the undo as its own row beside the change it undid` 变红；恢复后通过。
- 单跑：`node scripts/check-ui.mjs --scenario quota-lending-managed-running` → `1 scenario(s) passed in 7.7s`；`node scripts/check-ui.mjs --scenario quota-lending-managed-narrow` → `1 scenario(s) passed in 5.2s`。
- 二进制不需要重编：探针只在 `scripts/acceptance/`，Go 二进制只嵌 `internal/web/dist`；`tmp/omc-lending-5c6a23d2.exe`（同字节 SHA-256 `57A4DDAC…30F33B`）仍是本轮构建产物。

## 9. 发布条件：配平顺序仍在修订（PM / Ayachi 2026-11-30 17:25）

配平顺序仍在修订。现行建议按「下一次回满更晚」排先后，运营负责人要求的是「先烧快重置且不结转的余量」，两者相反。修订方案只作为设计通过，另开需求实施，**本轮不改**。

因此本轮交付同时满足三条，缺一条不发：

| 条件 | 本轮状态 | 证据 |
| --- | --- | --- |
| 「一键配置 / 加入托管」总开关保持默认关 | 成立，未改动 | `migrations/070_quota_lending_managed.sql:51` 的 `web_enabled INTEGER NOT NULL DEFAULT 0`；`internal/config/config.go:806` 在 `OMCPA_LENDING_ENABLED` 未设时跟随网页开关，默认关；`docs/operations.md:268` 记录该默认值。全新库实测见第 3 节与 8.2 节：`enabled:false`，页面两个按钮都是 0 |
| 交付材料不得声称配平顺序已修好 | 成立 | 本目录下搜「配平」无命中，此前材料从未这样写；本节是唯一提及，写的是「仍在修订」 |
| 只读页面（建议展示）照常发 | 成立 | 拆借建议页、OAuth 入口、托管状态条与记录都是只读展示；写优先级只在总开关打开后出现 |

若最终结论或发版说明要提到配平顺序，只写这一句：**配平顺序仍在修订，暂不要开启托管写优先级。**

这条不压缩其它收口：R-5（`8806280e`）、C1（`1007780c`）、前端修复与复测按原节奏继续。`prd.md`、`contract.md`、`requirements.md` 由 S30 与 S19 各自同步，本轮未动。

## 10. 补合轮：S32 每日上限值（源码 HEAD `58cda758`）

按精确提交号 `--no-ff` 合入 S32（`Newoahil/11-30-t7-s12-codex`，5 个提交 2e6ee652 / 850a0ada / 514890af / c0cb643d / 32426eba），合并提交 `58cda758`，无冲突，来源分支未动、未推送、未合 `dev`。

合前只读核对：`git log --oneline 6b22f15b..32426eba` 恰为这 5 个；`git diff --stat 6b22f15b 32426eba` 为 17 个文件，全在 `internal/managed`、`internal/api`、`internal/feishu`、`internal/lending/notify.go`、`web/src/`、`contract.md`、`deploy/cloudflare/data/provenance.json`，没有范围外改动。

改动要点：`daily_limit` 暂停在 `ReasonValues`、`NotifyEvent`、DTO 白名单三处带上暂停那一刻生效的配置上限；状态条与飞书用同一条句子（含上限值 + 「明天再调」）；缺 `daily_limit` 只可能是本次改动前存下的暂停，退回不带上限的旧句，不按默认值补数。

### 10.1 二进制

- `pnpm build` 低优先级通过，`web/dist` 与 `internal/web/dist` 同步（`index.html` 同为 `C94C4E75…CBB6`）。
- `tmp/omc-lending-58cda758.exe`：65,895,936 字节，SHA-256 `73969937808CD29092B7260412563A67434979A0D9E015CF94075DDEA8B58672`。钉版 `golang:1.27.1`、`CGO_ENABLED=0 GOOS=windows GOARCH=amd64`、`-trimpath -tags timetzdata`、原卷、`--network none`、容器 `heavy-s17` 限 6 核。旧 `omc-lending.exe`、`-69bd063a`、`-b92194cd`、`-226ac296`、`-4852fd5f`、`-5c6a23d2` 均未覆盖。

### 10.2 本轮重跑（都在 `58cda758` 上）

| 检查 | 结果 |
| --- | --- |
| `go test -count=1 ./internal/managed ./internal/lending ./internal/feishu` | ok 0.031s / 0.067s / 20.268s |
| `go test -count=1 ./internal/api` | ok 191.654s |
| `go vet` 四个受影响包 | 退出 0 |
| `gofmt -l` 本轮 9 个 Go 文件 | 空 |
| `pnpm type-check` | 0 |
| `web/tests/lending-managed-status.component.test.tsx` | 21/21 |
| `web/tests/lending-managed-copy.component.test.tsx` | 6/6 |
| `pnpm check-i18n` | 4547 键（新增 `daily_limit_card_no_limit`） |
| `pnpm check:demo` | 通过，157 响应 / 20 条路由 |

`check-i18n` 的键数从 4546 增至 4547 是本轮新增的回退文案键，不是缺口。

### 10.3 复用而不是重跑的

- `internal/quota` 的 `TZ=UTC` 结果、`test:self` 的 10 条基线红、`check-docs` 9+22：本轮没有触碰这些包的输入，沿用第 4–5 节的结论。
- `check:ui` 的其余托管/拆借场景未整轮重跑；`quota-lending-managed-running`/`narrow` 在第 8.7 节刚核过。因为本轮改了 `daily_limit` 文案，额外补跑了有该文案断言的 `quota-lending-managed-paused`：`1 scenario(s) passed in 6.5s`（夹具不带 `daily_limit`，走的是旧句回退分支）。其余场景的最终复测仍建议跑一整轮。
- 二进制不覆盖旧产物，本轮只新增一个文件。

### 10.4 状态

- **S29-1 已修**（每日上限句带上限值，状态条与飞书一致），**待 S29 复核**。
- 第 9 节的发布条件不变：总开关仍默认关，配平顺序仍在修订、暂不要开启托管写优先级，只读页面照常发。
