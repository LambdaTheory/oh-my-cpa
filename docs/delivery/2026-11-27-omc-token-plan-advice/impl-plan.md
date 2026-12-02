---
type: impl-plan
slug: 2026-11-27-omc-token-plan-advice
status: draft
updated: 2026-12-01
prd: ./prd.md
dispatch: works 2026-11-27#T8-S21
摘要: "订阅建议栏目的实现计划：按凭证来源把卡固定归入主力/力工两类，逐类判闭环、给性价比补订建议，另加额度真空期时间线与提醒；拆成契约、迁移、归类、需要量、真空期、闭环性价比、设定写入、API、提醒、前端骨架与五个页面块、演示探针共 19 个工作包，迁移包单列"
summary: "Implementation plan for the subscription-advice section: cards are fixed into the planning/labor classes by credential provider; each class gets a closed-loop verdict and a best-value top-up recommendation, plus a quota-vacuum timeline and alerts. Split into 19 work packages (contract, migration, classification, demand, vacuum, closure/value, settings, API, alerts, front-end shell and five page blocks, demo/probes); the migration is its own package"
---

# 实现计划：订阅建议栏目（主力 / 力工）

> 依据：同目录 prd.md（v1.0 定稿，唯一验收标准 AC-1～63）、requirements.md、review.html（评审页原型与屏序）；仓库 AGENTS.md §2/§5/§6/§7。本稿只写方案，不写业务代码、不改配置、不跑构建测试。

## 评审入口

- 先读 §0 的一页结论，再看 §2 的接口契约（P0 的产物）；术语与口径在 §3；工作包总表在 §4，逐包细节在 §5；依赖与并行度在 §6；AC-1～63 对照在 §9；上线前只读核清单在 §10；待 PM 确认在 §11；范围外观察在 §12。
- 已定的口径按定稿写：D9 = A（力工余量可补主力空档，不自动切模型或路由）、D10 = B（人工质量系数默认 1，已有量与补量同口径，TPS 只作速度参考）、六家归力工、Copilot 不参与归类。AC-20 按修订版（撤掉「去模型组」跳转）。
- AC-3/4/5/10/11/12/13/21 标「取代」，编号保留但不实现，由 AC-43/46/47/39/52/45/53 承接；§9 逐条写清去向。
- 本文件里**尚未创建的计划文件用纯文本写、不加反引号**：check-docs 会把加反引号的未创建路径判成 missing-path，基线已有 9 条这类历史和 22 条行号引用（见 §12）。功能落地后再改成反引号。
- 只给建议、不写 CPA、不读线上真实数据。凡需要写 CPA 配置或读取生产环境才能验证的设计，都停在 §11 报告，不进工作包。

## 0. 一页结论

- **分类是纯函数，不是配置。** 一张卡的类由凭证来源决定（provider 归一化后查 5.12 的映射表），写死在代码里并用表驱动测试钉住；「未归类」不是力工，页面上单列、不计进任何一类。模型组不参与分类与需要量（D8 只保留记录）。
- **一类一格，四种状态四选一。** 每类先过 D3 的数据就绪门（有卡 → 读数没全断 → 攒满 1 个完整周期 → 2 个周期且价格与额度都填），前三步任一不过就是「还不够」，过了再判闭环：不闭环才给补订建议；价格或额度缺、部分卡断更、订阅归属未确认时降级为「只给方向」。同一条降级表在页面、依据与提醒里共用一份判定。
- **闭环 = 没有顶不上的空档 ∧ 分到的额度 ≥ 需要量。** 额度按类分一次、不重复：力工先用专属额度，不够用共用；剩下的归主力；D9=A 时力工用不完的专属额度也算主力的「允许顶替额度」。缺口 = 需要量 − 分到的额度（小于 0 记 0）。需要量是按凭证实际服务的模型、近 6 个完整周期的高峰乘「下个周期用量」预期；已有量按订阅去重。
- **订阅才是计价与额度单位。** 价格、共用额度、新增份数按订阅计一次；订阅—卡归属未知（或分不清新增订阅还是同订阅加卡）时只给方向、不报价。不凭同供应商 + 同套餐名 + 同读数自动认定同一订阅。
- **空档与顶上用同一条时间线。** 每类一条共用的 7/30 天时间线，每张卡只画正卡着它的那一个整卡窗口；同一类所有卡同时没额度才是空档，主力的空档里力工有额度则标「力工顶上」、不画红底纹；实测与估算分开标，估算只取额度预测已有的结论，不另算一套、不新增上游请求。
- **每天算一次，页面读结果。** 每日任务算并落库每类每天的建议结果与每组每天因额度耗尽的失败次数（AC-28），换建议要连续 3 天成立（AC-19）；额度真空期一块每次打开按最新读数现算（AC-41）。两处口径可能差到下一次更新，契约里用 `generated_at_ms` 明确。
- **工作包与顺序。** P0 冻结契约；随后 P1（迁移）、P2（归类）、P4（Command Code 与容量）、P11（前端骨架）并行；P3、P5、P10 跟上；P6 汇合计算；P7 落每日结果，P8 收 API；P9 接飞书，P12～P17 做前端各块；P18 收演示数据、探针与文档。P1 是数据迁移包，单列并在回报里标出，本会话不派。
- **Command Code 额度分母先核准。** P4 在实现期核清 planId → 套餐 → 模型的月度 credit 分母与计费周期，只用官方公开资料与假数据；核不清就保留「估不出 / 按模型不同」的证据，绝不把官方最大值抄进读取器常量。该包完成前，Command Code 的月度百分比不进可用状态。

## 1. 依据、范围与不做

### 1.1 依据

- prd.md 的 AC-1～63 是唯一验收标准；本计划逐条对应（§9）。
- requirements.md 记录现状核实与代码事实，本计划只引用它的结论，不重复调研。
- review.html 是界面线框与屏序（第 1～4 屏主屏与窄屏、第 5 屏额度真空期、第 6 屏性价比、第 7 屏补订、第 8 屏填价格、第 9 屏套餐目录、第 10 屏位置、第 11 屏数据起点、第 12 屏提醒、第 13 屏用得少、第 14 屏决定折叠）。实现按线框，不另起样式。
- 仓库 AGENTS.md：DTO allowlist、只读优先、无 CDN、离线嵌入、非归档文档不写绝对行号、文案走 i18n。

### 1.2 本期做

- 左侧「能力」组最后一个「订阅建议」入口（可在 OMC 设置的「侧边栏入口」里隐藏）。
- 主屏两类各一格：覆盖条、够不够用、补订建议（补哪边 / 补哪张 / 补多少 / 花多少 / 得），三种样子与四种状态。
- 看依据：逐周期实测、容量估算、用到顶张数、需要量/已有量/允许顶替/缺口、性价比表、TPS 线索、更新时间与有效期。
- 额度真空期一块：共用时间线、每卡一行、空档红纹、「力工顶上」、两个去处。
- 填价格面板与套餐目录：每卡价格、得到的额度（含单位与周期）、质量系数、订阅—卡归属、预算、下个周期用量、提醒开关；目录的官方默认值、套餐名与档位校正、续费日、个人/公司。
- 页内提醒条与飞书提醒（快到期、持续用到顶、读数断了，同一件事只提醒一次）。
- OAuth 管理页页头文字入口（按类计数）。
- 每类每天的建议结果、每组每天因额度耗尽的失败次数（上线起累积）。

### 1.3 本期不做（PRD §3「不做」的实现落点）

- 不替人订、续费、付款；不写 CPA、不改路由、不动网关、不改任何凭证；不新增任何写 CPA 的接口。
- 不给单张凭证的优先级（额度拆借页的事）；不重算额度预测、额度拆借、洞察、费用与用量的结论，只放去处链接。
- 不做 TPS 自动折算质量（D10 的 C）、不做按调用点自动划类（D8 的 C）、不做补一份之后的覆盖模拟、不做「可以停/可以少订」的减订结论。
- 不做回看已出现过的空档、「将要出现空档」的提醒、订阅到期并入空档、按模型分的窗口、自动错开重置。
- 不给未接入的供应商出建议（Mistral 只进分类、不进容量）；不为需要外部套餐资料的「值得订吗」结论做调研。
- 不新增 MCP 能力；本切片只做控制台页面与既有飞书通道。

### 1.4 与相邻页面的分工

| 页面 | 回答的问题 | 本栏目怎么处理 |
|---|---|---|
| 额度预测 | 这张卡下次重置前会不会用空 | 空档的估算只取它，不另算一套（AC-22） |
| 额度拆借 | 同一家同一档的卡之间谁先用 | 部分到顶、其余有余量时放「去额度拆借」 |
| 洞察 / 费用与用量 | 花了多少、用在哪 | 需要量的按量折算读用量事实，不另建采集 |
| 套餐目录（本栏目内） | 这一型的官方默认价与额度 | 只是本栏目的一块，不是新的一级页面 |

## 2. 接口契约（P0 冻结）

下面这些名字与字段是实现期唯一可引用的一份：Go 领域类型、HTTP 字段名、TS 类型、原因码、阈值常量都按这一节落地；任何一方要改，先改本节并通知受影响的工作包。

### 2.1 Go 领域类型与存储接口

新包 internal/advice（纯计算，不碰仓库、不碰上游）：

```go
type Class string        // "primary" 主力 | "labor" 力工 | "unclassified" 未归类
type State string        // "unknown" 还不够 | "direction" 只给方向 | "advice" 完整建议 | "enough" 闭环够用
type EvidenceKind string // "measured" 实测 | "estimated" 估算 | "operator" 老板填
type GapSide string     // "primary" 补主力 | "labor" 补力工 | ""
type PriceStatus string  // "unset" 待填 | "manual" 已填待核对 | "verified" 已核对

// 原因码，前后端共用字符串；TESTING 用表驱动逐个断言
const (
  ReasonNoCard            = "no_card"
  ReasonReadingsStaleAll  = "readings_stale_all"
  ReasonReadingsStaleSome = "readings_stale_partial"
  ReasonNoFixedWindow     = "no_fixed_window"
  ReasonModelsUnknown     = "models_unknown"
  ReasonGrantMissing      = "grant_missing"
  ReasonPriceMissing      = "price_missing"
  ReasonUnitMismatch      = "unit_mismatch"
  ReasonSubscriptionUnset = "subscription_unset"
  ReasonBudgetExceeded    = "budget_exceeded"
  ReasonCapacityUnknown   = "capacity_unknown"
  ReasonPredictionUnknown = "prediction_unknown"
  ReasonUnknown           = "undetermined"
)
```

存储接口（internal/advice/store.go，只声明）：

