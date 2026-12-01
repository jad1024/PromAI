package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"PromAI/pkg/database"
	piagent "PromAI/pkg/pi-agent"
)

// ===== 业务透视（华为云 ELB）AI 根因分析 =====
// 接收前端当前视图的故障快照，构造带上下游依赖的 Prompt，复用 AI 底座做多 ELB 关联根因分析。

type hwAIResource struct {
	Name       string   `json:"name"`
	Level      string   `json:"level"`      // elb / listener / pool / host
	Status     string   `json:"status"`     // ok / warn / crit
	Parent     string   `json:"parent"`     // 上游资源名，用于还原 ELB→监听器→主机 依赖
	Sub        string   `json:"sub"`        // 卡片副标题（关键指标摘要）
	Faults     []string `json:"faults"`     // 自身故障项文本（"CPU 92%" 等）
	AllFaults  []string `json:"all_faults"` // 自身+子孙聚合故障项
	InBps      float64  `json:"in_bps"`
	OutBps     float64  `json:"out_bps"`
	PublicIn   float64  `json:"public_in_bps"`
	PublicOut  float64  `json:"public_out_bps"`
	PrivateIn  float64  `json:"private_in_bps"`
	PrivateOut float64  `json:"private_out_bps"`
	InChange   float64  `json:"in_change"`
	OutChange  float64  `json:"out_change"`
	CPU        *int     `json:"cpu,omitempty"`
	Mem        *int     `json:"mem,omitempty"`
}

type hwAIProbeResult struct {
	Name   string `json:"name"`   // 业务名 / API 名
	Host   string `json:"host"`   // 实际探测目标
	Status string `json:"status"` // ok / warn / crit
	Detail string `json:"detail"` // 失败原因
}

