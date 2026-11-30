---
type: acceptance
slug: 2026-11-27-omc-quota-lending-managed
status: in-progress
updated: 2026-11-30
summary: "额度拆借二期最终集成分支的合并记录与全量门禁结果：合了哪几条分支、冲突怎么解、每项门禁的实际输出、基线红对照、非基线红的处置与应用起得来的三项证据"
---

# 集成记录 r1：额度拆借二期

工作区 `E:/works/Newoahil__oh-my-cpa/11-30-t7-s2-codex`，集成分支 `Newoahil/11-30-t7-s2-codex`（从 `Newoahil/11-28-t7-s10-codex` `bf090c14` 切出）。
基线 `11-27-t6-omc-dev-base` = `c0b11942`（PR #131 合入后的 `dev` tip），基线对照用 detached worktree（本工作区 `tmp/base-c0b11942`）。本文件是后续集成测试、修复与整理 PR 的唯一基线的合并证据。

## 1. 合并的分支与 HEAD

| 顺序 | 分支 | HEAD | 合并提交 | 冲突 |
| --- | --- | --- | --- | --- |
| 1 | `Newoahil/11-27-t7-s3-codex`（后端集成：写入引擎、托管核心、飞书、适配器、总开关） | `fbb4958d` | `128460a2` | `CONTEXT.md`、`PRODUCT.md`、`docs/architecture.md` |
| 2 | `Newoahil/11-27-t7-s2-codex`（验证能力：写失败与延迟注入、存盘失败、时钟、控制口、体验环境） | `d46ecfa4` | `6e79bc84` | 无 |
| 3 | `Newoahil/11-27-t7-s6-codex`（前端最终树，已含 S13 `d4a21aae`；`merge-base --is-ancestor s5 s6` 成立） | `659514a1` | `47a75e0b` | 无 |
| 4 | `Newoahil/11-30-t7-s1-codex`（写入引擎 R2-1：`needs_review` 只保留给 `applied`/`unknown`） | `e833d3af` | `e5c91ba0` | 无（`docs/architecture.md` 一段整体替换自动合入） |

来源分支一律未动。用例分支与产品分支（`…-s7-claude`、`…-s3-claude`）不在本集成分支内。

## 2. 冲突与解法

- `CONTEXT.md` — Quota lending advice 那一整行两边各改一段：保留前端的控制台写通路（投影带写入许可、托管状态与撤回窗口；总开关打开且托管循环未在跑才写；批量写后七天可撤回），接上后端的「投影本身只读、写是另一条通路」与 ADR 0122。两边都没动的句子原样保留。
- `PRODUCT.md` — 额度拆借段合成一条：前端写的每张卡显示、「去设置」、确认页、逐张读回、七天撤回与导航入口，和后端写的「投影不写任何东西」「加入托管」「总开关默认关」「每次写有值级记录」。后端旧稿里的「no change」入口文案没有保留：最终树只有「N 张要改」或纯名称（`quota.lending.entry_*`）。
- `docs/architecture.md` — 写通路一段：合成「投影不写任何东西；唯一能存建议的是下面的写通路，并在写窗口内重算，不信页面传来的数字」与控制台开关/撤回描述，保留 ADR 0122 指针。
- `contract.md` 无冲突，只留后端集成那份。

另有一个为让合并树能跑的最小修正，单独提交 `2a422e28`：`scripts/acceptance/scenarios.mjs` 里 `quota-lending-managed-{running,idle,paused,failed}` 原用数组 `map` 展开注册，`probe-impact` 读不到场景表，`test:self` 的四条归因断言因此失败。改成四个字面量条目，id、名称、路由与 `run` 都不变，行为不变。

## 3. 门禁结果（最终树，前端与仓库）

| 命令 | 结果 |
| --- | --- |
| `pnpm type-check` | 通过 |
| `pnpm test:logic` | 92 suites passed in 26.30s |
| `pnpm test:components` | Test Files 60 passed (60)，Tests 460 passed (460)，319s |
| `pnpm lint:antd` | 0 条（deprecated/a11y/usage/performance 全 0） |
| `pnpm check-i18n` | 4537 个键，无缺口 |
| `pnpm check-css-modules` | 537 个消费者，全部解析得到 |
| `pnpm check:style-tokens` / `check:motion` / `check:feedback` | 通过 |
| `pnpm build` + `pnpm check:bundle` | 通过；Loading boundaries and anomaly ceilings: PASS（启动 JS `index-C0K_Sycd.js` 等） |
| `pnpm check:demo` | 通过：157 个响应、20 个控制台路由 |
| `pnpm demo:generate --check` | 本机无 `go`，按脚本同样的 env（`TZ=UTC`、`OMCPA_ENV_FILE=/dev/null`、导出目录独立）在 `golang:1.27.1` 容器里跑 `TestExportDemoDataset`，产物与提交的 `deploy/cloudflare/data/responses.json` 逐字节一致（两边 1402001 字节，SHA-256 `D0E9C699986459B1E27BC070EB398AC70252CB127310072009B291B513C04027`） |
| `node scripts/check-docs.mjs` | 基线红：`missing-path=9 line-reference=22`（全部在 2026-11-12 交付目录） |
| `pnpm verify:secrets:worktree` | 无泄漏（29.84 MB） |
| `pnpm test:self` | 540 条，530 通过、10 条失败，全部为基线红（见 §4） |
| `pnpm check:ui --scenario …` | `quota-lending`、`oauth-management`、`omc-settings`、`quota-lending-managed-{entry,settings,running,idle,paused,failed,narrow}` 逐个单跑，10/10 通过 |
| `pnpm check:ui --all` | 未跑：整段时间 CPU 采样在 27%～96% 之间反复（采样间隔 10 秒），没有等到安静窗口；逐场景单跑已覆盖本需求（见上）。旧会话 97% 负载下 `--all` 的 19 条失败也说明这时的结果不可用 |

