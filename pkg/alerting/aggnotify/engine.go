package aggnotify

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"PromAI/pkg/alerting/webhook"
	"PromAI/pkg/database"
	"PromAI/pkg/notify"
	piagent "PromAI/pkg/pi-agent"
)

// aggEvent 窗口内去重后的单条告警（同一 fingerprint 累加 Count，不重复展示）
type aggEvent struct {
	RuleName   string
	Severity   string
	SourceName string
	Value      float64
	Labels     map[string]string
	OccurredAt time.Time
	Count      int
}

// aggWindow 一个"规则 + 分组维度"对应的聚合窗口
type aggWindow struct {
	RuleID    uint
	GroupKey  string
	StartedAt time.Time
	Events    map[string]*aggEvent // fingerprint -> event
}

// Engine 聚合引擎：按规则收集事件，窗口到期后 flush 成卡片推送。
type Engine struct {
	mu      sync.Mutex
	windows map[string]*aggWindow
	stopCh  chan struct{}
	once    sync.Once
}

// DefaultEngine 全局聚合引擎单例
var DefaultEngine = NewEngine()

func NewEngine() *Engine {
	return &Engine{windows: map[string]*aggWindow{}, stopCh: make(chan struct{})}
}

// Start 启动后台 flush 循环（每 3 秒检查一次到期窗口）。可重复调用，仅生效一次。
func (e *Engine) Start() {
	e.once.Do(func() {
		go e.loop()
		log.Printf("[AggNotify] 聚合引擎已启动（扫描周期 3s）")
	})
}

func (e *Engine) Stop() {
	select {
	case <-e.stopCh:
	default:
		close(e.stopCh)
	}
}

func (e *Engine) loop() {
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			e.flushDue()
		case <-e.stopCh:
			return
		}
	}
}

// Ingest 把一条告警事件投入所有匹配的聚合规则窗口。
// 返回 true 表示至少命中一条规则——命中后调用方应跳过逐条通知/逐条 AI，避免重复推送与重复烧 token。
func (e *Engine) Ingest(ev *webhook.AlertEvent, source *database.ExternalAlertSource) bool {
	if ev == nil || source == nil {
		return false
	}
	rules := e.enabledRules()
	matched := false
	fp := eventFingerprint(ev, source)
	for i := range rules {
		rule := &rules[i]
		if !ruleMatch(rule, ev, source) {
			continue
		}
		matched = true
		groupKey := buildGroupKey(rule, ev, source)
		key := fmt.Sprintf("%d|%s", rule.ID, groupKey)
		e.mu.Lock()
		w := e.windows[key]
		if w == nil {
			w = &aggWindow{RuleID: rule.ID, GroupKey: groupKey, StartedAt: time.Now(), Events: map[string]*aggEvent{}}
			e.windows[key] = w
		}
		if item := w.Events[fp]; item != nil {
			item.Count++
			item.Value = ev.Value
			item.OccurredAt = ev.OccurredAt
		} else {
			w.Events[fp] = &aggEvent{
				RuleName: ev.RuleName, Severity: ev.Severity, SourceName: source.Name,
				Value: ev.Value, Labels: ev.Labels, OccurredAt: ev.OccurredAt, Count: 1,
			}
		}
		e.mu.Unlock()
	}
	if matched {
		log.Printf("[AggNotify] 事件 rule=%s 命中 %d 条聚合规则", ev.RuleName, len(rules))
	}
	return matched
}

// flushDue 扫描到期窗口并异步 flush（避免阻塞扫描）
func (e *Engine) flushDue() {
	now := time.Now()
	type dueItem struct {
		key string
		w   *aggWindow
	}
	var due []dueItem
	e.mu.Lock()
	for key, w := range e.windows {
		sec := windowSeconds(w.RuleID)
		if now.Sub(w.StartedAt) >= time.Duration(sec)*time.Second {
			due = append(due, dueItem{key: key, w: w})
			delete(e.windows, key)
		}
	}
	e.mu.Unlock()
	for _, item := range due {
		go e.flush(item.w)
	}
}