```go
type CardRecord struct {
  AuthIndex, DisplayName, Provider, Class string
  IsPersonal, IsDisabled bool
  PlanID, PlanLabel, PlanWindowKind string
  ExpiresAtMS *int64
}
type SubscriptionRecord struct {
  ID, Label string
  PriceUSD *float64; Currency string; BillingPeriodHours float64
  GrantAmount *float64; GrantUnit string; GrantPeriodHours float64
  GrantSource string           // "official" | "operator"
  PriceStatus string; VerifiedAtMS *int64
  QualityFactor float64        // 默认 1
  HasOwnPools bool             // 有互不连通的独立池时按池分算
}
type CatalogEntry struct {     // 一型 = provider + 套餐
  Provider, PlanID, PlanName string
  WindowKind string; PeriodHours *float64
  OfficialPriceUSD *float64; OfficialGrant *float64; GrantUnit string; GrantPeriodHours *float64
  OfficialSourceURL string; OfficialCheckedOn string // "2026-11-30"
  LargerTier string              // 只记录
  RenewalAtMS *int64
  Ownership string               // "company" | "personal"
  PlanNameOverride, TierOverride string
  PriceStatus string; VerifiedAtMS *int64 // 操作员自己的确认，区别于上面官方默认值
}
type Settings struct {
  MonthlyBudgetUSD *float64       // 自然月上限；nil = 不限制、不提示
  NextPeriodUsageFactor float64   // 1.0 | 1.25 | 2.0
  Alerts struct{ Expiring, Exhausted, Stale bool }
}
type DailyResult struct {
  Day string; Class string; State string; Closed *bool
  GapSide string; PickAuthIndex string; Quantity int
  CostUSD *float64; GainWeighted *float64; BasisJSON []byte; ValidUntilMS int64
}
type CardDailyFailure struct{ Day, AuthIndex string; Count int64 }

// ListCards 需要网关，单独一个接口：repository 只有本地表、没有网关客户端。
type CardSource interface {
  ListCards(ctx context.Context) ([]CardRecord, error)
}

type Store interface {
  GetSubscription(ctx context.Context, id string) (SubscriptionRecord, bool, error)
  ListSubscriptions(ctx context.Context) ([]SubscriptionRecord, error)
  CardSubscription(ctx context.Context, authIndex string) (string, bool, error)
  PutSubscription(ctx context.Context, rec SubscriptionRecord) error
  PutCardSubscription(ctx context.Context, authIndex, subID string) error
  ListCatalog(ctx context.Context) ([]CatalogEntry, error)
  PutCatalog(ctx context.Context, rec CatalogEntry) error
  GetSettings(ctx context.Context) (Settings, error)
  PutSettings(ctx context.Context, s Settings) error
  LatestDaily(ctx context.Context, class string) (DailyResult, bool, error)
  PutDaily(ctx context.Context, r DailyResult) error
  AddDailyFailure(ctx context.Context, day, authIndex string, n int64) error
  DailyFailures(ctx context.Context, day string) (map[string]int64, error)
}
```

`Name` 只用于展示；接口里没有凭证文件名、邮箱、密钥，也没有任何写 CPA 的方法（AC-27、AC-20）。

### 2.2 HTTP 契约

全部挂在既有管理面下，鉴权沿用会话 cookie；只读接口不产生上游请求。

| 方法与路径 | 用途 | 写什么 |
|---|---|---|
| GET `/api/v1/management/subscription-advice` | 主屏 + 依据 + 提醒 + 表头覆盖天数 | 无 |
| GET `/api/v1/management/subscription-advice/vacuum` | 额度真空期一块（打开现算） | 无 |
| GET `/api/v1/management/subscription-advice/catalog` | 套餐目录 | 无 |
| GET `/api/v1/management/subscription-advice/summary` | OAuth 页页头入口的一行摘要 | 无 |
| PUT `/api/v1/management/subscription-advice/settings` | 预算、下个周期用量、提醒开关 | 只写 OMC 自己的库 |
| PUT `/api/v1/management/subscription-advice/prices` | 每卡价格、得到的额度与单位周期、质量系数、订阅—卡归属 | 只写 OMC 自己的库 |
| PUT `/api/v1/management/subscription-advice/catalog` | 套餐名/档位校正、更大的一档、续费日、归属、单项价格与额度 | 只写 OMC 自己的库 |

GET 主接口响应（字段名即 wire 名称，全部 snake_case）：

```json
{
  "generated_at_ms": 1764550000000,
  "coverage_days": 42,
  "window_days": 7,
  "classes": [
    {
      "class": "primary",
      "providers": ["codex", "claude"],
      "card_count": 2,
      "state": "advice",
      "closed": false,
      "readiness": {
        "slowest_cycles": 3,
        "days_to_next": 0,
        "stale": {"all": false, "count": 0, "days": 0}
      },
      "coverage": [{"from_ms": 0, "to_ms": 0, "kind": "covered|gap|labor_covers", "evidence": "measured|estimated"}],
      "topped": {"measured": {"n": 3, "m": 1}, "estimated": {"n": 3, "m": 0}},
      "suggestion": {
        "side": "primary",
        "card": "card-a",
        "subscription": "sub-team",
        "quantity": 1,
        "cost_usd": 100,
        "gain_weighted": 300,
        "gain_raw": 300,
        "budget_exceeded": false
      },
      "downgrade": {"reasons": [], "needs_price": false, "needs_refresh": false},
      "evidence": {
        "cycles": [{"period": "weekly", "ends_at_ms": 0, "used_percent": 88, "topped": {"n": 3, "m": 1}}],
        "capacity": [{"auth_index": "card-a", "window": "weekly", "tokens": 1200000, "error_percent": 5.3, "reason": ""}],
        "demand": {"need_weighted": 150, "held_weighted": 120, "borrowed": 60, "gap": 20, "missing_models": false},
        "economics": [{"auth_index": "card-a", "price_usd": 100, "grant": 300, "grant_unit": "usd", "grant_period": "month", "quality": 1, "ratio": 3.0, "effective": 3.0, "selected": true}],
        "tps": [{"auth_index": "card-a", "model": "gpt-5", "tps": 42.5, "samples": 120}],
        "underused": [{"auth_index": "card-e", "uses": [6, 4], "reason": "not_called", "detail": "0 calls in OMC", "lending_link": false}],
        "updated_at_ms": 1764540000000,
        "valid_until_ms": 1765140000000
      }
    }
  ],
  "unclassified": {"providers": ["some-plugin"], "card_count": 1},
  "not_in_advice": [{"auth_index": "card-x", "reason": "metered|no_reading|personal"}],
  "alerts": [{"kind": "expiring|exhausted|stale", "group": "Codex Pro", "data": {"n": 2, "m": 1, "date": "2026-12-08", "days": 3}}],
  "settings_summary": {"budget_usd": 0, "next_period": "same", "alerts": {"expiring": true, "exhausted": true, "stale": true}}
}
```

补充约定：

- `providers` 是解释「这类来自哪几家」的完整列表；`unclassified` 单独一块，不进任何类的 `card_count`。
- `state` 只有四种，一格任何时刻只有一种（AC-43、AC-52）：`unknown`（还不够：进度条或读数断了等）、`direction`（只给方向）、`advice`（完整建议，`closed=false`）、`enough`（闭环够用，`closed=true`）。
- `closed` 只在 `state != "unknown"` 时非 null；`state=enough` 时 `suggestion` 为 null 或空对象，页面不渲染补订块；`state=direction` 且 `closed=true` 时同样没有补订块，只写够用与降级按钮。
- 金额一律美元、字段名带 `_usd`；币种与周期是价格行的一部分，不设全局单位（AC-59）。
- 「得」同时给 `gain_weighted`（加权比较值）与 `gain_raw`（原始额度），两者分开显示（AC-61）。
- `evidence.underused[].lending_link` 只在原因为「没被轮到」时为 true（AC-57）。
- 所有时间戳是 epoch 毫秒；日粒度按控制台生效时区（AC-19、非功能需求）。

GET `/vacuum` 响应：

```json
{
  "generated_at_ms": 1764550000000,
  "window_days": 7,
  "today_ms": 1764547200000,
  "classes": [
    {"class": "primary", "card_count": 2,
     "lanes": [{"auth_index": "card-a", "state": "ok|exhausted|estimated|rolling|stale",
                "segments": [{"from_ms": 0, "to_ms": 0, "kind": "available|exhausted|exhausted_estimated|rolling",
                              "label": "重置 12-05 09:00"}]}],
     "usable": [{"at_ms": 0, "count": 2}],
     "gaps": [{"from_ms": 0, "to_ms": 0, "evidence": "measured|estimated"}],
     "labor_covers": [{"from_ms": 0, "to_ms": 0, "evidence": "measured|estimated"}],
     "actions": ["stagger", "lending"]}
  ]
}
```

`gaps` 只含顶不上的空档（主力里力工也没额度的段也在其中）；被 `labor_covers` 覆盖的段不出现（AC-33、AC-44）。

GET `/summary` 响应只有一行摘要所需：

```json
{"needs_topup_classes": 1, "unreadable": false}
```

对应页头三种文案：`needs_topup_classes>0` → 「订阅建议 · N 类要补」；`>0` 为 0 或 `unreadable` → 只写「订阅建议」；`unreadable` 为 true 时也回落到「订阅建议」（AC-53）。

#### 2.2.1 三个写接口的请求体

三个 PUT 只写 OMC 自己的表，不写 CPA、不改路由、不动凭证；清空一项发 `null`，不靠省略字段表达（省略会被读成「保持原值」）。TS 类型名与本节的请求体名一一对应，前端面板与后端 handler 只引用这一份。

PUT `/settings` → `SettingsPutRequest`

```json
{"monthly_budget_usd": null, "next_period": "same",
 "alerts": {"expiring": true, "exhausted": true, "stale": true}}
```

| 字段 | 类型 | 含义 |
|---|---|---|
| `monthly_budget_usd` | number \| null | 自然月预算上限；null = 不限制、不提示超预算 |
| `next_period` | `"same"` \| `"more"` \| `"double"` | 下个周期用量预期，对应 1.0 / 1.25 / 2.0 |
| `alerts.expiring` / `.exhausted` / `.stale` | bool | 三项提醒开关；默认都开 |

PUT `/prices` → `PricesPutRequest`

```json
{"subscriptions": [{"id": "sub-01", "label": "Team", "price_usd": 100,
                    "currency": "USD", "billing_period_hours": 720,
                    "grant_amount": 300, "grant_unit": "usd", "grant_period_hours": 720,
                    "quality_factor": null, "price_status": "manual", "verified_at_ms": null}],
 "cards": [{"auth_index": "card-a", "price_usd": null, "currency": "USD",
            "billing_period_hours": 720, "grant_amount": null, "grant_unit": "usd",
            "grant_period_hours": 720, "quality_factor": null, "subscription_id": "sub-01"}],
 "new_subscriptions": []}
```