func (a *AdminAPI) handleHuaweiAIAnalyze(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, 405, "仅支持 POST")
		return
	}
	var req struct {
		ConfigID  uint               `json:"config_id"`
		Scope     string             `json:"scope"` // all / elb / listener，描述当前分析范围
		Resources []hwAIResource     `json:"resources"`
		Probes    []hwAIProbeResult  `json:"probes"`
		Prompt    string             `json:"prompt"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, 400, "请求体解析失败: "+err.Error())
		return
	}
	if len(req.Resources) == 0 && len(req.Probes) == 0 {
		writeError(w, 400, "当前视图没有可分析的资源或拨测结果")
		return
	}
	if piagent.DefaultAgentHandler == nil || !piagent.DefaultAgentHandler.AIEnabled() {
		writeError(w, 503, "AI 未启用或未配置模型，无法执行根因分析")
		return
	}

	prompt := buildHuaweiRootCausePrompt(req.Scope, req.Resources, req.Probes)
	if strings.TrimSpace(req.Prompt) != "" {
		prompt += "\n\n## 用户补充\n" + strings.TrimSpace(req.Prompt)
	}

	ctx, cancel := context.WithTimeout(r.Context(), 150*time.Second)
	defer cancel()
	res, aiErr := piagent.DefaultAgentHandler.RunHeadless(ctx, prompt, 0)

	refID := fmt.Sprintf("hw_elb_%d_%d", req.ConfigID, time.Now().Unix())
	rec := database.AiAnalysisRecord{
		Type: "huawei_elb", RefID: refID, Prompt: prompt,
		Status: "success", CreatedAt: time.Now(),
	}
	text, modelName := "", ""
	if aiErr != nil {
		rec.Status = "failed"
		rec.Error = aiErr.Error()
	} else if res != nil {
		text, modelName = res.Text, res.ModelName
		rec.Result, rec.ModelName = res.Text, res.ModelName
		rec.DurationMs = res.Duration.Milliseconds()
	}
	// 失败也可能已消耗 token（如超时前的多轮工具调用），res 非 nil 时一律统计。
	if res != nil {
		piagent.FillTokenUsage(&rec, res)
	}
	if database.DB != nil {
		database.DB.Create(&rec)
	}

	stats := map[string]int{"total": len(req.Resources), "crit": 0, "warn": 0}
	for _, rs := range req.Resources {
		if rs.Status == "crit" {
			stats["crit"]++
		} else if rs.Status == "warn" {
			stats["warn"]++
		}
	}
	if aiErr != nil {
		writeJSON(w, map[string]any{
			"success": false, "error": aiErr.Error(), "ref_id": refID, "stats": stats,
		})
		return
	}
	writeJSON(w, map[string]any{
		"success": true, "text": text, "model": modelName,
		"ref_id": refID, "at": time.Now(), "stats": stats,
	})
}

// buildHuaweiRootCausePrompt 把 ELB 上下游依赖 + 故障聚合 + 拨测结果组织成根因分析上下文。
func buildHuaweiRootCausePrompt(scope string, resources []hwAIResource, probes []hwAIProbeResult) string {
	var b strings.Builder
	b.WriteString("你是 PromAI，正在对华为云 ELB 业务拓扑做多资源关联根因分析。\n")
	b.WriteString("这是业务透视页面当前时刻的实时快照，你的目标是：当多个 ELB / 资源同时异常时，找出真正的根因源头，理清上下游因果链，给出可执行的处理建议。\n\n")

	scopeName := map[string]string{"all": "全部 ELB", "elb": "单个 ELB 链路", "listener": "监听器链路"}
	sc := scopeName[scope]
	if sc == "" {
		sc = "当前视图"
	}
	crit, warn := 0, 0
	for _, rs := range resources {
		if rs.Status == "crit" {
			crit++
		} else if rs.Status == "warn" {
			warn++
		}
	}
	fmt.Fprintf(&b, "## 分析范围\n%s（资源 %d 个，严重 crit %d，警告 warn %d，拨测项 %d）\n\n", sc, len(resources), crit, warn, len(probes))

	b.WriteString("## 上下游依赖说明\n")
	b.WriteString("资源按 Parent 字段还原依赖：ELB → 监听器 → 后端服务器组 → 后端主机。\n")
	b.WriteString("同一根因可能沿依赖链让多个上游资源同时异常（例如一批后端主机 CPU 打满会导致挂在它们下面的多个 ELB 都告警）——请优先判断是否存在这种「单点上游故障扩散」，不要把每个告警都当成独立问题。\n\n")

	b.WriteString("## 资源快照（按异常优先排列）\n")
	if len(resources) == 0 {
		b.WriteString("- 无资源快照\n")
	}
	order := make([]hwAIResource, len(resources))
	copy(order, resources)
	sort.SliceStable(order, func(i, j int) bool {
		rank := map[string]int{"crit": 3, "warn": 2, "ok": 1}
		return rank[order[i].Status] > rank[order[j].Status]
	})
	limit := len(order)
	if limit > 40 {
		limit = 40
	}
	for i, rs := range order[:limit] {
		fmt.Fprintf(&b, "- [%s] %s（层级 %s，上游 %s）%s\n", strings.ToUpper(rs.Status), rs.Name, rs.Level, orDash(rs.Parent), orDash(rs.Sub))
		if rs.CPU != nil || rs.Mem != nil {
			fmt.Fprintf(&b, "    - 主机指标：CPU %s，内存 %s\n", pctStr(rs.CPU), pctStr(rs.Mem))
		}
		if rs.InChange != 0 || rs.OutChange != 0 {
			fmt.Fprintf(&b, "    - 流量环比：入 %+.1f%%，出 %+.1f%%\n", rs.InChange, rs.OutChange)
		}
		if (rs.InBps != 0 || rs.OutBps != 0) && scope != "listener" {
			fmt.Fprintf(&b, "    - 实时流量：入 %.1f KB/s，出 %.1f KB/s\n", rs.InBps/1024, rs.OutBps/1024)
		}
		if len(rs.Faults) > 0 {
			fmt.Fprintf(&b, "    - 自身故障：%s\n", strings.Join(rs.Faults, "；"))
		}
		if len(rs.AllFaults) > 0 && strings.Join(rs.AllFaults, "；") != strings.Join(rs.Faults, "；") {
			f := rs.AllFaults
			if len(f) > 8 {
				f = f[:8]
			}
			fmt.Fprintf(&b, "    - 含下游故障：%s\n", strings.Join(f, "；"))
		}
		if i == limit-1 && len(order) > limit {
			fmt.Fprintf(&b, "- ...另有 %d 个资源（正常或低优先级）未展开\n", len(order)-limit)
		}
	}

	b.WriteString("\n## API 拨测结果\n")
	if len(probes) == 0 {
		b.WriteString("- 无拨测数据\n")
	}
	pLimit := len(probes)
	if pLimit > 20 {
		pLimit = 20
	}
	for _, p := range probes[:pLimit] {
		fmt.Fprintf(&b, "- [%s] %s @ %s %s\n", strings.ToUpper(orDefault(p.Status, "unknown")), p.Name, orDash(p.Host), orDash(p.Detail))
	}
	if len(probes) > pLimit {
		fmt.Fprintf(&b, "- ...另有 %d 个拨测项\n", len(probes)-pLimit)
	}

	b.WriteString("\n## 输出要求\n")
	b.WriteString("1) 【根因 Top 3】按可能性排序。每个根因写清：判断依据（引用具体资源的故障/指标/依赖）、影响范围（哪些 ELB/服务被波及）、因果链（源头 → 扩散路径）。\n")
	b.WriteString("2) 【处置建议】每个根因给出可直接执行的动作（扩容/限流/重启/查某指标/联系某团队），按优先级排列。\n")
	b.WriteString("3) 【关联判断】明确回答：多个同时告警是同一个根因扩散，还是多个独立问题？给出判断理由。\n")
	b.WriteString("4) 只基于上述快照数据；数据不足以定位时明确写「数据不足，建议补充 X（如某时间段指标/日志）」，不要编造指标或结论。\n")
	b.WriteString("5) 输出简洁 Markdown，不复述本提示词，不输出全局巡检报告。\n")
	return b.String()
}

func orDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "-"
	}
	return s
}

func orDefault(s, d string) string {
	if strings.TrimSpace(s) == "" {
		return d
	}
	return s
}

func pctStr(p *int) string {
	if p == nil {
		return "无数据"
	}
	return fmt.Sprintf("%d%%", *p)
}
