---
type: acceptance
slug: 2026-11-27-omc-quota-lending-managed
status: in-progress
updated: 2026-11-30
summary: "额度拆借二期第二轮本地合并的合并记录与门禁结果：S19 2884e8d1 与 S28 181c9eb0 两次合并、冻结源码树的构建证据、Go 全量与前端/仓库/demo/浏览器门禁、基线对照与未跑项目"
---

# 集成记录 r2：额度拆借二期第二轮合并

工作区 `E:/works/Newoahil__oh-my-cpa/11-30-t7-s2-codex`，集成分支 `Newoahil/11-30-t7-s2-codex`。
被测源码 HEAD **`b92194cd`**（`b92194cdec18e90eed3161a23f164038a28b7293`）。本报告只描述这一点源码树上的结果；门禁运行期间没有向分支合入任何后续修复，后续修复会另起一轮、另记报告，不在本文件里混入。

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

## 4. 门禁结果（待补）

## 5. 基线红对照与未跑项目（待补）

## 6. G7 在钉版 1.27.1 上的重验（待补）

## 7. 本轮之后

- S18 报的 R-5（HTTP `WriteTimeout=30s` 与批次写预算相撞）已交 S19，修复提交到达后另起一轮补合、重编新文件名并重验受影响的 Go/app/API；前端与未变化部分的通过证据可复用。因此 **`tmp/omc-lending-b92194cd.exe` 不是最终验收版**。
