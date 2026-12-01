package aggnotify

import (
	"strings"
	"testing"
	"time"

	"PromAI/pkg/alerting/webhook"
	"PromAI/pkg/database"
	"PromAI/pkg/notify"
)

func TestRuleMatch(t *testing.T) {
	source := &database.ExternalAlertSource{ID: 3, Name: "n9e-prod"}
	rule := &database.AggregationNotifyRule{
		SourceIDs:       "1,3",
		SeverityFilter:  "critical,warning",
		RuleNamePattern: "CPU",
	}
	cases := []struct {
		name string
		ev   *webhook.AlertEvent
		want bool
	}{
		{"命中", &webhook.AlertEvent{State: "firing", RuleName: "CPU 过高", Severity: "critical"}, true},
		{"级别不符", &webhook.AlertEvent{State: "firing", RuleName: "CPU 过高", Severity: "info"}, false},
		{"规则名不符", &webhook.AlertEvent{State: "firing", RuleName: "内存过高", Severity: "critical"}, false},
		{"已恢复不触发", &webhook.AlertEvent{State: "resolved", RuleName: "CPU 过高", Severity: "critical"}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := ruleMatch(rule, c.ev, source); got != c.want {
				t.Fatalf("ruleMatch=%v want %v", got, c.want)
			}
		})
	}

	// 源 ID 不匹配
	other := &database.ExternalAlertSource{ID: 9, Name: "other"}
	ev := &webhook.AlertEvent{State: "firing", RuleName: "CPU 过高", Severity: "critical"}
	if ruleMatch(rule, ev, other) {
		t.Fatal("不同源 ID 不应命中")
	}
}

func TestRuleMatchEmptyFilters(t *testing.T) {
	source := &database.ExternalAlertSource{ID: 3, Name: "n9e-prod"}
	rule := &database.AggregationNotifyRule{} // 全部留空 = 全匹配
	ev := &webhook.AlertEvent{State: "firing", RuleName: "任意规则", Severity: "warning"}
	if !ruleMatch(rule, ev, source) {
		t.Fatal("空过滤条件应匹配所有 firing 事件")
	}
}

func TestBuildGroupKey(t *testing.T) {
	source := &database.ExternalAlertSource{ID: 3, Name: "n9e-prod"}
	ev := &webhook.AlertEvent{
		RuleName: "CPU 过高", Severity: "critical",
		Labels: map[string]string{"instance": "node-01"},
	}
	tests := []struct {
		groupBy string
		wantHas []string
	}{
		{"alertname", []string{"n=CPU 过高"}},
		{"severity,instance", []string{"s=critical", "i=node-01"}},
		{"source", []string{"src=n9e-prod"}},
		{"labels.instance", []string{"labels.instance=node-01"}},
	}
	for _, tt := range tests {
		rule := &database.AggregationNotifyRule{GroupBy: tt.groupBy}
		got := buildGroupKey(rule, ev, source)
		for _, want := range tt.wantHas {
			if !strings.Contains(got, want) {
				t.Fatalf("groupBy=%s key=%q 缺少 %q", tt.groupBy, got, want)
			}
		}
	}
}

func TestWindowDedupAndRender(t *testing.T) {
	rule := &database.AggregationNotifyRule{ID: 1, Name: "测试规则", GroupBy: "alertname", WindowSeconds: 120}

	// 直接构造窗口：两个不同 fingerprint（不同实例），其中一个重复触发 3 次
	w := &aggWindow{
		RuleID: 1, GroupKey: "n=CPU 过高", StartedAt: time.Now().Add(-30 * time.Second),
		Events: map[string]*aggEvent{
			"fp1": {RuleName: "CPU 过高", Severity: "critical", SourceName: "n9e-prod", Value: 95, Labels: map[string]string{"instance": "node-01"}, OccurredAt: time.Now(), Count: 3},
			"fp2": {RuleName: "CPU 过高", Severity: "warning", SourceName: "n9e-prod", Value: 88, Labels: map[string]string{"instance": "node-02"}, OccurredAt: time.Now(), Count: 1},
		},
	}
	if len(w.Events) != 2 {
		t.Fatalf("窗口内应有 2 个去重事件，实际 %d", len(w.Events))
	}
	card := DefaultEngine.renderCard(rule, w)
	if !strings.Contains(card.Title, "1 条通知") {
		t.Fatalf("卡片标题应展示通知条数: %s", card.Title)
	}
	if card.HeaderTemplate != "red" {
		t.Fatalf("含 critical 应使用 red 模板，实际 %s", card.HeaderTemplate)
	}
	if len(card.HeaderTags) == 0 || card.HeaderTags[0].Text != "致命" || card.HeaderTags[0].Color != "red" {
		t.Fatalf("标题级别徽章异常: %+v", card.HeaderTags)
	}
	if len(card.Groups) != 1 {
		t.Fatalf("同一 alertname 应聚为 1 组，实际 %d 组", len(card.Groups))
	}
	if card.Groups[0].Title != "CPU 过高" || len(card.Groups[0].Items) != 2 {
		t.Fatalf("分组标题/实例数异常: %+v", card.Groups[0])
	}
	if card.Groups[0].SeverityLabel != "致命" || card.Groups[0].SeverityColor != "red" {
		t.Fatalf("分组级别徽章异常: %+v", card.Groups[0])
	}
	// CPU 阈值 70/90：95% 红、88% 橙
	items := map[string]notify.AggCardItem{}
	for _, it := range card.Groups[0].Items {
		items[it.Instance] = it
	}
	if items["node-01"].Value != "95%" || items["node-01"].Color != "red" {
		t.Fatalf("95 应为红色: %+v", items["node-01"])
	}
	if items["node-02"].Value != "88%" || items["node-02"].Color != "orange" {
		t.Fatalf("88 应为橙色: %+v", items["node-02"])
	}
	// alertname 只作组标题出现一次，不再逐行重复
	if strings.Count(card.PlainText, "CPU 过高") != 1 {
		t.Fatalf("alertname 在纯文本中应只出现 1 次，实际 %d 次:\n%s", strings.Count(card.PlainText, "CPU 过高"), card.PlainText)
	}
	if !strings.Contains(card.PlainText, "node-01") || strings.Contains(card.PlainText, "×3") {
		t.Fatalf("明细应含实例但不含逐实例触发次数: %s", card.PlainText)
	}
	meta := metaValue(card.Meta, "降噪效果")
	if meta != "4 条告警 → 1 条通知" {
		t.Fatalf("降噪效果异常: %s", meta)
	}
	if metaValue(card.Meta, "覆盖范围") != "1 类告警 · 2 个实例" {
		t.Fatalf("覆盖范围异常: %s", metaValue(card.Meta, "覆盖范围"))
	}
	if !strings.Contains(metaValue(card.Meta, "告警级别"), "致命 3") {
		t.Fatalf("元信息缺少级别统计: %s", metaValue(card.Meta, "告警级别"))
	}
}