| 字段 | 类型 | 含义 |
|---|---|---|
| `subscriptions[]` | `SubscriptionInput` | 一份订阅的价格与额度，写一次；同订阅的卡共用，不按卡张数重复 |
| `subscriptions[].id` | string \| null | OMC 生成的订阅 id；null 表示随 `new_subscriptions` 新建 |
| `subscriptions[].label` | string | 自由文本名，仅用于展示 |
| `subscriptions[].price_usd` / `grant_amount` | number \| null | 价格与得到的额度；null = 待填 |
| `subscriptions[].currency` / `grant_unit` | string | 币种与额度单位，跟着各订阅官方的说法走 |
| `subscriptions[].billing_period_hours` / `grant_period_hours` | number | 计费周期与额度周期（小时）；0 表示默认每月 |
| `subscriptions[].quality_factor` | number \| null | 质量系数；null 按 1 |
| `subscriptions[].price_status` | `"unset"` \| `"manual"` \| `"verified"` | 价格状态；官方默认值不算这三种 |
| `subscriptions[].verified_at_ms` | number \| null | 已核对的时刻 |
| `cards[]` | `PriceCardInput` | 每张卡的单独覆盖值；卡上不填就不覆盖订阅值 |
| `cards[].auth_index` | string | 凭证索引，不出现文件名、邮箱或密钥 |
| `cards[].subscription_id` | string \| null | 订阅—卡归属；null = 归属未确认，只给方向不报价 |
| `new_subscriptions[]` | `SubscriptionInput` | 本次面板里「新建订阅」产生的订阅，与 `subscriptions` 同构 |

PUT `/catalog` → `CatalogPutRequest`

```json
{"entries": [{"provider": "claude", "plan_id": "max-20x",
              "plan_name_override": "Max 20x", "tier_override": "20x",
              "larger_tier": "", "renewal_at_ms": null, "ownership": "company",
              "price_usd": null, "grant_amount": null, "grant_unit": "usd",
              "grant_period_hours": 720, "price_status": "unset", "verified_at_ms": null}]}
```

| 字段 | 类型 | 含义 |
|---|---|---|
| `entries[]` | `CatalogEntryInput` | 一行一型（provider + planId）的校正与覆盖值 |
| `provider` / `plan_id` | string | 行键；官方默认值与来源链接不回传，按这两项在服务端取 |
| `plan_name_override` / `tier_override` | string | 套餐名与档位校正；空 = 沿用读到的名字 |
| `larger_tier` | string | 更大的一档，只记录，不参与建议 |
| `renewal_at_ms` | number \| null | 续费日；null = 待填 |
| `ownership` | `"company"` \| `"personal"` | 归属；默认 company，不额外打标签 |
| `price_usd` / `grant_amount` / `grant_unit` / `grant_period_hours` | 同订阅 | 覆盖官方默认值；null = 仍用官方默认值 |
| `price_status` / `verified_at_ms` | 同订阅 | 价格状态与核对时刻 |

### 2.3 TS 类型与页面挂载

web/src/types/subscriptionAdvice.ts（P0 独占）导出上面三个响应的类型，字段名逐字对应；金额字段 `number | null`，未知一律 `null`，**不用 0 冒充未知**。三个写接口的请求体是 §2.2.1 定义的 `SettingsPutRequest`、`PricesPutRequest`、`CatalogPutRequest`（内嵌 `SubscriptionInput`、`PriceCardInput`、`CatalogEntryInput`、`NextPeriod`），不加 `Advice` 前缀，与同文件的读类型区分；P0 只冻结这几个类型的字段名，handler 与面板在各自包里落地。

web/src/types/subscriptionAdviceMount.ts（P11 创建并独占，见 §4 与 §6.2）照既有 QUOTA_LENDING 挂载模块的写法：

```ts
export const SUBSCRIPTION_ADVICE_PATH = '/subscription-advice';
export const SUBSCRIPTION_ADVICE_NAV_LABEL_KEY = 'nav.subscription_advice';
export const SUBSCRIPTION_ADVICE_BACK_LABEL_KEY = 'common.back';
```

### 2.4 阈值与初值（实现内常量，面板不开放修改）

| 名称 | 初值 | 出处 |
|---|---|---|
| 读数断更判定 | 3 天 | AC-9 |
| 判断窗口 | 每卡周期不短于 24 小时的最长标准窗口 | 5.2 |
| 只给方向门槛 | 满 1 个完整周期 | AC-8 |
| 完整建议门槛 | 满 2 个完整周期且价格与得到的额度都填 | AC-8 |
| 高峰 | 近 6 个完整周期（不足则全部）偏高一半的平均 | 5.1 |
| 用得少 | 近 2 个完整周期周期末用量都低于 20% | AC-57 |
| 调用失败 | 失败尝试占该卡两周期全部尝试一半以上 | AC-57 |
| 没被轮到 / 没调用 | 该类其余卡与这张卡的成功请求都不超过 1 次才算「没调用」；有零星流量又对不上原因时写「判断不了」 | AC-57、5.15 |
| 快到期提醒 | 到期前 7 天 | AC-17 |
| 持续用到顶提醒 | 连续 2 个完整周期 | AC-17 |
| 换建议稳定期 | 连续 3 次更新（3 天）一致 | AC-19 |
| 周期折算 | 月按 30 天、周按 7 天 | 5.1 |
| 并列阈值 | 有效比例相差小于 0.05 | AC-46 |
| 容量估算最小已用 | 5% | 5.4 |
| 容量估算已定价占比 | 95% | 5.4 |
| 分配到主力的顶替额度 | 力工专属额度用不完的部分 | AC-45、5.14 |

这些值做成一个 internal/advice/limits.go 里的常数组（P0 定义，P2/P5/P6/P7/P11 只读），避免各处各写一份。

## 3. 计算口径

### 3.1 归类（AC-42、AC-62）

`ClassifyProvider(provider)` 只认归一化后的 provider：`internal/advice` 自带一张 provider 别名表（小写、去空白，再把 `chatgpt`/`anthropic`/`cmc`/`opc` 这类写法折到表键），映射表在同一个包里独立一份，不依赖模型组，**也不 import `quota`**。R1 之后 `internal/quota` 引用 `internal/advice` 的容量阈值，因此依赖方向只能是 quota→advice；advice 若反向 import quota 就成了循环。

| provider | 类 |
|---|---|
| codex、claude | primary |
| commandcode、opencode、ollama、antigravity、kimi / kimi-ai、xai、devin、meta、Mistral Vibe（按归一后的 type/provider 串） | labor |
| 其余、插件新注册、unknown | unclassified |

一张卡只进一类；「未归类」不是力工。模型组不参与，也不需要类别标记；D8 的两个组只作记录。Copilot 不是 OMC 的凭证来源，映射表里没有它，也不单列一行。

### 3.2 数据就绪与降级（AC-8、AC-9、AC-47）

一类的判定顺序固定，跑完才判闭环：

1. 这一类有卡吗（按 provider 归类后的卡数 > 0）；没有 → 写「这一类还没有卡」，有未归类凭证另写一行。
2. 这一类里可判定的卡读数是不是全断更（最新读数距今 > 3 天）；全断 → 「读数断了 N 天」+ 去刷新额度。
3. 这一类里攒得最慢的那张卡数完整周期：不到 1 个 → 进度条 + 「还差 N 天」；满 1 个不足 2 个 → 只给方向（行末「再攒 N 天」）。
4. 满 2 个周期后看降级条件：有病卡读数断更、价格/得到的额度缺、额度单位不同且无官方换算、订阅—卡归属未确认 → 只给方向；否则给完整建议。

降级只看条件，不写原因句；按钮按需要给「填价格」或「去刷新额度」。

### 3.3 需要量、已有量与额度分配（AC-45、AC-51、AC-54、AC-63）

- **需要量**：这一类的卡实际服务的模型（读取时从网关取，不落库；读不到记 `models_unknown`，写「判断不了」）在近几个完整周期按量折算的用量，取高峰，乘「下个周期用量」预期（同现在 = 1.0，略增 = 1.25，翻倍 = 2.0）；按订阅周期汇总，月 30 天、周 7 天折算。
- **已有量**：这一类各订阅「得到的额度」之和，按订阅去重：同一份订阅挂多张卡只算一份；一份订阅有独立互不连通的池时按池分算。
- **分到的额度**：每份额度只分一次。先算力工：力工需要量从力工专属额度出，不够用共用额度；剩下的（共用里没用掉的 + D9=A 时力工专属里用不完的）归主力，就是主力的「允许顶替额度」；力工没有顶替额度。同一份订阅的卡分属两类时，这份额度只进同一份额度账，两类之和不超过它。
- **缺口** = 需要量 − 分到的额度，小于 0 记 0。
- **质量口径**：需要量、已有量、分到的额度、缺口都按各自的系数折到同一参照（D10=B）；原始量与加权值分开存、分开显示。

### 3.4 闭环与补订（AC-45、AC-46、AC-49、AC-50、AC-61）

- **闭环** = ① 看的时间范围内没有顶不上的空档，且 ② 分到的额度（加权）≥ 需要量（加权）。两条都要算；先算力工再算主力。
- **补哪张**：这一类里有效比例最高的一张（换购比例 = 得到的额度 ÷ 花的钱；有效比例 = 换购比例 × 质量系数）。相差小于 0.05 算并列：取质量系数高的 → 取份数少的 → 取排在前面的。
- **补多少** = ⌈加权缺口 ÷（每份额度 × 对应质量系数）⌉，至少 1 份；缺口为 0 但有顶不上的空档时也补 1 份接空档。
- **花多少** = 份数 × 被选中那张卡所属订阅的单价；同一份订阅只乘一次，不按卡数翻倍。
- **得** = 份数 × 每份额度 × 质量系数（加权）与份数 × 每份额度（原始）并列。
- **订阅归属未知**或分不清新增订阅还是同订阅加卡 → 只给补哪一边，不报价（AC-60）。
- 单位不同又没有官方换算的卡不排序、不参与选卡，写「单位不同，不能直接比」；有官方换算的（如 Copilot 1 AI credit = 0.01 美元）才换。

### 3.5 额度真空期（AC-31～AC-41、AC-44）

- 时间线从昨天起往后 7 天，可切到 30 天；今天一条竖线；每张卡只画正卡着它的那一个整卡窗口（已到顶的优先，都没到顶画预计最先到顶的）；5 小时窗口画成最小可见宽度并标钟点，月窗口超出右边缘画到边缘并标重置日期。
- 「没额度」按 AC-35 的 C：整卡窗口已到顶（实测）、预计撑不到重置（估算）、冷却中且读得到恢复时刻、已停用；从那一刻到该窗口重置点。
- 同一类所有卡同时没额度的一段是空档；主力的空档里力工有额度则标「力工顶上」，不画红底纹；力工的空档一律保留。
- 滚动窗口不画条，只在已到顶时画无终点虚线条；读数过期的卡画灰色虚线条，不参与判断；整类过期只写读数断了，部分过期按其余的卡算并保留虚线条。
- 估算只取额度预测已有的窗口判断，不另算一套、不新增上游请求。