// flush 渲染卡片 → 可选 AI 分析 → 按规则指定渠道分发
func (e *Engine) flush(w *aggWindow) {
	var rule database.AggregationNotifyRule
	if err := database.DB.First(&rule, w.RuleID).Error; err != nil || !rule.Enabled {
		return
	}
	card := e.renderCard(&rule, w)

	// AI 分析按规则独立开关：关闭时零 token 消耗
	if rule.AIAnalysisEnabled {
		if summary, err := e.analyze(&rule, w); err != nil {
			log.Printf("[AggNotify] 规则[%s] AI 分析失败: %v", rule.Name, err)
		} else if summary != "" {
			card.AISummary = summary
		}
	}

	channels := e.targetChannels(rule.ChannelIDs)
	if len(channels) == 0 {
		log.Printf("[AggNotify] 规则[%s] 无可用通知渠道，跳过推送", rule.Name)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	for i := range channels {
		ch := &channels[i]
		adapter := Get(ch.ChannelType)
		if adapter == nil {
			log.Printf("[AggNotify] 渠道类型 %s 未注册适配器，跳过", ch.ChannelType)
			continue
		}
		if err := adapter.Send(ctx, ch, card); err != nil {
			log.Printf("[AggNotify] 规则[%s] 渠道[%s] 推送失败: %v", rule.Name, ch.Name, err)
		} else {
			log.Printf("[AggNotify] 规则[%s] 渠道[%s] 聚合卡片已推送 (%d 条)", rule.Name, ch.Name, len(w.Events))
		}
	}
}

// renderCard 渲染聚合卡片：按 alertname 分组，alertname 只作组标题出现一次。
// 方案 C：header 按最高级别着色 + 徽章，分组标题带级别标签，值按指标阈值热力分色。
func (e *Engine) renderCard(rule *database.AggregationNotifyRule, w *aggWindow) *AggregateCard {
	events := make([]*aggEvent, 0, len(w.Events))
	for _, ev := range w.Events {
		events = append(events, ev)
	}
	sort.Slice(events, func(i, j int) bool {
		if events[i].RuleName != events[j].RuleName {
			return events[i].RuleName < events[j].RuleName
		}
		return events[i].OccurredAt.Before(events[j].OccurredAt)
	})

	total := 0
	sevCount := map[string]int{}
	groupNames := map[string]bool{}
	for _, ev := range events {
		total += ev.Count
		sevCount[ev.Severity] += ev.Count
		groupNames[ev.RuleName] = true
	}
	instanceCount := 0
	for _, ev := range events {
		if extractInstance(ev.Labels) != "" {
			instanceCount++
		}
	}
	severityText := formatSeverity(sevCount)
	// 整体最高级别决定 header 主题色与标题徽章
	topSeverity := "info"
	template := "blue"
	if sevCount["critical"] > 0 {
		topSeverity, template = "critical", "red"
	} else if sevCount["warning"] > 0 {
		topSeverity, template = "warning", "orange"
	}
	topLabel, topColor := severityBadge(topSeverity)
	headerTags := []notify.AggCardHeaderTag{
		{Text: topLabel, Color: topColor},
		{Text: "1 条通知", Color: "turquoise"},
	}

	// 聚合效果：N 条原始告警收敛为 1 条飞书通知（触发次数是内部去重计数，对阅读者无意义）
	title := fmt.Sprintf("告警聚合 · %s（1 条通知）", rule.Name)
	meta := []notify.AggCardKV{
		{Label: "时间窗口", Value: fmt.Sprintf("%s ~ %s", w.StartedAt.Format("01-02 15:04:05"), time.Now().Format("01-02 15:04:05"))},
		{Label: "降噪效果", Value: fmt.Sprintf("%d 条告警 → 1 条通知", total)},
		{Label: "覆盖范围", Value: fmt.Sprintf("%d 类告警 · %d 个实例", len(groupNames), instanceCount)},
		{Label: "告警级别", Value: severityText},
	}

	// 按 alertname 分组：一组一个标题，组内只列 实例 / 值
	groupMap := map[string]*notify.AggCardGroup{}
	groupSev := map[string]string{}
	groupOrder := make([]string, 0, len(groupNames))
	for _, ev := range events {
		name := ev.RuleName
		if name == "" {
			name = "未命名告警"
		}
		g := groupMap[name]
		if g == nil {
			g = &notify.AggCardGroup{Title: name}
			groupMap[name] = g
			groupOrder = append(groupOrder, name)
		}
		if sevRank(ev.Severity) > sevRank(groupSev[name]) {
			groupSev[name] = ev.Severity
		}
		display, color := valueStyle(name, ev.Value)
		g.Items = append(g.Items, notify.AggCardItem{
			Instance: extractInstance(ev.Labels),
			Value:    display,
			Color:    color,
		})
	}
	groups := make([]notify.AggCardGroup, 0, len(groupOrder))
	for _, name := range groupOrder {
		g := groupMap[name]
		g.SeverityLabel, g.SeverityColor = severityBadge(groupSev[name])
		groups = append(groups, *g)
	}

	// 纯文本渠道：标题 + 元信息 + 按 组 → 实例 缩进
	var plain strings.Builder
	plain.WriteString(title + "\n")
	for _, kv := range meta {
		plain.WriteString(kv.Label + "：" + kv.Value + "\n")
	}
	for _, g := range groups {
		plain.WriteString("\n" + g.Title + "\n")
		for _, it := range g.Items {
			line := "  - " + it.Instance
			if it.Value != "" {
				line += "：" + it.Value
			}
			plain.WriteString(line + "\n")
		}
	}

	return &AggregateCard{
		Title:          title,
		HeaderTemplate: template,
		HeaderTags:     headerTags,
		Meta:           meta,
		Groups:         groups,
		PlainText:      plain.String(),
	}
}

// severityBadge 把级别转换为徽章文案与飞书颜色枚举。
func severityBadge(s string) (string, string) {
	switch strings.ToLower(s) {
	case "critical":
		return "致命", "red"
	case "warning":
		return "警告", "orange"
	case "info":
		return "信息", "blue"
	default:
		return "告警", "grey"
	}
}

// valueStyle 按告警名推断指标类型并给出阈值热力色。
// 仅对识别的百分比类指标着色，避免用磁盘阈值错误渲染延迟/错误数等指标。
func valueStyle(name string, v float64) (string, string) {
	n := strings.ToLower(name)
	var warn, crit float64
	switch {
	case strings.Contains(n, "filesystem") || strings.Contains(n, "disk") || strings.Contains(n, "磁盘") ||
		strings.Contains(n, "volume") || strings.Contains(n, "inode") || strings.Contains(n, "mount"):
		warn, crit = 80, 95
	case strings.Contains(n, "cpu") || strings.Contains(n, "load"):
		warn, crit = 70, 90
	case strings.Contains(n, "mem") || strings.Contains(n, "内存"):
		warn, crit = 80, 90
	}
	if warn <= 0 {
		return formatValue(v), ""
	}
	color := "green"
	if v >= crit {
		color = "red"
	} else if v >= warn {
		color = "orange"
	}
	return formatValue(v) + "%", color
}

// analyze 对整批告警做一次根因分析并落库（Type=aggregation_notify）
func (e *Engine) analyze(rule *database.AggregationNotifyRule, w *aggWindow) (string, error) {
	if piagent.DefaultAgentHandler == nil || !piagent.DefaultAgentHandler.AIEnabled() {
		return "", fmt.Errorf("AI 未启用")
	}
	prompt := buildAggregatePrompt(rule, w)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	res, err := piagent.DefaultAgentHandler.RunHeadless(ctx, prompt, 0)
	if res == nil {
		return "", err
	}
	refID := fmt.Sprintf("agg-%d-%d", rule.ID, w.StartedAt.Unix())
	rec := database.AiAnalysisRecord{
		Type: "aggregation_notify", RefID: refID, ModelName: res.ModelName,
		Prompt: prompt, Result: res.Text, Status: "success", DurationMs: res.Duration.Milliseconds(),
		CreatedAt: time.Now(),
	}
	if err != nil {
		rec.Status = "failed"
		rec.Error = err.Error()
	}
	piagent.FillTokenUsage(&rec, res)
	if dbErr := database.DB.Create(&rec).Error; dbErr != nil {
		log.Printf("[AggNotify] 保存 AI 分析记录失败: %v", dbErr)
	}
	return res.Text, err
}

// buildAggregatePrompt 构造聚合批次根因分析 Prompt
func buildAggregatePrompt(rule *database.AggregationNotifyRule, w *aggWindow) string {
	var b strings.Builder
	b.WriteString("你是 PromAI 的资深运维监控专家。下面是一段时间内聚合的多条告警，请做一次整体根因分析。\n\n")
	fmt.Fprintf(&b, "## 聚合规则\n- 名称: %s\n- 分组维度: %s\n- 窗口: %s ~ %s\n\n",
		rule.Name, rule.GroupBy, w.StartedAt.Format("2006-01-02 15:04:05"), time.Now().Format("2006-01-02 15:04:05"))
	b.WriteString("## 告警清单（按严重度排序）\n")
	events := make([]*aggEvent, 0, len(w.Events))
	for _, ev := range w.Events {
		events = append(events, ev)
	}
	sort.Slice(events, func(i, j int) bool { return sevRank(events[i].Severity) > sevRank(events[j].Severity) })
	for i, ev := range events {
		fmt.Fprintf(&b, "%d. [%s] %s ×%d 实例=%s 值=%s 来源=%s\n",
			i+1, ev.Severity, ev.RuleName, ev.Count, extractInstance(ev.Labels), formatValue(ev.Value), ev.SourceName)
		if len(ev.Labels) > 0 {
			keys := make([]string, 0, len(ev.Labels))
			for k := range ev.Labels {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				fmt.Fprintf(&b, "   - %s=%s\n", k, ev.Labels[k])
			}
		}
	}
	b.WriteString(`
## 输出要求
请用 Markdown 输出，控制在 400 字以内：
1. 🎯 共同根因：这些告警最可能的共同根因（2-3 个，按概率排序）
2. 🔗 关联分析：告警之间是否存在因果/连锁关系
3. 🔍 排查建议：3 条以内可执行的排查步骤
4. 🛠 处理建议：简要应对措施
如果信息不足，请明确指出缺少什么数据。`)
	return b.String()
}

// ---------- 规则匹配 / 配置读取 ----------

func (e *Engine) enabledRules() []database.AggregationNotifyRule {
	var rules []database.AggregationNotifyRule
	database.DB.Where("enabled = ?", true).Order("id asc").Find(&rules)
	return rules
}

func ruleMatch(rule *database.AggregationNotifyRule, ev *webhook.AlertEvent, source *database.ExternalAlertSource) bool {
	if ev.State != "firing" {
		return false
	}
	if ids := splitCSV(rule.SourceIDs); len(ids) > 0 && !containsStr(ids, strconv.FormatUint(uint64(source.ID), 10)) {
		return false
	}
	if sevs := splitCSV(rule.SeverityFilter); len(sevs) > 0 && !containsStr(sevs, ev.Severity) {
		return false
	}
	if pattern := strings.TrimSpace(rule.RuleNamePattern); pattern != "" && !strings.Contains(ev.RuleName, pattern) {
		return false
	}
	return true
}

// buildGroupKey 按 GroupBy 维度生成分组键（缺省按 alertname）
func buildGroupKey(rule *database.AggregationNotifyRule, ev *webhook.AlertEvent, source *database.ExternalAlertSource) string {
	dims := splitCSV(rule.GroupBy)
	if len(dims) == 0 {
		dims = []string{"alertname"}
	}
	parts := make([]string, 0, len(dims))
	for _, d := range dims {
		switch strings.ToLower(strings.TrimSpace(d)) {
		case "alertname":
			parts = append(parts, "n="+ev.RuleName)
		case "severity":
			parts = append(parts, "s="+ev.Severity)
		case "source":
			parts = append(parts, "src="+source.Name)
		case "instance":
			parts = append(parts, "i="+extractInstance(ev.Labels))
		default:
			// 自定义标签维度：labels.<key>
			if strings.HasPrefix(d, "labels.") {
				parts = append(parts, d+"="+ev.Labels[strings.TrimPrefix(d, "labels.")])
			}
		}
	}
	return strings.Join(parts, "|")
}

func (e *Engine) targetChannels(idsCSV string) []database.NotificationChannel {
	var list []database.NotificationChannel
	query := database.DB.Where("enabled = ?", true)
	if ids := splitCSV(idsCSV); len(ids) > 0 {
		query = query.Where("id IN ?", ids)
	}
	query.Find(&list)
	return list
}

func windowSeconds(ruleID uint) int {
	var rule database.AggregationNotifyRule
	if err := database.DB.Select("window_seconds").First(&rule, ruleID).Error; err != nil {
		return 120
	}
	if rule.WindowSeconds <= 0 {
		return 120
	}
	return rule.WindowSeconds
}

// ---------- 工具函数 ----------

func eventFingerprint(ev *webhook.AlertEvent, source *database.ExternalAlertSource) string {
	h := sha256.New()
	fmt.Fprintf(h, "src=%d|rid=%s|name=%s|", source.ID, ev.ExternalID, ev.RuleName)
	keys := make([]string, 0, len(ev.Labels))
	for k := range ev.Labels {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		h.Write([]byte(k))
		h.Write([]byte{0})
		h.Write([]byte(ev.Labels[k]))
		h.Write([]byte{1})
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

func extractInstance(labels map[string]string) string {
	for _, k := range []string{"instance", "ident", "host", "hostname", "device", "ip", "private_ip", "resource_name", "node", "pod"} {
		if v := labels[k]; v != "" {
			return v
		}
	}
	return ""
}

func sevRank(s string) int {
	switch strings.ToLower(s) {
	case "critical":
		return 3
	case "warning":
		return 2
	case "info":
		return 1
	default:
		return 0
	}
}

func formatSeverity(counts map[string]int) string {
	parts := make([]string, 0, len(counts))
	for _, s := range []string{"critical", "warning", "info", "normal"} {
		if n := counts[s]; n > 0 {
			label := map[string]string{"critical": "致命", "warning": "警告", "info": "信息", "normal": "正常"}[s]
			parts = append(parts, fmt.Sprintf("%s %d", label, n))
		}
	}
	if len(parts) == 0 {
		return "—"
	}
	return strings.Join(parts, " · ")
}

func formatValue(v float64) string {
	if v == float64(int64(v)) {
		return strconv.FormatInt(int64(v), 10)
	}
	return fmt.Sprintf("%.2f", v)
}

func splitCSV(s string) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if v := strings.TrimSpace(p); v != "" {
			out = append(out, v)
		}
	}
	return out
}

func containsStr(list []string, target string) bool {
	for _, v := range list {
		if v == target {
			return true
		}
	}
	return false
}
