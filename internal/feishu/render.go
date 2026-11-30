package feishu

import (
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"github.com/oh-my-cpa/oh-my-cpa/internal/lending"
)

// KindQuery marks an on-demand status reply (the @-mention / private-chat query
// path).
const KindQuery = "query"

// KindSummary marks a scheduled or quiet-end digest.
const KindSummary = "summary"

const KindMorning = "morning"

// KindAlertBatch carries same-cycle monitoring alerts or a quiet-end merge in a
// single notification.
const KindAlertBatch = "alert_batch"

// defaultTitles map an alert kind onto its human title. A summary or a query has
// its own title.
var defaultTitles = map[string]string{
	AlertCredential:         "凭证失效",
	AlertQuotaLow:           "额度将耗尽",
	AlertQuotaExhausted:     "额度已耗尽",
	AlertReadingMissing:     "数据缺失",
	AlertChannelUnavailable: "渠道不可用",
	AlertMonitorDown:        "监控停摆",
	KindQuery:               "额度查询",
	KindSummary:             "额度汇总",
	KindMorning:             "额度早报",
	KindAlertBatch:          "异常提醒",
	KindLendingAdjusted:     "托管 · 已调节",
	KindLendingPaused:       "托管 · 已暂停",
	KindLendingFailed:       "托管 · 出错",
	KindLendingBatch:        "托管 · 夜间汇总",
}

// Message is the channel-agnostic view model both the text reply and the card are
// rendered from. Keeping one projection is what stops the two surfaces from
// drifting apart.
type Message struct {
	// EvidenceChecked prevents a renderer from reintroducing report risks after delivery filtering.
	EvidenceChecked         bool
	ChannelUnavailableAfter time.Duration
	Kind                    string
	// Title, when set, overrides the kind's default title.
	Title string
	// Report is present for query and digest messages.
	Report *Report
	// Body is a short human note shown above the report.
	Body string
	// Freshness is the label shown next to the data time.
	Freshness string
	// Notice is the prominent warning line, empty when the data is current.
	Notice string
	// Detailed expands every window of a single channel.
	Detailed bool
	// Alerts are the alert rows of an alert notice (immediate push) or digest.
	Alerts []Alert
	// Pending and Tight describe a scheduled digest: the open items and the tight
	// channels. They are display-only.
	Pending []PendingItem
	Tight   []TightChannel
	// Lending carries managed-lending events. Their times use Location, which is
	// the console's effective zone rather than the bot's display setting.
	Lending  []lending.NotifyEvent
	Location *time.Location
	// Omitted counts findings the payload limit kept out of Alerts.
	Omitted int
	// GeneratedAt is caller context (report aggregation or notification creation),
	// never a substitute for any individual evidence clock.
	GeneratedAt time.Time
	EvaluatedAt time.Time
}

// ReportRenderer keeps transport independent of the bounded decision card.
type ReportRenderer interface {
	// Text renders the plain-text form used by chat replies and logs.
	Text(msg Message) string
	// Card renders the full Feishu interactive card (schema 2.0).
	Card(msg Message) map[string]any
	// CardSimple renders the degraded card used when the full card is rejected.
	CardSimple(msg Message) map[string]any
}

// PlainReportRenderer draws a decision followed by at most three actionable
// points. Text retains the diagnostic report for internal callers.
//
// The location is stored atomically so a settings reload can retarget the display
// time zone while a reply is being rendered.
type PlainReportRenderer struct {
	loc        atomic.Pointer[time.Location]
	consoleURL string
}

// NewPlainReportRenderer builds a renderer. A nil location uses the server
// location.
func NewPlainReportRenderer(loc *time.Location) *PlainReportRenderer {
	renderer := &PlainReportRenderer{}
	renderer.SetLocation(loc)
	return renderer
}

// SetLocation retargets the display time zone. A nil location is ignored.
func (r *PlainReportRenderer) SetLocation(loc *time.Location) {
	if loc == nil {
		loc = time.Local
	}
	r.loc.Store(loc)
}

func (r *PlainReportRenderer) location() *time.Location {
	if loc := r.loc.Load(); loc != nil {
		return loc
	}
	return time.Local
}

// Title resolves the message title: its own, then the kind default.
func (r *PlainReportRenderer) Title(msg Message) string {
	if strings.TrimSpace(msg.Title) != "" {
		return strings.TrimSpace(msg.Title)
	}
	if strings.HasPrefix(msg.Kind, predictionKindPrefix) {
		windows := 0
		for _, alert := range msg.Alerts {
			if alert.Kind == predictionKindPrefix {
				windows++
			}
		}
		if windows > 0 {
			return fmt.Sprintf("%d 个窗口撑不到重置", windows)
		}
		return "OMC 额度预测"
	}
	if title, ok := defaultTitles[msg.Kind]; ok {
		return title
	}
	return "额度通知"
}

