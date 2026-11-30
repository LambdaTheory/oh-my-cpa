---
type: acceptance
slug: 2026-11-27-omc-quota-lending-managed
status: in-progress
updated: 2026-11-30
summary: "额度拆借二期最终集成分支的合并记录与全量门禁结果：合了哪几条分支、冲突怎么解、每项门禁的实际输出、基线红对照、非基线红的处置与应用起得来的三项证据"
---

# 集成记录 r1：额度拆借二期

工作区 `E:/works/Newoahil__oh-my-cpa/11-30-t7-s2-codex`，集成分支 `Newoahil/11-30-t7-s2-codex`（从 `Newoahil/11-28-t7-s10-codex` `bf090c14` 切出）。
基线 `11-27-t6-omc-dev-base` = `c0b11942`（PR #131 合入后的 `dev` tip）。本文件是后续集成测试、修复与整理 PR 的唯一基线的合并证据。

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

## 3. 门禁结果（最终树，前端与仓库）

（2b 填写。）

## 4. 基线红对照

（2b 填写。）

## 5. 非基线红与处置

（2b 填写。）

## 6. 阶段二：构建、Go 与应用起得来

- `pnpm install --frozen-lockfile` 通过（lockfile 未变）；`pnpm build` 通过，已把 `web/dist` 同步进 `internal/web/dist`。
- 二进制：docker `golang:1.27.1`，`CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -tags timetzdata -o tmp/omc-lending.exe ./cmd/oh-my-cpa`；运行时 `TZ=Asia/Shanghai`，只连进程内假 CPA。第一次编译漏了 `GOOS/GOARCH`，产物是 Linux ELF，体验脚本报 `spawn UNKNOWN`；已用 Windows 产物替换。
- ① 应用起得来、迁移应用：全新数据目录 `tmp/lending-check-data` 的 `schema_migrations` 共 67 条，末八条 `65,66,67,68,69,70,71,72`，069～072 都在。`node scripts/acceptance/lending-experience-env.mjs --check`（`OMC_LENDING_APP_PORT=18811`、`CPA=18812`、`CONTROL=18813`）22/22 全过，截图 `tmp/lending-proof/hero-lending.png`，日志 `tmp/evidence-check.log`。
- ② 全新库总开关默认关：`GET /api/v1/management/quota/lending/settings` → `{"enabled":false,"enabled_source":"web","web_enabled":false,"notification_level":"all"}`；`/quota-lending` 上 `[data-lending-apply]` 0 个、「加入托管」按钮 0 个；截图 `tmp/lending-proof/switch-off.png`。
- ③ 打开总开关后出现「按推荐配置」：`PUT .../settings {"enabled":true}` → 200 `{"enabled":true,…}`；刷新后池子标题行出现「按推荐配置」（1 个写按钮）与「加入托管」；截图 `tmp/lending-proof/switch-on.png`。日志 `tmp/evidence-switch.log`。
- 托管侧适配器消费 `needs_review`（PM 指定补验，S1 分支没有 `internal/managed`）：`go test -count=1 ./internal/lending ./internal/managed` 全绿（`ok …/internal/lending 0.068s`、`ok …/internal/managed 0.054s`），日志 `tmp/gotest-lending-managed.log`。