func TestRenderCardMultiGroups(t *testing.T) {
	rule := &database.AggregationNotifyRule{ID: 2, Name: "多规则", GroupBy: "alertname", WindowSeconds: 60}
	w := &aggWindow{
		RuleID: 2, StartedAt: time.Now().Add(-30 * time.Second),
		Events: map[string]*aggEvent{
			"fp1": {RuleName: "NodeFilesystemUsage", Severity: "warning", Value: 100, Labels: map[string]string{"instance": "192.168.2.170:9100"}, Count: 2},
			"fp2": {RuleName: "NodeFilesystemUsage", Severity: "warning", Value: 98.57, Labels: map[string]string{"instance": "192.168.1.203:9100"}, Count: 2},
			"fp3": {RuleName: "CPU 过高", Severity: "critical", Value: 95, Labels: map[string]string{"instance": "node-01"}, Count: 1},
		},
	}
	card := DefaultEngine.renderCard(rule, w)
	if len(card.Groups) != 2 {
		t.Fatalf("两个不同 alertname 应聚为 2 组，实际 %d", len(card.Groups))
	}
	names := map[string]bool{}
	for _, g := range card.Groups {
		names[g.Title] = true
	}
	if !names["NodeFilesystemUsage"] || !names["CPU 过高"] {
		t.Fatalf("分组标题缺失: %v", names)
	}
	if metaValue(card.Meta, "覆盖范围") != "2 类告警 · 3 个实例" {
		t.Fatalf("多组规模统计异常: %s", metaValue(card.Meta, "覆盖范围"))
	}
	if metaValue(card.Meta, "降噪效果") != "5 条告警 → 1 条通知" {
		t.Fatalf("多组降噪统计异常: %s", metaValue(card.Meta, "降噪效果"))
	}
	if strings.Count(card.PlainText, "NodeFilesystemUsage") != 1 {
		t.Fatalf("alertname 只应出现 1 次，实际 %d", strings.Count(card.PlainText, "NodeFilesystemUsage"))
	}
	// 磁盘阈值 80/95：100% 与 98.57% 均为红色，分组徽章按警告级
	for _, g := range card.Groups {
		if g.Title != "NodeFilesystemUsage" {
			continue
		}
		if g.SeverityLabel != "警告" || g.SeverityColor != "orange" {
			t.Fatalf("磁盘分组徽章异常: %+v", g)
		}
		for _, it := range g.Items {
			if it.Color != "red" || !strings.HasSuffix(it.Value, "%") {
				t.Fatalf("磁盘高值应为红色百分比: %+v", it)
			}
		}
	}
	// 未识别指标不应被错误套用百分比阈值
	plain, color := valueStyle("RequestLatency", 1200)
	if color != "" || plain != "1200" {
		t.Fatalf("未识别指标不应着色: value=%s color=%s", plain, color)
	}
}

func metaValue(meta []notify.AggCardKV, label string) string {
	for _, kv := range meta {
		if kv.Label == label {
			return kv.Value
		}
	}
	return ""
}

func TestSplitCSVAndContains(t *testing.T) {
	got := splitCSV(" 1, 2 ,,3 ")
	if len(got) != 3 || got[0] != "1" || got[2] != "3" {
		t.Fatalf("splitCSV 结果异常: %v", got)
	}
	if !containsStr(got, "2") || containsStr(got, "9") {
		t.Fatal("containsStr 判定错误")
	}
	if splitCSV("") != nil {
		t.Fatal("空字符串应返回 nil")
	}
}
