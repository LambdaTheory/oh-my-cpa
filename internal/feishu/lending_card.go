package feishu

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/oh-my-cpa/oh-my-cpa/internal/lending"
)

// lendingView is the small, shared projection both the card and the plain-text
// form render, so the two surfaces cannot drift apart.
type lendingView struct {
	headline string
	lines    []string
	footer   string
	color    string
}

func (r *PlainReportRenderer) lendingCard(msg Message) map[string]any {
	view := lendingViewFor(msg.Lending, msg.Location, msg.EvaluatedAt, r.location())
	elements := []map[string]any{markdown("**" + view.headline + "**")}
	for _, line := range view.lines {
		elements = append(elements, markdown(line))
	}
	if view.footer != "" {
		elements = append(elements, markdown("<font color='grey'>"+view.footer+"</font>"))
	}
	elements = append(elements, r.consoleButton())
	return map[string]any{
		"schema": "2.0",
		"config": map[string]any{"update_multi": true, "width_mode": "compact"},
		"header": map[string]any{
			"title":    map[string]any{"tag": "plain_text", "content": r.Title(msg)},
			"template": view.color,
		},
		"body": map[string]any{"elements": elements},
	}
}

func (r *PlainReportRenderer) lendingText(msg Message) string {
	view := lendingViewFor(msg.Lending, msg.Location, msg.EvaluatedAt, r.location())
	var b strings.Builder
	b.WriteString("【" + r.Title(msg) + "】\n")
	b.WriteString(view.headline + "\n")
	for _, line := range view.lines {
		b.WriteString(line + "\n")
	}
	if view.footer != "" {
		b.WriteString(view.footer + "\n")
	}
	return b.String()
}

func lendingViewFor(events []lending.NotifyEvent, location *time.Location, now time.Time, fallback *time.Location) lendingView {
	if location == nil {
		location = fallback
	}
	if location == nil {
		location = time.Local
	}
	events = append([]lending.NotifyEvent(nil), events...)
	sort.SliceStable(events, func(i, j int) bool { return events[i].OccurredAtMS < events[j].OccurredAtMS })
	if len(events) == 0 {
		return lendingView{headline: "托管通知", color: "blue"}
	}
	provider := providerName(events[0].Provider)
	if len(events) > 1 {
		return lendingBatchView(provider, events, location)
	}
	event := events[0]
	switch event.Kind {
	case lending.NotifyPaused:
		return lendingView{headline: provider + " 已暂停", lines: pauseLines(event), footer: lendingClock(location, event.OccurredAtMS, now), color: "red"}
	case lending.NotifyFailed:
		return lendingView{headline: provider + " 出错", lines: failureLines(event), footer: lendingClock(location, event.OccurredAtMS, now), color: "red"}
	default:
		return lendingView{
			headline: adjustmentHeadline(provider, event.Cards),
			lines:    adjustmentLines(event, location, now),
			footer:   lendingClock(location, event.OccurredAtMS, now),
			color:    "blue",
		}
	}
}

func lendingBatchView(provider string, events []lending.NotifyEvent, location *time.Location) lendingView {
	lines := make([]string, 0, len(events))
	for _, event := range events {
		clock := time.UnixMilli(event.OccurredAtMS).In(location).Format("15:04")
		lines = append(lines, clock+" "+adjustmentSummary(event))
	}
	return lendingView{headline: fmt.Sprintf("%s 夜间 %d 条", provider, len(events)), lines: lines, color: "blue"}
}

func adjustmentHeadline(provider string, cards []lending.NotifyCard) string {
	if len(cards) == 0 {
		return provider + " 已调节"
	}
	return fmt.Sprintf("%s 已调节 %d 张卡", provider, len(cards))
}

func adjustmentLines(event lending.NotifyEvent, location *time.Location, now time.Time) []string {
	var lines []string
	if pool := strings.TrimSpace(strings.Join(event.PoolLabels, "、")); pool != "" {
		lines = append(lines, "池："+pool)
	}
	for _, card := range event.Cards {
		lines = append(lines, cardLine(card))
	}
	lines = append(lines, "原因："+adjustmentReason(event.ReasonCode))
	if clock := lendingNextClock(location, event.NextEarliestMS, now); clock != "" {
		lines = append(lines, "下次最早 "+clock)
	}
	return lines
}

