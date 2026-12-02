# Command Code 额度分母核准

派发：works 2026-11-27#T8-S2（P4）。核对日期 2026-12-02。只用 Command Code 官方公开页（匿名 curl 抓取，不登录、不注册、不用真实账号、不调线上、不碰生产凭证），另用仓库里已有的第三方来源作对读参考。

## 结论先写

**选 ②：来源不足，保留现表作下界参考，不改 `commandCodePlanAllowances` 常量。** 月度 credit 窗口的已用比例只当按模型不同的参考，`Note` 写明「月额度按模型不同、无统一分母、估不出绝对容量」；容量估算侧对**所有** Command Code 月度 credit 窗口记「估不出」（`no_reading`），不编造分母，也不拿表值当套餐统一分母去缩放。

三条理由，缺一条都不足以改成 ①：

1. **形状对不上。** 官方口径是「(套餐, 模型) → 月 credit」，而且不是单调的一档一个数：GOAT 逐模型从 $20 到 $100，Pro 逐模型从 $20 到 $110，Max 10× / Max 20× 再拆成 standard / premium 两个池。读取器表是「planId → 一个数」。官方从来没有公布过「这个 planId 在这个计费周期里恰好有 N credits」这种单值。
2. **planId 与套餐名的对应关系官方没有公开。** 官方页面只按套餐名（Go / GOAT / Pro / Max 10× / Max 20× / MOAT / Team Pro / Enterprise）讲；`individual-*` / `teams-*` 这些字符串在官方 `pricing-limits` 页（E1）里只作为模型目录的「(模型, 套餐) availability 布尔键」出现（`grep -oE 'individual-[a-z0-9]+|teams-[a-z0-9]+' | sort | uniq -c`：`individual-go` 220、`individual-goat` 110、`individual-max` 110、`individual-package` 1、`individual-packages` 1、`individual-provider` 110、`individual-pro` 220、`individual-pro-v1` 110、`individual-ultra` 110、`teams-pro` 110），**不带任何 credit 数值，也不映射到可见套餐名或额度档**；`planId` 是插件从 `subscriptions` 接口读到的字段，它到套餐名的映射只能从插件源码抄，不是官方发布物。
3. **官方把「monthly credits」定义成模型额度之和，不是单一余额。** Go / GOAT / Pro 的一档里，不同模型各有一份月 credit，「一档一个数」在官方语义下本身没有定义。拿官方最大值（GOAT 100 / Pro 110）当分母会把低额度模型（如 GOAT 的 $70 档、Pro 的 $30 档）系统性报小；拿最小值会报出不存在的「已超支」。

所以按「缺可信分母则保留未知、不改常量」处理：表值原样保留，只作**下界参考**（表里多数值等于官方某个低额度模型的月 credit），并在月度窗口的 `Note` 里说明来源不是上游精确值。

## 官方证据（逐条，带链接与核对日期）

核对日期统一为 **2026-12-02**（GMT+8）。价格 / 额度随时会变，官方页有「allowances above can change at any time」字样。