### 3.6 提醒（AC-17、AC-18）

- 快到期：到期前 7 天；到期日只有 Codex、Devin 读得到，读不到又没填续费日的不提醒。
- 持续用到顶：连续 2 个完整周期这一组有卡用到顶，写「N 张里 M 张」。
- 读数断了：超过 3 天；断了的卡先不参与所在类的判断。
- 同一件事只提醒一次，恢复后再出现才再提醒；页内一条提醒条每件事一行，飞书沿用现有通道一张卡列出这几件事并带「打开订阅建议」。

### 3.7 用得少与到顶张数（AC-56、AC-57）

按 5.15 的次序判原因：已停用 → 没额度 → 冷却中 → 调用失败 → 没被轮到 → 没调用；排除某一项要用的数据缺了就写「判断不了」，不越过它往下判。「额度有余」只出现在没被轮到、没调用里。到顶一律带「N 张里 M 张」，实测与估算分开数；还没有结论的类不写这一行。

### 3.8 每日更新与有效期（AC-19、AC-28、AC-29）

- 每日任务每类算一次、落库一份结果（闭环与否、补哪一边/哪张/多少、依据摘要），另落每组每天的额度耗尽失败次数。
- 建议「有效到」= 这一类最早到期那张卡的到期日；读不到则按下一个完整周期末。
- 新的建议要连续 3 次更新成立才替换旧的；页面与提醒读同一份结果。
- 页面读结果，不触发额度刷新；额度真空期一块每次打开按最新读数现算。

## 4. 工作包总表

包之间文件归属不重叠；依赖只写真正的先后，无环。P1 是数据迁移包（单列，见 §8.1），本会话不派。每个包 1～2 天，估时按单人日。

下表「承接 AC」一列由 §9 的验收主责机械生成，只用于派工时看一个包做完会推进哪些条；**验收口径以 §9 为准**——某条 AC 的完成与否按它的主责包判定，承接包单独合入不等于该 AC 已验收。

| 包号 | 职责 | 文件归属 | 依赖 | 承接 AC | 估时 |
|---|---|---|---|---|---|
| P0 | 冻结契约：领域类型、原因码、阈值常量（唯一来源）、存储接口、wire 类型（3 个 GET 响应 + 3 个 PUT 请求体） | internal/advice/types.go、internal/advice/limits.go、internal/advice/store.go、web/src/types/subscriptionAdvice.ts | — | 契约包，无独立验收 AC；验收见 §9 各 AC | 1d |
| P1 | **数据迁移包**：订阅建议自己的表与存储实现（订阅—卡归属、价格/额度/质量、目录、设定、每日结果、每日耗尽失败次数） | migrations/073_subscription_advice.sql、internal/repository/advice_store.go、internal/repository/advice_store_test.go、internal/repository/advice_migration_test.go | P0 | AC-28、AC-51、AC-55、AC-60 | 2d |
| P2 | 归类与数据就绪：provider→类纯函数、读数断更、完整周期计数、降级条件 | internal/advice/classify.go、internal/advice/readiness.go 及各自 _test.go | P0 | AC-8、AC-9、AC-42、AC-47、AC-62 | 1.5d |
| P3 | 需要量口径：按类用量高峰、周期折算、TPS 汇总、订阅去重后的用量分摊、用得少原因判定 | internal/advice/demand.go、internal/advice/tps.go、internal/advice/lowuse.go、internal/repository/advice_usage.go 及各自 _test.go | P0、P1 | AC-50、AC-54、AC-57 | 2d |
| P4 | Command Code 额度分母核准 + 容量估算扩面 | internal/quota/commandcode.go、internal/quota/capacity.go、internal/quota/capacity_scope.go、internal/quota/allowlist_test.go 及对应 _test.go、internal/api/management_quota_capacity.go、docs/delivery/2026-11-27-omc-token-plan-advice/commandcode-denominator.md | P0 | AC-7、AC-29、AC-58 | 2d |
| P5 | 额度真空期与顶上：多卡多窗口同一时间线、空档、力工顶上、滚动窗口与过期处理、用到顶张数 | internal/advice/vacuum.go、internal/advice/vacuum_test.go | P0、P2 | AC-22、AC-32、AC-33、AC-34、AC-35、AC-36、AC-37、AC-38、AC-41、AC-44、AC-56 | 2d |
| P6 | 闭环、额度分配、补订与性价比 | internal/advice/closure.go、internal/advice/value.go、internal/advice/quality.go 及各自 _test.go | P0、P2、P3、P5 | AC-16、AC-45、AC-46、AC-47、AC-49、AC-50、AC-51、AC-54、AC-60、AC-61、AC-63 | 2d |
| P7 | 每日任务与提醒判定：每日算一次并落库、3 天稳定期、有效期、三种提醒与去重 | internal/operations/advice.go、internal/operations/advice_alerts.go 及各自 _test.go、internal/app/app.go | P1、P3、P6 | AC-17、AC-19、AC-28、AC-29 | 2d |
| P8 | 只读管理接口：主屏、真空期、目录读取、OAuth 摘要、路由注册与 demo 策略 | internal/api/subscription_advice.go、internal/api/subscription_advice_test.go、internal/api/handler.go、internal/api/demo_policy.go、internal/api/demo_export_test.go | P10 | AC-2、AC-6、AC-20、AC-22、AC-23、AC-27、AC-29、AC-53 | 2d |
| P9 | 飞书提醒卡片 | internal/feishu/subscription_advice.go、internal/feishu/subscription_advice_test.go、internal/api/feishu.go | P7 | AC-17、AC-18、AC-56 | 1d |
| P10 | 设定写入与目录官方默认值 | internal/api/subscription_advice_settings.go、internal/api/subscription_advice_settings_test.go、internal/advice/catalog_defaults.go、internal/advice/catalog_defaults_test.go | P0、P1 | AC-14、AC-15、AC-16、AC-48、AC-55、AC-59 | 2d |
| P11 | 前端骨架：挂载模块、导航条目、路由/预加载、页面外壳、页头、空状态、全量文案、字号与主题基线 | web/src/types/subscriptionAdviceMount.ts、web/src/components/common/navigation.tsx、web/src/App.tsx、web/src/routePages.ts、web/src/routePreload.ts、web/src/i18n/index.tsx、web/src/i18n/locales/ms.ts、web/src/i18n/locales/zh-Hant.ts、web/src/pages/subscriptionAdvice/SubscriptionAdvicePage.tsx、web/src/pages/subscriptionAdvice/page.module.css、web/tests/subscription-advice-page.component.test.tsx | P0 | AC-1、AC-2、AC-23、AC-24、AC-25、AC-26、AC-27 | 2d |
| P12 | 主屏两类格 | web/src/pages/subscriptionAdvice/ClassGrid.tsx、ClassCard.tsx、CoverageBar.tsx、Suggestion.tsx、grid.module.css、scripts/test-subscription-advice-grid.ts、web/tests/subscription-advice-grid.component.test.tsx | P11 | AC-8、AC-9、AC-24、AC-25、AC-27、AC-30、AC-42、AC-43、AC-44、AC-46、AC-47、AC-52、AC-56 | 2d |
| P13 | 看依据与性价比 | web/src/pages/subscriptionAdvice/EvidencePanel.tsx、EconomicsTable.tsx、UnderusedRows.tsx、evidence.module.css、scripts/test-subscription-advice-evidence.ts、web/tests/subscription-advice-evidence.component.test.tsx | P11 | AC-6、AC-7、AC-25、AC-27、AC-30、AC-49、AC-50、AC-56、AC-57 | 1.5d |
| P14 | 填价格面板 | web/src/pages/subscriptionAdvice/PricePanel.tsx、pricePanel.module.css、scripts/test-subscription-advice-price.ts、web/tests/subscription-advice-price.component.test.tsx | P11、P10 | AC-14、AC-24、AC-25、AC-27、AC-30、AC-48、AC-60 | 2d |
| P15 | 套餐目录 | web/src/pages/subscriptionAdvice/CatalogDrawer.tsx、catalog.module.css、scripts/test-subscription-advice-catalog.ts、web/tests/subscription-advice-catalog.component.test.tsx | P11、P10 | AC-15、AC-16、AC-24、AC-25、AC-27、AC-30、AC-59 | 2d |
| P16 | 额度真空期一块 | web/src/pages/subscriptionAdvice/VacuumBoard.tsx、vacuum.module.css、scripts/test-subscription-advice-vacuum.ts、web/tests/subscription-advice-vacuum.component.test.tsx | P11、P8 | AC-24、AC-25、AC-27、AC-30、AC-31、AC-32、AC-33、AC-34、AC-36、AC-37、AC-38、AC-39、AC-40、AC-44 | 2d |
| P17 | 提醒与入口：页内提醒条、OAuth 页页头文字入口、页首个人/公司切换的联动 | web/src/pages/subscriptionAdvice/AlertBar.tsx、web/src/pages/oauthManagement/SubscriptionAdviceEntryLink.tsx、web/src/pages/oauthManagement/OAuthManagementPage.tsx、web/tests/subscription-advice-entry.component.test.tsx | P11、P8 | AC-17、AC-18、AC-25、AC-27、AC-30、AC-53 | 1.5d |
| P18 | 演示、探针与文档收口 | internal/demo/advice.go、internal/demo/seed.go、internal/demo/fixture.go、deploy/cloudflare/data/responses.json、scripts/acceptance/probes/subscriptionAdvice.mjs、scripts/acceptance/scenarios.mjs、scripts/acceptance/probe.mjs、docs/architecture.md、docs/testing.md、docs/operations.md、PRODUCT.md、README.md、README.zh-CN.md | P8、P12、P13、P14、P16 | AC-20 | 2d |

合计约 34.5 人日；两条最长链是 P0→P1→P3→P6（后端）与 P0→P11→P12/P16（前端），可并行推进。

## 5. 逐包细节

### P0 契约（1d，无依赖）

**做什么**

1. 在 internal/advice 建类型、原因码、阈值常量与存储接口（§2.1）；包内不 import 仓库、不 import upstream，纯数据。
2. 在 web/src/types/subscriptionAdvice.ts 落三个响应的 TS 类型（§2.2/§2.3），未知一律 `null`。
3. 冻结 wire 字段名；之后任何增删字段先改本节再改代码。
4. 常量单处：`go test ./internal/advice/` 里只断言本包常量自洽（原因码唯一、类与状态互异、limits 有序），并断言确实只有 P0 一个定义源；`internal/quota` 的 `capacity.go` 改为引用 `advice.CapacityMinUsedPercent` / `advice.CapacityMinPricedShare`，advice 不反向 import quota。
5. 写接口的 wire 类型同批冻结：`SettingsPutRequest`、`PricesPutRequest`、`CatalogPutRequest` 三个请求体（§2.2）。

