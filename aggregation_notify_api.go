package main

// 聚合通知规则 API：
//   GET    /api/promai/aggregation-notify-rules          列表
//   POST   /api/promai/aggregation-notify-rules          新建
//   GET    /api/promai/aggregation-notify-rules/:id      详情
//   PUT    /api/promai/aggregation-notify-rules/:id      更新
//   DELETE /api/promai/aggregation-notify-rules/:id      删除
//   GET    /api/promai/aggregation-notify-rules/adapters 已注册渠道适配器

import (
	"encoding/json"
	"net/http"
	"strings"

	"PromAI/pkg/alerting/aggnotify"
	"PromAI/pkg/database"
)

func (a *AdminAPI) handleAggregationNotifyRules(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case "GET":
		var list []database.AggregationNotifyRule
		database.DB.Order("id asc").Find(&list)
		writeJSON(w, list)
	case "POST":
		var rule database.AggregationNotifyRule
		if err := json.NewDecoder(r.Body).Decode(&rule); err != nil {
			writeError(w, 400, "请求体解析失败: "+err.Error())
			return
		}
		rule.ID = 0
		normalizeAggRule(&rule)
		if strings.TrimSpace(rule.Name) == "" {
			writeError(w, 400, "规则名称不能为空")
			return
		}
		if err := database.DB.Create(&rule).Error; err != nil {
			writeError(w, 500, "创建聚合通知规则失败: "+err.Error())
			return
		}
		writeJSON(w, rule)
	default:
		writeError(w, 405, "不支持的请求方法")
	}
}

func (a *AdminAPI) handleAggregationNotifyRuleByID(w http.ResponseWriter, r *http.Request) {
	// 子路径（非数字尾段）：/adapters
	if _, err := getLastPathID(r.URL.Path); err != nil {
		tail := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
		if tail == "adapters" && r.Method == "GET" {
			writeJSON(w, map[string]interface{}{"types": aggnotify.RegisteredTypes()})
			return
		}
		writeError(w, 404, "未知路径")
		return
	}
	id, _ := getLastPathID(r.URL.Path)
	var rule database.AggregationNotifyRule
	if err := database.DB.First(&rule, id).Error; err != nil {
		writeError(w, 404, "聚合通知规则不存在")
		return
	}
	switch r.Method {
	case "GET":
		writeJSON(w, rule)
	case "PUT":
		var input database.AggregationNotifyRule
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
			writeError(w, 400, "请求体解析失败: "+err.Error())
			return
		}
		if strings.TrimSpace(input.Name) == "" {
			writeError(w, 400, "规则名称不能为空")
			return
		}
		normalizeAggRule(&input)
		updates := map[string]interface{}{
			"name":                input.Name,
			"enabled":             input.Enabled,
			"source_ids":          input.SourceIDs,
			"channel_ids":         input.ChannelIDs,
			"window_seconds":      input.WindowSeconds,
			"group_by":            input.GroupBy,
			"severity_filter":     input.SeverityFilter,
			"rule_name_pattern":   input.RuleNamePattern,
			"ai_analysis_enabled": input.AIAnalysisEnabled,
		}
		if err := database.DB.Model(&database.AggregationNotifyRule{}).Where("id = ?", id).Updates(updates).Error; err != nil {
			writeError(w, 500, "更新聚合通知规则失败: "+err.Error())
			return
		}
		database.DB.First(&rule, id)
		writeJSON(w, rule)
	case "DELETE":
		if err := database.DB.Delete(&database.AggregationNotifyRule{}, id).Error; err != nil {
			writeError(w, 500, "删除失败: "+err.Error())
			return
		}
		writeJSON(w, map[string]interface{}{"ok": true})
	default:
		writeError(w, 405, "不支持的请求方法")
	}
}

func normalizeAggRule(rule *database.AggregationNotifyRule) {
	rule.Name = strings.TrimSpace(rule.Name)
	rule.SourceIDs = strings.TrimSpace(rule.SourceIDs)
	rule.ChannelIDs = strings.TrimSpace(rule.ChannelIDs)
	rule.GroupBy = strings.TrimSpace(rule.GroupBy)
	rule.SeverityFilter = strings.TrimSpace(rule.SeverityFilter)
	rule.RuleNamePattern = strings.TrimSpace(rule.RuleNamePattern)
	if rule.WindowSeconds <= 0 {
		rule.WindowSeconds = 120
	}
	if rule.GroupBy == "" {
		rule.GroupBy = "alertname"
	}
}