func adjustmentSummary(event lending.NotifyEvent) string {
	if len(event.Cards) == 0 {
		return "已调节"
	}
	shown := event.Cards
	if len(shown) > 3 {
		shown = shown[:3]
	}
	parts := make([]string, 0, len(shown))
	for _, card := range shown {
		parts = append(parts, cardLine(card))
	}
	summary := "已调节：" + strings.Join(parts, "、")
	if len(event.Cards) > len(shown) {
		summary += fmt.Sprintf(" 等 %d 张", len(event.Cards))
	}
	return summary
}

func cardLine(card lending.NotifyCard) string {
	name := strings.TrimSpace(card.Name)
	if name == "" {
		name = "凭证"
	}
	return fmt.Sprintf("%s %s → %s", name, priorityText(card.OldPriority), priorityText(card.NewPriority))
}

func priorityText(priority *int) string {
	if priority == nil {
		return "0"
	}
	return fmt.Sprintf("%d", *priority)
}

func pauseLines(event lending.NotifyEvent) []string {
	var lines []string
	if event.ReasonCode == lendingReasonManualPriorityChange && len(event.Cards) > 0 {
		for _, card := range event.Cards {
			name := strings.TrimSpace(card.Name)
			if name == "" {
				name = "凭证"
			}
			lines = append(lines, fmt.Sprintf("「%s」现在是 %s，不是 OMC 上次设的 %s", name, priorityText(card.NewPriority), priorityText(card.OldPriority)))
		}
	} else {
		lines = append(lines, "原因："+pauseReason(event))
	}
	lines = append(lines, "去控制台点「继续托管」")
	return lines
}

func failureLines(event lending.NotifyEvent) []string {
	uncertain := isUncertainFailure(event.ErrorCode)
	var lines []string
	if isIncompleteRecordFailure(event.ErrorCode) {
		// The record is batch-wide, so the sentence is not attached to one card.
		lines = append(lines, "这批的记录没存全，请到卡详情核对现在的数字")
	} else if event.ErrorCode == "internal_error" {
		// The loop stopped, often mid-write: batch-wide, and never "没写进去".
		lines = append(lines, internalErrorText)
	} else if len(event.Cards) == 0 {
		if uncertain {
			lines = append(lines, uncertainFailureText)
		} else {
			lines = append(lines, definiteFailureReason(event.ErrorCode))
		}
	} else {
		for _, card := range event.Cards {
			name := strings.TrimSpace(card.Name)
			if name == "" {
				name = "凭证"
			}
			if uncertain {
				lines = append(lines, "「"+name+"」"+uncertainFailureText)
			} else {
				lines = append(lines, "「"+name+"」"+definiteFailureReason(event.ErrorCode))
			}
		}
	}
	if uncertain && event.Retried > 0 {
		// Only the uncertain sentence carries the retry clause; a definite
		// failure's copy is complete without it.
		last := len(lines) - 1
		lines[last] += fmt.Sprintf("；已自动再试 %d 次", event.Retried)
	}
	lines = append(lines, "去控制台处理")
	return lines
}

// The reason codes are the contract's stable enums; the copy lives here so the
// page and the message cannot each invent a different sentence.
const lendingReasonManualPriorityChange = "manual_priority_change"

func adjustmentReason(code string) string {
	switch code {
	case "all_changed":
		return "先后翻了"
	case "advice_changed":
		return "建议变了"
	case "joined":
		return "刚加入托管"
	default:
		return "按最新建议"
	}
}