**自测**：`go test ./internal/advice/`（只测常量与类型自洽）、`go build ./...`、`pnpm type-check` 确认 TS 类型可被引用。provider→类的表驱动测试属 P2（`classify.go` 随 P2 落地，见 P2 自测行），不在本包。

### P1 数据迁移 + 存储（2d，依赖 P0；**迁移包，单列，本会话不派**）

**做什么**

1. 新迁移 073（只前向、不改已应用的 069～072）：
   - `advice_subscriptions`：id、label、price_usd、currency、billing_period_hours、grant_amount、grant_unit、grant_period_hours、grant_source、price_status、verified_at_ms、quality_factor 默认 1、has_own_pools、timestamps。
   - `advice_card_subscriptions`：auth_index 主键、subscription_id；用于按订阅去重。
   - `advice_catalog`：provider + plan_id 主键、plan_name、window_kind、period_hours、官方价格/额度/单位/周期、official_source_url、official_checked_on、larger_tier、renewal_at_ms、ownership 默认 company、plan_name_override、tier_override。
   - `advice_settings`：单行；预算、下个周期用量、提醒开关。门槛不在这里——阈值是实现内常量（`limits.go`），面板不开放修改，库里的行只覆盖这三项。
   - `advice_daily_results`：day + class 主键、state、closed、gap_side、pick_auth_index、quantity、cost_usd、gain_weighted、basis_json、valid_until_ms。
   - `advice_daily_failures`：day + auth_index 主键、count。
   - 索引：`advice_daily_results(class, day)`、`advice_daily_failures(day)`。
2. 存储实现只走 `Store` 接口，`Put*` 幂等；`GetSettings` 无行时返回默认值，`List*` 空表返回空切片不是错误。
3. 迁移测试：新库一次建全、旧库升级后既有表不动、重复执行幂等；回滚说明写在迁移头注释（前向修复，不改已应用迁移）。

**自测**：`go test ./internal/repository/ -run Advice`；手工 `pnpm dev` 起库后确认表存在。**风险**：迁移一旦合入不可回改，见 §8.1。

### P2 归类与数据就绪（1.5d，依赖 P0）

**做什么**

1. `ClassifyProvider`：provider 归一（含别名折叠）后按 3.1 的映射表固定归类；表驱动覆盖 11 家 + 别名 + unknown + 插件串，断言未归类不是 labor、Copilot 不归类。**该表驱动测试在本包落地，不在 P0**（P0 只测常量单处）。
2. `Readiness`：给定卡的读数时间与周期列表，算①有没有卡、②是否全部断更（>3 天）、③最慢卡满几个完整周期、④部分断更计数、⑤降级原因码。
3. 完整周期定义：两端都有读数的窗口，周期不短于 24 小时；滚动窗口不参与数周期。
4. 不做渲染、不读库：输入是卡与读数切片。

**自测**：`go test ./internal/advice/ -run 'Classify|Assess|Judge'`；用例覆盖 11 家与别名、未归类与 Copilot、0/1/2 个周期边界、恰好 3 天、全断与部分断、断更卡不进周期计数、没有固定窗口、模型读不到。

### P3 需要量、TPS 与用得少（2d，依赖 P0、P1）

**做什么**

1. `Need`：按类凭证实际服务的模型取周期内用量（复用 `repository.QueryUsageFacts` 与额度窗口用量口径），按订阅周期折算（月 30 天、周 7 天），取近 6 个完整周期高峰；乘下个周期预期。
2. 订阅去重：同一订阅挂多张卡只算一次用量与额度；分属两类的同一份订阅按用量占比分摊并标估算。
3. `TPS`：按（模型，卡）汇总；口径先用「总输出 ÷ 总耗时」的加权值并在依据里标样本数与口径，逐请求平均作为备选留常量；过滤失败、预热、零输出（请求明细保留期内），过期样本不参与。
4. `LowUse`：近 2 个完整周期周期末用量 < 20% 才判；按 5.15 的次序判原因，缺数据写 `undetermined`；「没被轮到」要求优先级低于同类的其余卡且成功请求远少。
5. 所有金额与折算写「按量折算」，不写「花了」「账单」。

**自测**：`go test ./internal/advice/ -run 'Need|TPS|LowUse'`、`go test ./internal/repository/ -run AdviceUsage`；用例覆盖单卡/多卡同订阅、跨类订阅、读不到模型、失败明细过期、零样本。

### P4 Command Code 分母 + 容量扩面（2d，依赖 P0）

**做什么**

1. **前置核准**（完成前 Command Code 月度百分比不进可用状态）：
   - 核 planId 集合与官方页面（GOAT/Pro/Max/Ultra/Teams）对应关系，核每个套餐的计费周期与「按模型不同」的月额度；
   - 只用公开官方资料与本仓库假夹具，不碰生产凭证、不调 cpa-buddy；
   - 结论二选一：① 表有可信来源 → 修正 `commandCodePlanAllowances` 并加来源注释与假数据测试；② 来源不足 → 保留原表作下界、月度百分比标「按模型不同，估不出绝对分母」，并把证据写进 commandcode-denominator.md。
2. 容量估算扩面：`SupportsWindowCapacity` 放行 OpenCode Go 每周/每月、Command Code 5 小时/每周；Command Code 月度 credit 窗口的分母按模型不同、没有套餐统一值，不进可估名单，记 `no_reading` 并带出原因（额度窗口这条线沿用 `CapacityReasonNoReading`，不用 advice 包的 `capacity_unknown` 词表）。
3. 统一 token/credit/百分比三种写法与误差（含月窗口 720 小时近似计入误差）；credit 与美元只认官方换算。

**自测**：`go test ./internal/quota/ -run 'Capacity|CommandCode|Allowlist'`；用例用假 payload 覆盖每周 168h、每月 720h、5 小时、剩余 credit、没有分母、滚动窗口估不出。

### P5 额度真空期与顶上（2d，依赖 P0、P2）

**做什么**

1. `Timeline`：输入每卡的整卡窗口读数、额度预测结论、冷却恢复时刻、停用与过期标记；输出每卡分段与每类空档。
2. 每卡只画一个窗口（已到顶优先，否则预计最先到顶）；5 小时、每周、每月各自缩放规则。
3. 顶上：主力的空档里力工仍有额度的段标 `labor_covers`，不画空档；力工空档一律保留；方向单向。
4. 实测/估算分开：到顶实测、预计撑不到重置估算；含估算的空档标估算；估算只取预测结论。
5. 滚动窗口只在已到顶时画无终点段；过期卡不参与，整类过期给读数断了。
6. 到顶张数：每类实测/估算各一对 `(n, m)`。

**自测**：`go test ./internal/advice/ -run 'Vacuum|Timeline|Topped'`；用例覆盖空档/被覆盖/顶上、5 小时细缝、月窗口出界、滚动、过期整类与部分、预测不出、7/30 天窗口。

### P6 闭环、分配与性价比（2d，依赖 P0、P2、P3、P5）

**做什么**

1. `Allocate`：力工先用专属、不够用共用；剩余归主力；D9=A 时力工专属结余并入主力顶替额度；同一订阅只分一次。
2. `Closure`：① 无顶不上空档 ∧ ② 分到额度（加权）≥ 需要量（加权）；两条都算，先力工后主力；缺口 < 0 记 0。
3. `Value`：换购比例、有效比例、排序、0.05 并列取舍、单位不同不排序、官方换算白名单。
4. `TopUp`：选卡、份数（向上取整、至少 1）、金额（同一订阅只乘一次）、得（加权与原始并列）；订阅归属未知 → 只给 side。
5. `Quality`：需要量/已有量/缺口/补量同系数折算；原始量与加权值分开；系数只能排序时只出排序不出份数。

**自测**：`go test ./internal/advice/ -run 'Allocate|Closure|Value|TopUp|Quality'`；用例覆盖 PRD 的两组验算（主力 100/需要 150、力工 200/需要 120；跨类订阅 100 各需 60）、0.3 临界点、并列三条取舍、缺价格/缺额度/未归属降级。

### P7 每日任务、稳定期与提醒判定（2d，依赖 P1、P3、P6）

**做什么**

1. 每日任务：控制台时区每天一次，按类算 P6 结果并落 `advice_daily_results`；同时把当天每组额度耗尽失败次数落 `advice_daily_failures`。
2. 稳定期：新结论（闭环与否、补哪一边）连续 3 次一致才替换；未满 3 次沿用上一条并保留「依据已更新」的时间。
3. 有效期：按类最早到期卡；读不到按下一周期末。
4. 提醒判定：三种情形 + 去重（同一件事只提醒一次，恢复后再出现才再提醒）；到期日读不到又没填续费日不出快到期。
5. app 装配：把任务与飞书通道接进现有启动流程，失败降级记日志、不影响主进程。

**自测**：`go test ./internal/operations/ -run Advice`；用例覆盖 3 天稳定、跨天重启不重复、提醒去重/恢复、有效期兜底、失败计数累加。手工确认 `pnpm dev` 启动日志出现每日任务注册。

### P8 只读管理接口（2d，依赖 P10）

**做什么**

1. `GET /subscription-advice`：读每日结果 + 现算覆盖天数/依据摘要/提醒；DTO 手写 allowlist，只输出 §2.2 的字段，不含凭证文件名/邮箱/密钥、不含目标 URL。
2. `GET /subscription-advice/vacuum`：按最新读数现算并返回时间线；不触发刷新。
3. `GET /subscription-advice/catalog`：目录只读视图（含官方来源链接与核对日期）。
4. `GET /subscription-advice/summary`：OAuth 入口一行摘要。
5. handler 路由注册一次完成读与写两组（写 handler 在 P10 的文件里，按 §2.1 的函数名引用）；demo 策略声明这四个 GET 与 settings 的 PUT 允许、写 CPA 的路径继续拒绝。
6. 错误语义：读失败返回上次结果 + 时间；没有可用读数返回 `readings_absent` 供页面写空状态。

**自测**：`go test ./internal/api/ -run SubscriptionAdvice`；契约测试断言字段集合、null 语义、无新写入口、无上游刷新调用；`go vet ./internal/api/`。

### P9 飞书提醒卡片（1d，依赖 P7）

**做什么**

1. 一张卡列出三种提醒（快到期/持续用到顶/读数断了），带「打开订阅建议」按钮；没有要提醒的事不发。
2. 沿用现有飞书发送通道与失败降级；提醒去重状态由 P7 提供。
3. 发送内容只含组名、日期/天数/张数，不含凭证标识（AC-27）。

**自测**：`go test ./internal/feishu/ -run SubscriptionAdvice`；用假传输断言卡片结构与去重，不连真实 webhook。

### P10 设定写入与目录默认值（2d，依赖 P0、P1）

**做什么**

