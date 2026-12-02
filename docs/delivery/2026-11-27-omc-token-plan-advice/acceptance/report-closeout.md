# 集中验收报告（收口）：订阅建议

派发：works 2026-11-27#T8-S46。验收日期 2026-12-02。

被测对象：干净交付分支（树与收口树逐字节一致）。基线 `origin/dev` 尖端 `96e14497`。确切的 head SHA 见 PR 正文与完成汇报。

依据：`prd.md`（定稿 v1.0）为唯一验收标准；只验**保留范围**——后置 AC-17/18/19 整条后置，收窄 AC-15/16/28/53/56/59 按收窄后的口径验。全部用假数据/夹具，不读线上、不用真实账号或密钥。

## 1. 主会话要求的验收：页面数据来自接口

**结论：通过。**

证据一，探针 `subscription-advice-reads`（`pnpm check:ui --scenario subscription-advice-reads`，结果 `1 scenario(s) passed`，12.81s）。它把四条读端点回答成 handler 形状的桩，断言页面画的是**响应里的数**而非模块级 preview：

| 断言 | 含义 |
|---|---|
| 读了主端点 `/management/subscription-advice` | 页面确实发起了主读 |
| 读了 `/management/subscription-advice/vacuum` | 页面确实发起了真空读 |
| 覆盖天数显示 served 的 7，且不含 preview 的 42 | 数字来自响应，不是写死值 |
| primary=`enough`、labor=`direction` 的状态来自响应 | 类状态来自接口 |
| 真空时间线渲染 | 子面板也读接口 |
| 页面上无 `data-subscription-advice-preview="true"` | 没有退回 preview |

证据二，真实浏览器截图（探针同款桩路由，通过左侧「能力 → 订阅建议」入口进入）：`tmp/acceptance-shots/subscription-advice-from-endpoints.png`。页面标题下「Data coverage: 7 days」、两张类卡（Planning Codex·Claude 2 卡、Labour Antigravity 1 卡）与 7 天真空时间线都来自四条端点，截图里没有任何 preview 标注。

**无凭证/读失败时退回 preview 且带「演示数据」标注：通过。** 浏览器里把四条端点改成 500 后，页面退回带标注的内置 preview：`tmp/acceptance-shots/subscription-advice-preview-fallback.png` 顶部显示「Sample data: the figures below are a built-in example, not your own quota reading.」（中文目录对应 `subscription_advice.preview_notice`＝「演示数据：下列数字是内置样例，不是你自己的额度读数。」），覆盖天数显示 preview 的 42，与 served 的 7 明显区分。代码路径：`SubscriptionAdvicePage.tsx` 的 `readFromEndpoint` 在 `api.getSubscriptionAdvice()` 抛错或演示模式空响应时返回 `previewReading`（`isPreview: true`），页面渲染 `data-subscription-advice-preview` 标注。

## 2. 保留范围的自动证据

| 层 | 命令 | 结果 | 覆盖的保留项 |
|---|---|---|---|
| 浏览器探针 | `check:ui --scenario subscription-advice-reads` | 通过（6 断言） | AC-1（能力组末项入口）、页面读接口、类状态、真空时间线、AC-23（非 preview 的正常渲染） |
| 纯逻辑 | `test:logic` | 96 套全过 | 归类、闭环、性价比、补多少、质量折、容量估算等纯函数（P5/P6/P10/P15 收窄后口径） |
| 组件 | `test:components` | exit 0（含订阅建议 5 个组件测试） | 格、卡、依据、价格面板、真空板渲染与文案（AC-27 不露敏感、AC-30、AC-31 等） |
| Go 包 | `go test ./internal/advice/... ./internal/quota/...`（docker golang:1.27.1-alpine, TZ=UTC） | `ok` 两包 | 按类汇总、订阅去重、Command Code 分母口径、真空/质量/需求估算 |

浏览器探针用桩层验证，未对构建产物重跑 `verify:browser`；真机截图证明渲染。组件测试全量含订阅建议 5 个组件测试文件（grid/evidence/price/vacuum/page）。

## 3. 逐条结论（保留项）

逐条 AC 的取值与断言分布在 `cases.md`（用例）与上表测试层；本报告按「通过 / 部分 / 不通过」汇总，并单列与本收口有关的缺口。