// Text renders the plain-text form.
func (r *PlainReportRenderer) Text(msg Message) string {
	if len(msg.Lending) > 0 {
		return r.lendingText(msg)
	}
	var b strings.Builder
	b.WriteString("【" + r.Title(msg) + "】")
	if msg.Freshness != "" {
		b.WriteString(" · 报告缓存标签 " + msg.Freshness)
	}
	b.WriteByte('\n')
	if conclusion := decisionConclusion(msg, decisionAlerts(msg)); conclusion != msg.Body {
		b.WriteString(conclusion + "\n")
	}
	if msg.Notice != "" {
		b.WriteString("⚠️ " + oneLine(msg.Notice) + "\n")
	}
	if msg.Body != "" {
		b.WriteString(msg.Body)
		b.WriteByte('\n')
	}
	if msg.Report != nil && len(msg.Report.Providers) > 0 {
		b.WriteString(r.textProviders(msg.Report, msg.Detailed, messageTime(msg)))
	}
	for _, alert := range decisionRiskAlerts(decisionAlerts(msg)) {
		b.WriteString(r.textAlert(alert))
	}
	if diagnostic := r.diagnosticText(msg); diagnostic != "" {
		b.WriteString("\n" + diagnostic + "\n")
	}
	if len(msg.Tight) > 0 {
		b.WriteString("\n历史渠道汇总（当前资格未知）：\n")
		for _, tight := range msg.Tight {
			fmt.Fprintf(&b, "%s 最佳账号剩余 %.0f%%\n", providerName(tight.Provider), tight.BestRemaining)
		}
	}
	if strings.TrimSpace(b.String()) == "【"+r.Title(msg)+"】\n" {
		b.WriteString("暂无可展示的额度信息。\n")
	}
	return strings.TrimRight(b.String(), "\n") + "\n"
}

func (r *PlainReportRenderer) textProviders(rep *Report, detailed bool, now time.Time) string {
	var b strings.Builder
	for _, p := range rep.Providers {
		b.WriteString(r.providerLine(p, detailed, now))
	}
	return b.String()
}

func (r *PlainReportRenderer) providerLine(p ProviderReport, detailed bool, now time.Time) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s\n", providerName(p.Provider))
	if p.Error != "" {
		fmt.Fprintf(&b, "  · 渠道错误：%s\n", oneLine(p.Error))
		return b.String()
	}
	for _, account := range p.Accounts {
		label := account.Label
		if label == "" {
			label = "账号"
		}
		status := stateLabel(account.State)
		if !hasFreshQuotaReading(account, now) {
			status = "历史读数，当前状态待确认"
		}
		fmt.Fprintf(&b, "  · %s [%s]%s\n", oneLine(label), status, disabledSuffix(account.Disabled))
		fmt.Fprintf(&b, "      %s\n", r.diagnosticClock("额度观察", account.ObservedAt, now))
		shown := account.Windows
		if !detailed && len(shown) > 2 {
			shown = shown[:2]
		}
		for _, window := range shown {
			fmt.Fprintf(&b, "      %s\n", r.windowLine(window))
		}
		if !detailed && len(account.Windows) > len(shown) {
			fmt.Fprintf(&b, "      …另有 %d 个窗口，@我 %s 查看明细\n", len(account.Windows)-len(shown), p.Provider)
		}
	}
	return b.String()
}

func (r *PlainReportRenderer) textAlert(alert Alert) string {
	var b strings.Builder
	fmt.Fprintf(&b, "\n[%s] %s\n", severityLabel(alert.Severity), oneLine(alert.Title))
	fmt.Fprintf(&b, "  %s\n", r.alertClock(alert))
	if alert.Detail != "" {
		fmt.Fprintf(&b, "  %s\n", oneLine(alert.Detail))
	}
	for _, fact := range alert.Facts {
		fmt.Fprintf(&b, "  - %s\n", oneLine(fact))
	}
	if alert.Advice != "" {
		fmt.Fprintf(&b, "  建议：%s\n", oneLine(alert.Advice))
	}
	return b.String()
}

// windowLine renders one window with its exact evidence.
func (r *PlainReportRenderer) windowLine(window Window) string {
	return fmt.Sprintf("[%s] %s 已用 %s（%s 刷新）",
		scopeLabel(window.Scope), windowLabel(window), percent(window.UsedPercent), r.resetText(window))
}

func (r *PlainReportRenderer) resetText(window Window) string {
	if window.ResetAt != nil && !window.ResetAt.IsZero() {
		return r.formatShort(*window.ResetAt)
	}
	return "未上报"
}

func (r *PlainReportRenderer) formatTime(t time.Time) string {
	if t.IsZero() {
		return "时间未知"
	}
	return t.In(r.location()).Format("2006-01-02 15:04")
}

func (r *PlainReportRenderer) formatShort(t time.Time) string {
	if t.IsZero() {
		return "未上报"
	}
	return t.In(r.location()).Format("01-02 15:04")
}

func windowLabel(window Window) string {
	if strings.TrimSpace(window.Label) != "" {
		return window.Label
	}
	if strings.TrimSpace(window.Name) != "" {
		return window.Name
	}
	return "窗口"
}

func scopeLabel(scope string) string {
	switch scope {
	case ScopeAccount:
		return "账号"
	case "model":
		return "模型"
	case "group":
		return "分组"
	default:
		if scope == "" {
			return "范围未申明"
		}
		return scope
	}
}

func stateLabel(state string) string {
	switch state {
	case StateHealthy:
		return "正常"
	case StateLimited:
		return "范围受限"
	case StateNotice:
		return "注意"
	case StateWarning:
		return "告警"
	case StateExhausted:
		return "耗尽"
	case StateInvalid:
		return "失效"
	case StateSuspect:
		return "疑似异常"
	case StateStale:
		return "数据过期"
	case StateUnknown:
		return "未知"
	default:
		if state == "" {
			return "未知"
		}
		return state
	}
}

func severityLabel(severity string) string {
	switch severity {
	case SeverityUrgent:
		return "紧急"
	case SeverityWarn:
		return "警告"
	default:
		if severity == "" {
			return "提示"
		}
		return severity
	}
}

func disabledSuffix(disabled bool) string {
	if disabled {
		return "（已停用）"
	}
	return ""
}

func percent(value *float64) string {
	if value == nil {
		return "未上报"
	}
	return fmt.Sprintf("%.1f%%", *value)
}

// oneLine collapses whitespace so a multi-line upstream message cannot break the
// card layout.
func oneLine(text string) string {
	return strings.Join(strings.Fields(text), " ")
}