1. `PUT /subscription-advice/settings`：预算、下个周期用量、三项提醒开关；越界校验，保存后下一次更新生效。
2. `PUT /subscription-advice/prices`：每卡价格（含币种、计费周期）、得到的额度（单位与周期）、质量系数（>0，默认 1）、订阅—卡归属；价格三状态与核对日期；同一订阅只写一次价格/额度。
3. `PUT /subscription-advice/catalog`：套餐名校正、档位校正、更大的一档、续费日、个人/公司、单项价格与额度覆盖官方默认值。
4. 官方默认值常量（catalog_defaults.go）：价格、得到的额度及单位周期、窗口与重置规则、来源链接、核对日期 2026-11-30；官方没查到的留空（页面显示待填），不凭记忆补。
5. 写审计：价格、额度、归属、预算的每次修改写审计事件；不写 CPA、不改模型组。

**自测**：`go test ./internal/api/ -run 'SubscriptionAdviceSettings'`、`go test ./internal/advice/ -run CatalogDefaults`；用例覆盖越界、半填、清空、订阅去重、官方缺省留空、审计落库。

### P11 前端骨架（2d，依赖 P0）

**做什么**

1. 挂载模块 subscriptionAdviceMount.ts；导航「能力」组末尾加入口（沿用现有侧边栏隐藏机制，组数与条目数加载时不跳）。
2. 路由、懒加载与预加载登记，照额度拆借页的写法；页面外壳、返回上一页（直接打开不显示）。
3. 页头：标题、「数据覆盖 N 天」小标（读不出不显示）、「填价格」按钮。
4. 空状态：没有可用读数、读取失败时保留上次结果与时间、不白屏。
5. 全量文案：本栏目所有 `subscription_advice.*` 键一次落地 zh/en 与 ms/zh-Hant；P12～P17 只引用不新增（新增走 P11 的补充提交）。
6. 基线：正文 ≥14px、次要 ≥13px、主屏无 12px 及以下；浅深色对比度；按钮文案动词加对象。

**自测**：`pnpm test:components -- --run web/tests/subscription-advice-page.component.test.tsx`、`pnpm check-i18n`、`pnpm check-css-modules`；用例覆盖导航入口可见/隐藏、直接打开无返回、空状态、字号断言。

### P12 主屏两类格（2d，依赖 P11）

**做什么**

1. 两格：主力在前、力工在后；类头写这一类的 provider 与卡数、未归类单独一行、需要量模型数（多了折叠/读不到写判断不了）。
2. 覆盖条：按 §2.2 `coverage` 画；主力里「力工顶上」段不画红底纹。
3. 四态：还不够（进度条 + 还差 N 天 / 原因 + 按钮）、只给方向（虚线框 + 补哪一边 + 填价格/去刷新）、完整建议（实线框 + 补哪边/哪张/多少/花多少/得）、闭环（够用，不写补订）。
4. 到顶张数行：覆盖条与卡行之间一行「N 张里 M 张」，实测与估算分开；还没有结论的类不写。
5. 预算超支：页顶一行提示、不挡建议；没有预算不提示。
6. 窄屏 ≤760px：类名与状态一行、覆盖条一行、补订一行、去处另起一行；无横向滚动。

**自测**：`pnpm test:components -- --run web/tests/subscription-advice-grid.component.test.tsx`、`pnpm test:logic -- --files '["scripts/test-subscription-advice-grid.ts"]'`；用例覆盖四态、过预算、窄屏、到顶张数、覆盖面。

### P13 看依据与性价比（1.5d，依赖 P11）

**做什么**

1. 折叠展开：逐周期实测张数、容量估算与误差、需要量/已有量/允许顶替/缺口（标注实测/估算/老板填）、性价比表、TPS 线索、用得少原因行、更新时间与有效到。
2. 性价比表：每卡一行（价格、额度、换购比例、质量系数、有效比例），按有效比例降序，选中卡标出；缺价格或额度的行留空并带「填价格」。
3. 单位不同且无换算的卡不排序，写「单位不同，不能直接比」。
4. 原始余额与加权值分两列，不混标。

**自测**：`pnpm test:components -- --run web/tests/subscription-advice-evidence.component.test.tsx`、`pnpm test:logic -- --files '["scripts/test-subscription-advice-evidence.ts"]'`；用例覆盖 0.3 临界点、缺值留空、TPS 空、用得少七种原因。

### P14 填价格面板（2d，依赖 P11、P10）

**做什么**

1. 页头、格内与依据「待填」三处打开同一面板。
2. 每卡一行：主名称、花多少（$，计费周期默认每月）、得到多少额度及单位周期、质量系数（默认 1）、属于哪个订阅；按力工/主力分组；订阅归属相同的卡只写一次价格与额度。
3. 价格三状态与核对日期、官方价格页链接；分类只读展示（provider→类）。
4. 预算上限、下个周期用量、三项提醒开关；没有全局额度单位项、没有模型组选项。
5. 一项都不填也能保存，建议照样出；保存后下一次更新生效。

**自测**：`pnpm test:components -- --run web/tests/subscription-advice-price.component.test.tsx`、`pnpm test:logic -- --files '["scripts/test-subscription-advice-price.ts"]'`；用例覆盖空保存、同订阅去重、越界、默认值由控件表达、分类只读。

### P15 套餐目录（2d，依赖 P11、P10）

**做什么**

1. 一组一行：套餐、额度窗口、额度、到期、价格（每月）、得到的额度、更大的一档、归属。
2. 官方默认值带「官方 · 核对日期 2026-11-30」与官方页链接；官方没查到的格子显示待填，不补。
3. 价格三状态与核对日期；套餐名/档位校正按钮；续费日待填；到期的读得到直接写、读不到显示待填控件；不显示访问令牌过期时间。
4. 归属：默认公司不加标签，标成个人才出现「个人」；页首「全部/公司/个人」只改目录与「不在建议里」折叠区的展示。
5. 没有额度窗口的凭证不成组：按量计费收折叠区、读不到额度各占一行。

**自测**：`pnpm test:components -- --run web/tests/subscription-advice-catalog.component.test.tsx`、`pnpm test:logic -- --files '["scripts/test-subscription-advice-catalog.ts"]'`；用例覆盖官方默认值、待填、个人标记、页首筛选不改两类判断。

### P16 额度真空期一块（2d，依赖 P11、P8）

**做什么**

1. 同一页的一块：共用时间线从昨天起 7 天、可切 30 天（控件表达默认）；今天竖线；刻度每天一个、窄屏每两天一个。
2. 每类一块：类名与卡数、每卡一行（主名称）、最下「还能用几张」；没额度画斜纹到重置点，重置点竖线标日期。
3. 空档红底纹竖穿；只要有卡有额度就不画；主力空档里力工有额度标「力工顶上」、不画红底纹；没有任何卡被卡住的类折叠成只剩「还能用几张」。
4. 实测实线与估算虚线分开并标；滚动窗口无终点虚线；过期灰色虚线；整类过期只写读数断了 + 按钮，部分过期继续画。
5. 去处：有空档的类两个按钮（错开重置日去目录、去额度拆借）；被覆盖的类只留去额度拆借；不写建议。

**自测**：`pnpm test:components -- --run web/tests/subscription-advice-vacuum.component.test.tsx`、`pnpm test:logic -- --files '["scripts/test-subscription-advice-vacuum.ts"]'`；用例覆盖空档/顶上/被覆盖、5 小时细缝、月窗口出界、滚动、整类过期、7/30 切换、窄屏。

### P17 提醒与 OAuth 入口（1.5d，依赖 P11、P8）

**做什么**

1. 页顶提醒条：每件事一行（情形标记、组名、一个数据），不重复情形词；持续用到顶写「N 张里 M 张」；没启用飞书时只在页内。
2. OAuth 管理页页头统计行末尾的文字链接（不是按钮、不占独立区块、不增高）：按类计数，默认状态不加后缀。
3. 页首个人/公司切换只影响目录与折叠区，不改两类判断；入口按两类结果算、提醒按全部组算。

**自测**：`pnpm test:components -- --run web/tests/subscription-advice-entry.component.test.tsx`；用例覆盖三种入口文案、无提醒不渲染、页首切换不影响两类、链接只跳转。

### P18 演示、探针与文档（2d，依赖 P8、P12～P14、P16）

**做什么**

1. demo 夹具：至少两类各一格、两种状态可混、一个空档被力工顶上、一份订阅挂两张卡、一个未归类 provider；`pnpm demo:generate` 重生成 deploy/cloudflare/data/responses.json。
2. 浏览器探针：新场景模块覆盖导航入口与隐藏、四态、窄屏折行无横向滚动、真空期时间线、页头入口；`probe.mjs` 的 `defaultRoutes` 补新页面的 GET 声明（不补会 501 Undeclared）。
3. 文档：architecture 的 Quota flow 增一节「订阅建议」；testing 的层映射补新 claim 归属；operations 补设定项与提醒开关；PRODUCT 能力矩阵补一行；README 只在能力可见后补一句；`pnpm readme:screenshots` 仅在页面上图后重生。
4. 交付前跑 `pnpm check-docs`、`pnpm check:demo`、`pnpm check-i18n`。

**自测**：`pnpm demo:generate && pnpm check:demo`、`pnpm check:ui --list` 确认新场景登记、`pnpm check-docs`；探针单场景在 dev server 上跑通。

## 6. 依赖、并行度与写集

### 6.1 并行结论