| # | 页面 | 官方原文要点 |
|---|---|---|
| E1 | [Pricing & Limits](https://commandcode.ai/docs/resources/pricing-limits) | 个人套餐表：Go $1/mo、$10 credits/mo；GOAT $10/mo、**Up to $100**；Pro $20/mo、**Up to $110**；Max 10× $100/mo、**$150**；Max 20× $200/mo、**$300**；MOAT $10（pay as you go）；Team Pro $40/mo；Enterprise $5,000+ 定制。Team 表：Team Pro $40/mo、Enterprise 定制。Go/GOAT/Pro 的 Models 栏写 **per-model allowances**。 |
| E2 | [Usage Limits](https://commandcode.ai/docs/resources/usage-limits) | 「Limits by plan」表：Go 5h $2 / weekly $5；GOAT 5h **up to $20** / weekly **up to $50**；Pro 5h **up to $22** / weekly **up to $55**；Max 10× 5h $45 / weekly $90；Max 20× 5h $90 / weekly $180；Team Pro 5h $12 / weekly $24。「These windows pace your **included monthly credits** only」「Both windows roll from **first use**, not a fixed clock ... no calendar boundary」。 |
| E3 | [GOAT Plan](https://commandcode.ai/docs/plans/goat) | 「$10/month … up to $100 of credits」；5h up to $20、Weekly $50、Monthly $100。每月 credit **逐模型列**：DeepSeek V4.1 Flash / GLM-5.3 Flash / Ling 3.1 Flash(1019) **$100**，GLM-5.2 / Tencent Hy3 / Qwen 3.8 27B / GLM-5.3 **$70**，DeepSeek V4 Flash(及 V4.1 Flash Fast) / Kimi K2.7 Code **$60**，LongCat 2.0 **$50**，MiniMax M3 **$47**，Gemini 3.8 Flash **$40**，Qwen 3.7 Max/Plus / Qwen 3.6 Plus **$33**，GPT-5.6 Sol/Luna / Qwen 3.8 Max / DeepSeek V4 Pro **$20**；premium：Claude Sonnet 5.5 **$10**、Claude Haiku 5.5 **$20**。 |
| E4 | [Pro Plan](https://commandcode.ai/docs/plans/pro) | 「$20/month … up to $110 in credits」；5h up to $22、Weekly $55、Monthly $110。逐模型列：DeepSeek V4.1 Flash / GLM-5.3 Flash / Ling 3.1 Flash **$110**，GLM-5.2 / Tencent Hy3 / Qwen 3.8 27B / GLM-5.3 **$80**，DeepSeek V4 Flash / V4.1 Flash Fast / Kimi K2.7 Code **$70**，LongCat 2.0 **$60**，MiniMax M3 **$57**，Gemini 3.8 Flash **$50**，Qwen 3.7 Max/Plus / Qwen 3.6 Plus **$43**，GPT-5.6 Sol/Luna / Qwen 3.8 Max / DeepSeek V4 Pro **$30**；premium：Claude Sonnet 5.5 / Sonnet 5 / Sonnet 4.6 等 **$20**、Claude Haiku 5.5 **$30**。 |
| E5 | [Max Plans](https://commandcode.ai/docs/plans/max) | Max 10×：「$150 standard model usage limit and a $100 premium model usage limit」；Max 20×：「$300 standard and $200 premium」。5h / weekly：Max 10× $45 / $90，Max 20× $90 / $180。 |
| E6 | [Go Plan](https://commandcode.ai/docs/plans/go) | $1/mo，「$10 of credits」。2026-09-28 起新订阅改为 **per-model credits**，每个模型 $6–$10 不等；既有订户本周期后自动切换。「These usage limits all come out of one shared $10 pool.」 |
| E7 | [MOAT membership](https://commandcode.ai/docs/moat) | MOAT $5/mo（页内「MOAT membership」一节）/ 另一处写 $10 按量；**No limits. No 5-hour cap, no weekly cap**；按量折扣价，无月度 credit 额度概念。 |
| E8 | [Provider API](https://commandcode.ai/docs/provider) | 「Pay as you go. Plans from GOAT up also include API access, and your plan allowance pays list price.」Go 的 allowance 不支付 API 请求。没有新的额度数字。 |

口径要点：E1/E3/E4/E5/E6 说明官方数值的维度是「(套餐, 模型) → 月 credit」；E2 说明 5 小时 / 每周窗口是**从首次使用起算的滚动窗口**，属于对「月额度」的分段限速，不是独立月度配额；E1 与各套餐页说明「monthly」就是按计费周期重置的那一份（「Resets monthly: Your request budget refreshes at the start of every billing cycle」）。

### planId 与套餐名：官方没有公开对应

官方页面里 `individual-*` / `teams-*` 字符串**确实出现**，但只在 E1 `pricing-limits` 的模型目录里以 availability 布尔键出现，**不给数值、不对应可见套餐名/额度档**（计数见上一条）；`planId` 字段本身不是官方发布物。读取器表里的 `individual-goat` / `individual-pro` / `individual-max` / `individual-ultra` / `teams-pro` 等键，来自第三方插件 `mczhoucn/commandcode-go-cliproxyapi@v0.1.4 internal/plugin/quota.go`（`planAllowances` + `planNames` 两张表，以「最长前缀匹配」解析，注释自述「the vendor's own plan table」但无官方出处）。所以：

- 「`individual-ultra` = 官方 Max 20×」这类对应**无法确认**，只能当推测。
- 官方可见套餐名里没有「Provider / Ultra」这两个档位名（E1 个人套餐只有 Go / GOAT / Pro / Max 10× / Max 20× / MOAT，Team 只有 Team Pro / Enterprise）；`individual-provider` / `individual-ultra` 只是 availability 键。

## 现表值 vs 官方值

现表在 `internal/quota/commandcode.go` 的 `commandCodePlanAllowances`，值如下（与插件 v0.1.4 逐项一致，本任务已用 curl 拉取插件源码核对）：

| planId（现表） | 现表 credit | 官方对应 | 差异 | 能否当分母 |
|---|---|---|---|---|
| `individual-goat`（GOAT） | 70 | GOAT 逐模型 $10–$100 | 70 是官方 GLM-5.2 / Tencent Hy3 / Qwen 3.8 27B / GLM-5.3 这组模型的月 credit，**不是**套餐的统一月额度 | **不能**：拿 70 当分母会把 $100 模型（如 DeepSeek V4.1 Flash）的「用掉 70」报成 100%，实际只用了 70% |
| `individual-pro`（Pro） | 30 | Pro 逐模型 $20–$110 | 30 是官方 GPT-5.6 Sol/Luna、Qwen 3.8 Max、DeepSeek V4 Pro 这组模型的月 credit | **不能**：同 GOAT，$110 模型会被报小 |
| `individual-pro-v1`（Pro） | 80 | Pro 逐模型 $20–$110，GLM-5.2 等为 $80 | 80 是官方 GLM-5.2 / Tencent Hy3 / Qwen 3.8 27B / GLM-5.3 的 Pro 档月 credit | **不能**：是「某模型」的额度，不是「套餐」的统一额度 |
| `individual-provider`（Provider） | 15 | 官方个人套餐表**没有 Provider 套餐**（只有 Provider **API** 访问方式与 MOAT 按量） | 对不上任何一档 | **不能**：来源和名字都对不上 |
| `individual-max`（Max） | 150 | Max 10×：standard **$150**、premium **$100** | 150 是 Max 10× 的 standard 池 | **不能（单值）**：两池结构，跑 premium 模型时额度是 $100，一个数无法同时代表两池 |
| `individual-ultra`（Ultra） | 300 | Max 20×：standard **$300**、premium **$200** | 300 是 Max 20× 的 standard 池；且官方套餐名是「Max 20×」，planId 叫 `individual-ultra` | **不能**：两池结构 + 名称对应无法确认 |
| `teams-pro`（Teams Pro） | 40 | Team Pro $40/mo，5h $12 / weekly $24；月额度按模型 | 数值 $40 吻合 | **无法确认**：官方 Team 同样 per-model 口径，且 planId 字符串官方未公开 |

补充：官方只把 `individual-*` / `teams-*` 当 availability 布尔键（E1），没给 credit 数值或到可见套餐名的映射；上表「官方对应」是按套餐名推测的，planId → 套餐这一步本身**无法确认**。

## 对容量估算的影响

- **Command Code 的 5 小时、每周窗口**：输入齐全（已用、上限、周期、精确重置时刻），与分母无关，**已进可估名单**（本轮改动，见提交 2）。5 小时按 5h、每周按 168h 直接缩放。
- **Command Code 的月度 credit 窗口**：**一律估不出**。表内套餐虽有已用比例，但表值只是某个低额度模型的月 credit（上表逐行「不能当分母」），不是套餐统一额度；拿它缩放 token 会把不同模型报成相反的偏差，所以不进可估名单，按 AC-58 记「估不出」（`no_reading`），`Note` 写「按模型不同、无统一分母」。表外套餐连已用比例都没有，同样 `no_reading`。页上只显示已用比例作参考，不显示容量估算，也不再为月窗口算 720 小时起点误差（该项只留 OpenCode 月窗口）。
- **OpenCode Go 的每周（168h）、每月（720h）**：输入齐全，**已进可估名单**（提交 2）。
- **OpenCode Go 的滚动窗口**：读取器 `ParseOpenCodeUsage` 不给它周期（`PeriodHours` 为空），`SupportsWindowCapacity` 不放行；但把它喂进 `WindowCycleRange` 时按 `kind == "rolling"` 直接返回 `rolling_window`，页上能显示「滚动窗口没有固定周期，暂不估算」，而不是没有原因。（注：以前这个窗口根本没进估算流程，连 `capacity_unavailable` 字段都没有。）

## 月窗口起点误差（已计入）

PRD 5.4 对 OpenCode 月窗口那一行明写「起点可能差一两天，误差里要算上这一项」。OpenCode 与 Command Code 的读取器都把月周期写成 720 小时，官方按自然月 / 订阅日重置，所以读取器按「`ResetAtMS - 720h`」倒推的起点可能差最多两天。`internal/quota/capacity.go` 里把它作为一个独立的相对误差项计入：

- 常量 `capacityMonthlyStartUncertaintyHours = 48`（两天）；项值 = `48 / PeriodHours`。720 小时周期即 **6.7%**。
- 只作用于 OpenCode 的 `monthly` 窗口（`capacityStartUncertaintyPercent` 只对 `opencode` 非零）。Command Code 月窗口已不进可估名单；Codex / Claude / Antigravity 的窗口周期由各自 payload 明示，起点不是近似值，该项为 0，逐值不变。
- 与既有的上游整点取整项（`0.5 / (used - 0.5)`，已用 10% 时约 5.3%）**按最坏情况相加**，不是平方和：两项都是硬上限而非标准差，页上写「±X%」也应给硬上限；平方和会假设两项独立随机，可能低估。取整项的公式与常数（±5.3%）原样不动，冻结的 PRD 与 AC-58 不受影响。
- 结果示例：OpenCode 月窗口已用 30% → 取整 1.7% + 起点 6.7% = **8.4%**。5h / 每周窗口不加这一项（OpenCode 每周已用 20% 仍是 2.6%，Command Code 5h 已用 10% 仍是 5.3%，Command Code 每周已用 20% 仍是 2.6%）。测试 `TestCapacityErrorCarriesTheApproximatedMonthlyStart` 与 `TestEstimateCommandCodeWeeklyWindow`、`TestOpenCodeWeeklyAndCommandCodeFiveHourScaleToTheirPeriod` 覆盖这些数值，并用同一份月窗口形状分别按 Codex / OpenCode 读出，证明该项随读取器而非窗口形状；Command Code 月窗口由 `TestCommandCodeMonthlyWindowWithTablePlanIsNotEstimated` 钉死「估不出 + `no_reading`」。
- **为什么不选「平方和 / 相对叠加」**：两者都要求知道两项的分布或相关，官方没给；按最坏情况相加是对「页上标的误差能包住真实偏差」最保守、也最容易解释的口径。48 小时取 31 天与 28 天相对 720 小时的最大偏移（31−30=1 天或 30−28=2 天，取上界两天）。

## 未落地（需要跟进决定）

1. **逐模型分母需要上游给出模型字段**才有可信来源。上游的 `credits` 只有 `monthlyCredits` / `purchasedCredits`，`subscriptions` 只有 `planId` / `status` / `currentPeriodEnd`，都没有模型字段；在那之前月度窗口的百分比只能当参考。
2. **`individual-provider`、`individual-ultra` 两个 planId 在官方套餐里对不上。** 若线上出现，建议记录一次真实的 `subscriptions` 返回（不含密钥）再定，而不是现在猜。
3. **48 小时上界是估计不是官方承诺。** 官方只说「billing cycle」，未给具体起止；若线上发现实际起点偏移超过两天（例如按自然月 1 日与订阅日相差更远），需把 `capacityMonthlyStartUncertaintyHours` 调大并同步本页。