func pauseReason(event lending.NotifyEvent) string {
	switch event.ReasonCode {
	case lendingReasonManualPriorityChange:
		return "有人改过某张卡"
	case "operator_paused":
		return "点了暂停"
	case "operator_pause_all":
		return "点了全部暂停"
	case "master_switch_off":
		return "总开关已关"
	case "write_failed":
		return "写入失败"
	case "daily_limit":
		// The cap is configurable, so the sentence carries the count and the cap
		// the event reported. A value the sender did not supply falls back to the
		// wording without a number rather than inventing one; that can only be an
		// event stored before the cap travelled with it.
		name := ""
		if len(event.Cards) > 0 {
			name = strings.TrimSpace(event.Cards[0].Name)
		}
		if event.DailyCount > 0 && event.DailyLimit > 0 {
			if name != "" {
				return "「" + name + "」今天已被调节 " + strconv.Itoa(event.DailyCount) + " 次，到了上限 " +
					strconv.Itoa(event.DailyLimit) + "，明天再调"
			}
			return "今天已被调节 " + strconv.Itoa(event.DailyCount) + " 次，到了上限 " +
				strconv.Itoa(event.DailyLimit) + "，明天再调"
		}
		if event.DailyCount > 0 {
			// A count without the cap is a record from before the cap was carried
			// with the pause; keep the older sentence instead of printing a limit
			// this build only knows as a default.
			if name != "" {
				return "「" + name + "」今天已被调节 " + strconv.Itoa(event.DailyCount) + " 次，到了上限"
			}
			return "今天已被调节 " + strconv.Itoa(event.DailyCount) + " 次，到了上限"
		}
		// Without a count, reuse the status bar's sentence for the same reason code
		// so the two surfaces cannot word the same pause differently.
		return "到了每张卡每天的上限"
	case "restart_unverified":
		return "上次写到一半，请到卡详情核对后再继续"
	case "no_advice":
		return "暂时没有建议"
	case "reading_stale":
		return "读数过期"
	case "pool_too_small":
		return "能比的卡不够"
	case "awaiting_next_reading":
		return "等下一次读数确认"
	case "pool_interval":
		return "距上次调节不足 1 小时"
	case "write_busy":
		return "别的设置正在保存"
	case "not_managed":
		return "没有托管"
	case "joined":
		return "刚加入托管"
	default:
		return "已暂停"
	}
}

// isUncertainFailure separates "the write may have landed but the current number
// could not be read" from a definite failure. Saying "not written" for the
// former would be wrong, and the operator would look for the wrong thing.
func isUncertainFailure(code string) bool {
	switch code {
	case "unknown":
		return true
	}
	return false
}

// isIncompleteRecordFailure marks outcomes where at least one card was written
// but the batch record could not be stored, so the page and the gateway can
// disagree until the operator checks.
func isIncompleteRecordFailure(code string) bool {
	switch code {
	case "needs_review":
		return true
	}
	return false
}

const uncertainFailureText = "没读到现在的数字，请到卡详情核对"

// internalErrorText is batch-wide: the loop itself stopped, so the sentence must
// not be attached to one card and must not claim the write failed.
const internalErrorText = "托管停了，没有继续写，请到卡详情核对"

// definiteFailureReason only speaks for the contract's per-card failure codes.
// Anything else returns a neutral sentence: naming a failure the engine did not
// prove is worse than asking the operator to check.
func definiteFailureReason(code string) string {
	switch code {
	case "refused":
		return "没写进去，CPA 没有接受"
	case "readback_mismatch":
		return "没写进去，读回来还是旧数字"
	case "record_unavailable":
		return "记录写不进，没有改动任何卡"
	case "gateway_unavailable":
		return "连不上 CPA，没有改动任何卡"
	default:
		return "没成，请到卡详情核对"
	}
}

// lendingNextClock shortens a same-day instant to the clock time; a later day
// keeps the date so a morning summary still reads correctly.
func lendingNextClock(location *time.Location, nextMS *int64, now time.Time) string {
	if nextMS == nil {
		return ""
	}
	return lendingStamp(location, *nextMS, now)
}

func lendingClock(location *time.Location, atMS int64, now time.Time) string {
	if atMS == 0 {
		return ""
	}
	return "时间 " + lendingStamp(location, atMS, now)
}

func lendingStamp(location *time.Location, atMS int64, now time.Time) string {
	local := time.UnixMilli(atMS).In(location)
	if !now.IsZero() {
		current := now.In(location)
		if local.Year() == current.Year() && local.YearDay() == current.YearDay() {
			return local.Format("15:04")
		}
	}
	return local.Format("01-02 15:04")
}