Go（docker `golang:1.27.1`，`GOFLAGS=-mod=readonly`、`GOPROXY=off`，`-count=1`）：

- `go test -count=1 ./...`（`TZ=UTC`）：44 个包 `ok`，0 失败，3 个 `[no test files]`；没有出现需要基线对照的失败。
- `go vet ./...`：退出 0。
- `gofmt -l cmd internal scripts migrations`：4 个文件，与基线同一批（`cmd/oh-my-cpa/main.go`、`internal/automation/lifecycle_test.go`、`internal/fontasset/fontasset_test.go`、`internal/release/stargazers_test.go`）；Go 1.27 的 gofmt 在 raw string 后要求空行，基线同样列出，属基线状态。

## 4. 基线红对照

| 失败项 | 基线（`c0b11942`）同命令 |
| --- | --- |
| `check-docs` 9+22 | 同一份 `missing-path=9 line-reference=22` |
| `test:self` → `native-release` 3 条 | 同样 3 条失败（7 条里 4 过 3 败）：Windows 上 `symlink` 报 `EPERM`、`tar --force-local …` 失败 |
| `test:self` → `prebuilt-web` 5 条 | 同样 5 条失败（6 条里 1 过 5 败）：`spawnSync go ENOENT` |
| `test:self` → `usage-tps` 1 条 | 同样 1 条失败：`spawnSync go ENOENT` |
| `test:self` → `fixed-waits` | 基线同样失败（4 条问题：`scripts/acceptance/experience-env.mjs` 2、`lending-experience-env.mjs` 1、`plugin-quota.mjs` 1、`quota-auto-refresh-round.mjs` 3） |
| `gofmt -l` 4 个文件 | 基线同样列出这 4 个（另多一个 `repo_keys_test.go`，本分支已格式化） |

## 5. 非基线红与处置

- 门禁里没有新增红。
- `fixed-waits` 在本树报 4 条，其中两条是本需求新增的固定等待：`internal/feishu/lending_notify_test.go` 1 处、`internal/managed/service_test.go` 1 处（其余两条 `scripts/acceptance/experience-env.mjs`、`lending-experience-env.mjs` 基线已有）。按「不改别的线的测试」的约束未改，交 PM 转 S11、S10。
- 前端二自带的 4 条 `test:self` 红已按任务书允许的方式修掉（提交 `2a422e28`，`ui-impact` 32/32 绿，见 §2）。

## 6. 阶段二：构建、Go 与应用起得来

- `pnpm install --frozen-lockfile` 通过（lockfile 未变）；`pnpm build` 通过，已把 `web/dist` 同步进 `internal/web/dist`。
- 二进制：docker `golang:1.27.1`，`CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -tags timetzdata -o tmp/omc-lending.exe ./cmd/oh-my-cpa`；运行时 `TZ=Asia/Shanghai`，只连进程内假 CPA。第一次编译漏了 `GOOS/GOARCH`，产物是 Linux ELF，体验脚本报 `spawn UNKNOWN`；已用 Windows 产物替换后重跑。
- ① 应用起得来、迁移应用：全新数据目录 `tmp/lending-check-data` 的 `schema_migrations` 共 67 条，末八条 `65,66,67,68,69,70,71,72`，069～072 都在。`node scripts/acceptance/lending-experience-env.mjs --check`（`OMC_LENDING_APP_PORT=18811`、`CPA=18812`、`CONTROL=18813`）22/22 全过，截图 `tmp/lending-proof/hero-lending.png`，日志 `tmp/evidence-check.log`。
- ② 全新库总开关默认关：`GET /api/v1/management/quota/lending/settings` → `{"enabled":false,"enabled_source":"web","web_enabled":false,"notification_level":"all"}`；`/quota-lending` 上 `[data-lending-apply]` 0 个、「加入托管」按钮 0 个；截图 `tmp/lending-proof/switch-off.png`。
- ③ 打开总开关后出现「按推荐配置」：`PUT .../settings {"enabled":true}` → 200 `{"enabled":true,…}`；刷新后池子标题行出现「按推荐配置」（1 个写按钮）与「加入托管」；截图 `tmp/lending-proof/switch-on.png`。日志 `tmp/evidence-switch.log`。
- 托管侧适配器消费 `needs_review`（PM 指定补验，S1 分支没有 `internal/managed`）：`go test -count=1 ./internal/lending ./internal/managed` 全绿（`ok …/internal/lending 0.068s`、`ok …/internal/managed 0.054s`），日志 `tmp/gotest-lending-managed.log`。

## 7. 两处代码核对

- `reason_values.error_code` 是封闭的一组：`refused`、`readback_mismatch`、`unknown`、`record_unavailable`、`gateway_unavailable`、`needs_review`、`internal_error`。`internal/managed`（`cardFailureCode` 按卡状态归一）、`internal/feishu/lending_card.go`、`web/src/pages/quota/managed/managedCopy.ts` 三处都只认这组；`cpa_rejected`、`write_unknown`、`batch_timeout`、`uncertain` 只出现在注释与测试里，没有一处把它们当状态条或飞书事件的出错码输出。
- `RecoverInterrupted` 有生产调用方：`internal/app/app.go` 启动时 `go a.managed.Run(runCtx)` → `(*Manager).Run` 调 `(*Service).Recover` → `pass.go` 调 `s.writer.RecoverInterrupted`；`internal/api/managed_lending_writer.go` 把它转给引擎。