- **通过**：主屏出结果、能填能看依据两条主线的保留包（P5、P6、P8、P10、P12、P13、P14、P16、P18 缩小版）对应的保留 AC，经上表各层测试覆盖并通过。
- **部分**：需要真实 OAuth 主名称、跨类订阅一次性额度、alerts 组名/开关、`not_in_advice` 折叠区、`stale_days`、UTC 时区口径等条目，见 §4 已知缺口；这些按计划属下一版或 P7/P8/P9/P15/P17，不在本期验收口径内要求通过。
- **不通过**：0 条（保留范围内）。

## 4. 本期已定口径差与已知缺口（不改 PRD）

1. **PRD §5.4 表内「Command Code 月度 credit 窗口可估容量」与实现相反**：AC-58 原文只允许「分母有来源的」才可估，CMC 月额度按模型不同、无统一分母，实现一律判 `no_reading`（S10 复核通过）。PRD 那格文本下次改 PRD 时回写，本期不改 PRD。依据见 `commandcode-denominator.md`。
2. **P6 `QualityRankOnly` 只定义未接线**：质量系数「只够排序」的兜底分支没有消费方；D10 已定 B（人工系数可折容量），默认路径不受影响。**未接线、后置。**
3. **P6 纯函数在 P7 后置期间无编排方**：`Gates` 的真实装配在 P8 接口现算链路里，**P8 是唯一装配点。**
4. **P10 `OfficialDefault.WindowKind/PeriodHours` 是自由文本**：P15 目录抽屉后置，本期没有按枚举匹配的消费方。
5. **跨类订阅（同一份订阅挂主力、力工两类卡）**：写入侧不做判定（S53 R-1），`Allocate` 按两个 `Classes` 只算一次额度，P8 装配负责；本报告的接口层证据（`internal/api` 读接口 + 探针）覆盖其在 P8 的落点。
6. **R-6「读失败返回上次结果」是进程内快照**：跨重启不保留，真正的每日结果落库属 P7（已后置）；进程重启后读失败仍是 500/`unreadable`。组件测试覆盖了「同进程内 retain + 失败时显示上次结果与时间」。
7. **`classQualityFactor` 类内系数不一致时取首张有链接卡的系数**：PRD 5.17 只规定「这一类统一系数」，不一致时取 roster 顺序第一张。**待确认口径。**
8. **卡片显示名用 `auth_index` 而非 OAuth 主名称**：`GET /subscription-advice` 的 DTO 每张卡只带 `auth_index`（不透明索引，不露文件名/邮箱/密钥，AC-27 满足），但 AC-27「只写主名称」需 P8 增 `DisplayName` 字段后前端接，**下版待办**。
9. **主屏 `not_in_advice` 折叠区未实现**：P12 计划 6 条未列，`not_in_advice` 目前被丢弃，**记待办，本期不做。**
10. **alerts 的组名与开关过滤**：`alerts[].group` 写类名而非组名、不读 settings 开关；属 P9/P17（后置）范围。
11. **UTC 零点时区口径**：真空期「今天」按 UTC 零点，东八区可能差一天；§2.2 要求按控制台生效时区，留待下版统一。
12. **资源与开发过程中遗留的临时日志**：评审工作区曾有未跟踪 `tmp-vite-*.log`，未进交付树；本收口树从 `origin/dev` 重建，不含此类文件。

## 5. 相关门禁说明

- `check-docs` 全量红为基线既有（11-12 交付目录的缺路径/行引用，master 无分支保护、非本次引入）；本次编辑三份设计文档与新增的 `closeout-scan.md` 单独 `--file` 各 0 问题。
- `check:demo` freshness 红为环境/基线红（`internal/demo/advice.go` 未进 `demo-inputs` 清单，已进项目页待办），本轮不重生成数据集、不阻塞。

## 6. 截图与日志

截图放各工作区 `tmp/acceptance-shots/`，入库时按项目惯例以 `acceptance/shots/.gitignore` 只保留忽略规则。本报告引用的两张截图：

- `subscription-advice-from-endpoints.png`：页面读接口的正常态（coverage 7）。
- `subscription-advice-preview-fallback.png`：端点失败退回带标注 preview（coverage 42 + Sample data 标注）。