- **P0 之后可并行的第一批**：P1（迁移）、P2（归类）、P4（Command Code 与容量）、P5（真空期，依赖 P2 但可与 P2 前后脚）、P11（前端骨架）。
- **第二批**：P3（依赖 P1）、P10（依赖 P1）、P12/P13/P14/P15（依赖 P11，其中 P14/P15 还依赖 P10）。
- **第三批**：P6（依赖 P2、P3、P5）、P9（依赖 P7 之前的提醒判定可先写，实际依赖 P7）。
- **收口**：P8 → P16 → P18。
- 前后端全程可并行：后端写 internal/** 与 migrations/**，前端写 web/**、scripts/test-*.ts 与 web/tests/**；两边只在 §2 契约上耦合。

### 6.2 写集边界（撞车规避）

| 范围 | 独占包 | 说明 |
|---|---|---|
| internal/advice/types.go、limits.go、store.go | P0 | 其他包只 import |
| migrations/**、internal/repository/advice_store.go、advice_store_test.go、advice_migration_test.go | P1 | 迁移与存储实现只此一处 |
| internal/repository/advice_usage.go | P3 | 用量汇总查询归 P3，不在 P1 的 advice_*.go 通配里 |
| web/src/types/subscriptionAdviceMount.ts | P11 | 挂载模块由 P11 创建，P12～P17 只引用 |
| internal/advice/{classify,readiness,vacuum,closure,value,quality,demand,tps,lowuse,catalog_defaults}.go | P2/P3/P5/P6/P10 按文件 | 同包不同文件，测试文件名互不重复 |
| internal/quota/{commandcode,capacity,capacity_scope}.go、internal/quota/allowlist_test.go、internal/api/management_quota_capacity.go | P4 | 不改预测、拆借、状态机；`internal/api/management_quota_capacity.go` 只因 `EstimateWindowCapacity`/`SupportsWindowCapacity` 的 provider 首参与原因透传而同步调用点 |
| internal/operations/advice*.go、internal/app/app.go | P7 | app 装配只此一处 |
| internal/api/{subscription_advice,subscription_advice_settings,handler,demo_policy,demo_export_test}.go | P8 与 P10 按文件 | handler.go 只 P8 改；P10 只放 handler 实现 |
| internal/feishu/subscription_advice.go、internal/api/feishu.go | P9 | 不改现有提醒 |
| web/src/pages/subscriptionAdvice/** | P11（页面外壳）、P12～P17 按文件 | 组件名与 css 模块互不覆盖 |
| web/src/i18n/** | P11 | 其他包只引用键 |
| web/src/{App.tsx,routePages.ts,routePreload.ts}、navigation.tsx、subscriptionAdviceMount.ts | P11 | 路由与导航只此一处 |
| web/src/pages/oauthManagement/** | P17 | 只加入口与联动 |
| web/tests/**、scripts/test-*.ts | 各包自己命名 | 发现式加载，不新增注册表 |
| scripts/acceptance/**、internal/demo/**、deploy/cloudflare/data/**、docs/** 与根文档 | P18 | 收口包统一改 |

### 6.3 交付顺序建议

1. P0 合入（契约冻结）。
2. P1 + P2 + P4 + P11 并行；P1 完成后 P3、P10 起。
3. P5 + P6 把后端结论打通；P12～P15 用 typed mock 按契约先做。
4. P8 接真实响应 → P16。
5. P18 收演示、探针与文档；`pnpm verify` + `pnpm check:ui`（涉及 UI）。

## 7. 文档同步清单

| 文档 | 改什么 | 何时 |
|---|---|---|
| `docs/architecture.md` | 在 Quota flow 下增「Subscription advice」一节：分类纯函数、每日结果、真空期现算、不写 CPA、不新增上游请求 | P18 |
| `docs/testing.md` | 层映射补新 claim：internal/advice 表驱动、`internal/api` 契约、`web/tests/subscription-advice-*.component.test.tsx`、`scripts/test-subscription-advice-*.ts`、探针场景 | P18 |
| `docs/operations.md` | 设定参考补：预算、下个周期用量、提醒开关、价格与额度字段、阈值初值不开放修改 | P18 |
| `PRODUCT.md` | 能力矩阵补「订阅建议（只读建议，不写网关）」及边界 | P18 |
| `README.md` / `README.zh-CN.md` | 能力可见后补一句；截图用 `pnpm readme:screenshots` 重生，不再手改 | P18 |
| `CONTEXT.md` | 已在本分支导入 `Labor model (力工模型)`；若实现新增「订阅建议」「闭环」「允许顶替额度」等词，在 P18 补同风格词条 | P18 |
| `docs/design.md` | 只在新增视觉 token 时改；本计划默认复用现有色板、字号、圆角，不新增 token | 仅当需要 |
| `docs/delivery/2026-11-27-omc-token-plan-advice/prd.md` | 不改；口径冲突写 §11 由 PM 决定 | 仅当冲突 |
| `deploy/cloudflare/data/responses.json` | `pnpm demo:generate` 重生成并提交 diff；`pnpm check:demo` 必须通过 | P18 |

不触发：`docs/releasing.md`（无发布流程变化）、`docs/install.md`（无安装变化）、`docs/agent-capabilities.md`（不新增 MCP 能力）。

## 8. 风险、迁移与边界

### 8.1 数据迁移（P1，单列）

- 迁移只前向：新增 073，不改已应用的 069～072，也不动 `schema_migrations`；发现缺陷用新迁移修，不回改。
- 幂等：建表 `IF NOT EXISTS`，种子写入按主键 upsert；重复执行不产生重复行。
- 旧数据兼容：新表为空即「价格待填、目录用官方默认值、订阅归属未确认」，页面按 §3.2 降级，不阻塞上线当天出建议（AC-28）。
- 回滚：本迁移不提供回滚脚本；出错时以新迁移前向修复，或在测试库重建。生产回滚不在本计划授权内。
- 影响面：只增表，不改既有表结构与既有查询；一个数据目录一个副本的约束不变。

### 8.2 风险表

| 项 | 本期处理 | 留白 |
|---|---|---|
| Command Code 分母与官方不一致 | P4 只认官方公开资料 + 假数据；核不清就保留「按模型不同、估不出绝对分母」的证据，不改常量拍脑袋 | 需要真实账号才能确认的部分不做，写进报告 |
| 需要量单位与「得到的额度」单位不同 | 只有单位与周期一致（或官方有换算）才比较；否则写「判断不了」，不出份数 | 单位换算靠官方定义，不自造 |
| 质量系数是主观数 | 默认 1，不填也出结果；原始余额与加权值分开显示；系数只能排序时不出份数 | 系数填错的后果由操作员自担，页面不校验主观合理性 |
| TPS 混有失败与预热 | 只统计请求明细保留期内、过滤失败/预热/零输出；依据里标样本数与口径 | 过期数据不可回溯，样本少时留空 |
| 订阅归属靠手填 | 未确认只给方向、不报价；不凭同名套餐/同读数自动认定 | 跨系统自动对账不做 |
| 读数过期/滚动窗口画不出终点 | 过期卡不参与、滚动窗口只在到顶时画无终点线 | 预测精度取决于上游读取器 |
| 与额度拆借页同在一个「能力」组 | 新条目排在额度拆借之后，合并时对一下导航顺序与组大小 | 由合并顺序决定 |
| 演示数据与响应形状 | P18 用 `pnpm demo:generate` 重生成，不手改 responses.json | — |
| 真实线上只读核未做 | 见 §10，实现期读取/待核，不改 PRD | 需要运营在上线前完成 |

### 8.3 红线（做到就停）

- 任何会让页面、依据或提醒写入 CPA、改路由、改凭证的设计；
- 任何需要读取生产凭证、生产配额或调用 cpa-buddy 才能验证的设计；
- 任何需要新增采集或新增对厂商请求才能出结论的设计；
- 任何把估算标成实测、把老板填的数标成实测或估算的展示。

## 9. AC 对照表（AC-1～63）

「取代」条保留编号、不实现，写明由谁承接；「必要语义更新 / 补充澄清」条按定稿口径实现。

| AC | 主责包 | 落地位置 | 验证 |
|---|---|---|---|
| AC-1 入口 | P11 | navigation.tsx 能力组末项 + subscriptionAdviceMount.ts | 组件测试 + P18 探针（可见/隐藏/不跳动） |
| AC-2 页头 | P11 + P8 | 页面外壳；`coverage_days` 由 P8 现算 | 组件 + 契约 |
| AC-3 一组一行〔取代→AC-43〕 | — | 不实现；成组信息由 P15 目录行承载 | 不单独验收 |
| AC-4 结论词〔取代→AC-46/AC-52〕 | — | 不实现；不再有五个结论词 | 不单独验收 |
| AC-5 数据短句〔取代→AC-46〕 | — | 不实现；补订块只写补哪边/哪张/多少/花多少/得 | 不单独验收 |
| AC-6 看依据 | P13 + P8 | EvidencePanel；DTO `evidence` | 组件 + 契约：三项标注齐全 |
| AC-7 估算写法 | P4 + P13 | capacity 误差与原因码；依据渲染 | 纯逻辑 + 组件 |
| AC-8 够不够（D3） | P2 + P12 | Readiness；四态渲染 | 纯逻辑 + 组件 |
| AC-9 读数断更 | P2 + P12 | Readiness 断更判定；按钮跳 OAuth | 纯逻辑 + 组件 |
| AC-10 口径与结论规则〔取代→AC-45〕 | — | 不实现；D2 口径不再存在 | 不单独验收 |
| AC-11 只给方向〔取代→AC-47〕 | — | 由 AC-47 承接 | 不单独验收 |
| AC-12 先不动〔取代→AC-39〕 | — | 由 AC-39 的思想（去拆借）承接，不再有「先不动」词 | 不单独验收 |
| AC-13 价格不影响结论〔取代→AC-46/47〕 | — | 由降级表承接；价格缺失只降级不改变闭环 | 不单独验收 |
| AC-14 填价格面板入口与默认值 | P14 + P10 | PricePanel；settings 写入 | 组件 + 契约 |
| AC-15 套餐目录（D4） | P15 + P10 | CatalogDrawer；目录写入与默认值 | 组件 + 契约 |
| AC-16 个人或公司（D5） | P10 + P15 + P6 | 归属列；页首切换；两类排除个人卡 | 契约 + 组件 + 纯逻辑 |
| AC-17 提醒三种情形 | P7 + P17 + P9 | 判定；页内条；飞书卡 | 纯逻辑 + 组件 + 假传输 |
| AC-18 提醒位置 | P17 + P9 | 页内每事一行；飞书一张卡 | 组件 + 假传输 |
| AC-19 更新与有效期 | P7 | 每日任务、稳定期、valid_until | 纯逻辑（跨天） |
| AC-20 只给建议（修订版） | P8 + 各前端包 + P18 | 无写 CPA 接口；跳转白名单；探针断言无下单/无「去模型组」 | 契约 + 组件 + 探针 |
| AC-21 OAuth 入口〔取代→AC-53〕 | — | 由 AC-53 承接 | 不单独验收 |
| AC-22 不重复算 | P5 + P8 | 估算取预测结论；不调刷新、不重算拆借 | 契约断言 + 代码审查 |
| AC-23 空状态与读取失败 | P11 + P8 | 页面空态；DTO `readings_absent` | 组件 + 契约 |
| AC-24 窄屏（主屏/面板/目录） | P11 + P12 + P14 + P15 + P16 | 各块 css 模块 | 组件 + 探针（≤760px 无横向滚动） |
| AC-25 字号、对比度与主题 | P11 + P12～P17 | 基线样式与各块 | 组件断言 + `check:style-tokens` |
| AC-26 文案 | P11 | i18n 全量键（zh/en + ms/zh-Hant） | `check-i18n` + 组件 |
| AC-27 不露凭证标识 | P8 + P11～P17 | DTO 只给主名称；展示层只用主名称 | 契约 + 探针（无邮箱/文件名） |
| AC-28 新攒的数据 | P1 + P7 | 两张每日表；每日任务写入 | 迁移测试 + 纯逻辑 |
| AC-29 不新增上游请求 | P7 + P8 + P4 | 只读已存数据；不触发刷新；容量只读 | 契约断言 + 代码审查 |
| AC-30 主屏不复述状态 | P12 + P13～P17 | 文案审查与组件断言 | 组件 + 逐屏人工核对 |
| AC-31 位置（真空期块） | P16 | 子组件挂进同一页 | 组件 + 探针 |
| AC-32 时间线 | P16 + P5 | VacuumBoard；`vacuum` DTO | 组件 + 契约 |
| AC-33 空档与被覆盖 | P5 + P16 | 分段计算；红纹渲染 | 纯逻辑 + 组件 |
| AC-34 实测与估算 | P5 + P16 | 分段 evidence；实线/虚线 | 纯逻辑 + 组件 |
| AC-35 没额度的口径（D7） | P5 | 到顶/预计/冷却/停用四种来源 | 纯逻辑 |
| AC-36 三种窗口的尺度 | P5 + P16 | 窗口选择与缩放 | 纯逻辑 + 组件 |
| AC-37 滚动窗口与读数过期 | P5 + P16 | 滚动无终点；过期不参与 | 纯逻辑 + 组件 |
| AC-38 数据不够 | P5 + P16 | 只画实测段 + 再攒 N 天 | 纯逻辑 + 组件 |
| AC-39 去处 | P16 | 空档两个按钮；被覆盖只留拆借 | 组件 + 探针 |
| AC-40 窄屏与不自己写建议 | P16 | 折行；块内无建议文案 | 组件 + 探针 |
| AC-41 空档的计算 | P5 | 打开现算，不落库、不新增请求 | 纯逻辑 + 契约 |
| AC-42 两类的配置 | P2 + P12 | 归类纯函数；类头展示 | 表驱动 + 组件 |
| AC-43 按类各一格与覆盖 | P12 | ClassGrid/ClassCard/CoverageBar | 组件 + 契约 |
| AC-44 空档与力工顶上 | P5 + P12 + P16 | 分段；覆盖条；时间线 | 纯逻辑 + 组件 |
| AC-45 闭环规则 | P6 | Closure + Allocate | 纯逻辑（含 PRD 两组验算） |
| AC-46 补订建议 | P6 + P12 | TopUp；补订块 | 纯逻辑 + 组件 |
| AC-47 降级 | P2 + P6 + P12 | 原因码；只给方向；虚线框 | 纯逻辑 + 组件 |
| AC-48 填价格面板 | P14 + P10 | PricePanel；prices 写入 | 组件 + 契约 |
| AC-49 性价比对比 | P6 + P13 | Value；EconomicsTable | 纯逻辑 + 组件（0.3 临界点） |
| AC-50 质量系数与 TPS | P3 + P6 + P13 | TPS 汇总；Quality；TPS 列 | 纯逻辑 + 组件 |
| AC-51 订阅级共用 | P6 + P1 | 分配只分一次；订阅表 | 纯逻辑 + 迁移测试 |
| AC-52 三种样子与窄屏 | P12 | 四态渲染 | 组件 + 探针 |
| AC-53 OAuth 入口（按类） | P17 + P8 | 入口链接；`summary` DTO | 组件 + 契约 |
| AC-54 按类汇总与性价比计算 | P6 + P3 | Allocate/Closure/Value；Need | 纯逻辑 |
| AC-55 分类映射与价格额度保存 | P1 + P10 | 表与写入；映射常量随代码 | 迁移 + 契约 |
| AC-56 到顶口径与张数 | P5 + P12 + P13 + P9 | 张数计算与三处渲染 | 纯逻辑 + 组件 |
| AC-57 用得少的原因 | P3 + P13 | LowUse；UnderusedRows | 纯逻辑（七种原因）+ 组件 |
| AC-58 容量估算的覆盖 | P4 | capacity allowlist 与兼容写法 | 纯逻辑（假 payload） |
| AC-59 目录官方默认值与额度单位 | P10 + P15 | catalog_defaults；目录渲染 | 契约 + 组件 |
| AC-60 订阅实例与去重计价 | P6 + P1 + P14 | 去重；归属列；不报价降级 | 纯逻辑 + 契约 + 组件 |
| AC-61 质量口径对称 | P6 | Quality：同系数折算、原始与加权分开 | 纯逻辑（系数 1 与 0.3 各算一遍） |
| AC-62 按凭证归类 | P2 | ClassifyProvider | 表驱动（每个已定 provider 一例） |
| AC-63 D9 在按凭证归类下的读法 | P6 | Allocate 的允许顶替额度 | 纯逻辑（A 与 B 对照） |

## 10. 上线前只读核（实现期读取 / 待核，不改 PRD）

以下项 PRD 标为「上线前只读核线上」，本计划只把它们排进实现与交付核对，不修改设计文件：

| 项 | 谁在何时读 | 读数写回哪里 |
|---|---|---|
| 各家容量与窗口的线上读数 | 运营在部署前只读核对 | 记入交付报告与 §11，不直接改 PRD |
| Command Code、OpenCode 的线上起点（11 月 18 日～24 日之间有没有部署） | P4/P18 实现期查发布记录 | commandcode-denominator.md 与交付报告 |
| 数据保留与起点（请求明细 90 天、观测 365 天、事实表起点） | P3 实现期读现有迁移与保留设置 | P3 测试注释与交付报告 |
| 失败详情有没有值、状态码是否齐全 | P3 实现期抽样真实结构（不读生产数据） | P3 交付说明 |
| 网关版本 | P18 读部署说明 | 交付报告 |
| 额度自动刷新间隔 | P4/P7 读现有调度配置 | 交付报告 |
| 力工组与编排组里放了哪些模型 | P18 读设置（只读接口） | 交付报告；与分类无关，仅记录 |
| 第 5 屏读法细节（窗口指额度窗口还是订阅期、是否要「将要出现空档」提醒、订阅到期是否并入） | 按 PRD 正文现有写法实现，不新增 | 若有异议进 §11 |

## 11. 待 PM 确认

### 11.1 PM 已定（2026-12-01 回复，按此实现）

十项口径已由跟进 Agent 定下，实现按这一节，不再回问；与本计划正文冲突处以本节为准，并在对应的包落地时同步正文。

| 编号 | 口径 | 落地位置 |
|---|---|---|
| ① 官方套餐目录 | 实现者按官方公开页核对，每条附官方链接与核对日期；官方查不到的留「待填」，不凭记忆补 | P10 catalog_defaults、P15 目录渲染 |
| ② 周期折算 | 折算结果向上取整（月按 30 天、周按 7 天）；「下个周期」按卡所属订阅自己的周期算，类级取这一类里最小的那个周期 | P3 Need、P6 TopUp |
| ③ 卡未填时的目录值 | 卡上没单独填就不自动带出目录值；留空并按 §3.2 降级 | P14 面板、P6 降级 |
| ④ 额度耗尽失败 | 按请求时刻判「那时这一类的卡是否已用满」，不用 15 分钟桶 | P3 失败估算、P13 依据 |
| ⑤ TPS 口径 | 总输出 ÷ 总耗时（加权），有效样本 ≥ 20 才显示；不足 20 留空 | P3 TPS |
| ⑥ 用得少与失败 | 用得少 = 20%；调用失败 = 失败占比过半；两者都按 2 个完整周期统计 | P3 LowUse |
| ⑦ 订阅标识 | 订阅 id 由 OMC 生成，另存自由文本名；填价格面板给「选已有订阅 / 新建订阅」两个动作 | P1 存储、P10 写入、P14 面板 |
| ⑧ 未归类 | 只读展示「未归类」，不做归类写入口；映射表只随代码 | P2 归类、P12 类头 |
| ⑨ 页首切换 | 「全部/公司/个人」持久化在现有界面偏好里，不另建设定项 | P17 入口、P15 目录 |
| ⑩ 预算 | 预算按自然月；超预算提示按补订金额合计判，不看年度总额 | P10 设定、P6 预算、P12 提示行 |

### 11.2 待 PM 确认

暂无。原十项已全部由 §11.1 定下；实现中出现的新岔路按任务约束写进 `.agent-进度.md` 的交接，不自行扩范围。

## 12. 范围外观察

以下问题本计划不修、不改设计文件，交 PM 决定是否另开需求：

- 设计文件的三处内部不一致（项目页 2026-12-01 已记）：requirements.md 有一处指代不存在的「仍待确认」表；有一处「原文保留在 2.11」与已改写的 2.11 不符；review.html 的 D8 代价句与「按凭证来源分类」后的说法相冲；prd.md 里「D10 也」是旧句残留；AC-50 同一条「已定」与「待定」并列。
- PRD 5.3 与 AC-8 的位置冲突已定：按 AC-8 实现页顶汇总句（「还不够：N 类里 M 类够了」），5.3 的「页顶去掉状态句」以 AC-8 为准；不再列为待确认。
- AC-24 与 AC-25 的字号门槛不一致：AC-24 写「主屏主要文字不小于 14px」，AC-25 写「不小于 14px、次要不小于 13px、不出现 12px 及以下」。实现按更严的 AC-25。
- 既有 `docs/delivery/2026-11-12-omc-three-credential-quota/impl-plan.md` 触发 `pnpm check-docs` 的 9 条 missing-path 与 22 条 line-reference（基线既有红，本计划不新增，也不顺手修它）。
- `internal/quota/commandcode.go` 的套餐额度表与官方现行页面不一致（GOAT 70 vs 官方按模型 20/70/100 等）：只在 P4 处理，不在本计划里直接改常量。
- Mistral Vibe 与 Copilot 在 OMC 里没有额度读取器：Mistral 只能进分类不进容量；Copilot 不是凭证来源、完全不参与。
- 本机 codegraph 未初始化（`codegraph status` 报 Not initialized），本计划改为 `git grep` + `git show origin/dev` 定向取证；后续实现建议先 `codegraph init`。
- 三条设计文档按定稿原样导入（提交 acfe62f2）；本计划不修改它们，也不从设计历史 cherry-pick。

## 13. 交付前检查

- [x] 每条 AC-1～63 都有主责包与验证方式（§9），被取代条写清去向。
- [x] 每个包 ≤2 人日，文件归属不重叠，依赖无环（§4/§6）。
- [x] 共享类型、原因码、阈值、存储接口集中在 P0（§2）。
- [x] 数据迁移单独成包（P1），并在 §8.1 写清只前向、幂等、旧数据兼容、无生产回滚。
- [x] Command Code 额度分母核准是前置包内任务，完成前该能力不进可用状态（P4）。
- [x] 每个包写清单测/接口/页面自查（§5）。
- [x] 不写 CPA、不读生产数据、不新增上游请求、不新增 MCP 能力（§1.3、§8.3）。
- [x] 界面按 PRD 与评审页原型，文案全部走 i18n，主屏无 12px 及以下（P11 基线 + 各块）。
- [x] 文档同步清单覆盖架构、测试、运维、产品与 README（§7）。
- [x] 非归档文档不写绝对行号；计划中的未创建文件不加反引号（见评审入口说明）。
