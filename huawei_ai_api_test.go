package main

import (
	"strings"
	"testing"
)

func TestBuildHuaweiRootCausePrompt(t *testing.T) {
	cpu, mem := 95, 88
	resources := []hwAIResource{
		{Name: "elb-order", Level: "elb", Status: "crit", Parent: "", Sub: "公网入网环比 +120%", InChange: 120, AllFaults: []string{"后端主机 CPU 95%"}},
		{Name: "elb-pay", Level: "elb", Status: "crit", Parent: "", Sub: "公网入网环比 +98%", InChange: 98, AllFaults: []string{"后端主机 CPU 95%"}},
		{Name: "ecs-quote-01", Level: "host", Status: "crit", Parent: "elb-order", CPU: &cpu, Mem: &mem, Faults: []string{"CPU 95%", "内存 88%"}},
		{Name: "ecs-quote-02", Level: "host", Status: "crit", Parent: "elb-pay", CPU: &cpu, Faults: []string{"CPU 95%"}},
		{Name: "elb-healthy", Level: "elb", Status: "ok", Parent: "", Sub: "流量正常"},
	}
	probes := []hwAIProbeResult{
		{Name: "下单 API", Host: "10.0.1.5:8080", Status: "crit", Detail: "connection refused"},
		{Name: "查询 API", Host: "quote.example.com", Status: "ok"},
	}

	prompt := buildHuaweiRootCausePrompt("all", resources, probes)

	checks := []string{
		"多资源关联根因分析",
		"ELB → 监听器 → 后端服务器组 → 后端主机",
		"单点上游故障扩散",
		"elb-order",
		"ecs-quote-01",
		"CPU 95%",
		"下单 API",
		"connection refused",
		"根因 Top 3",
		"多个同时告警是同一个根因扩散",
		"数据不足",
	}
	for _, c := range checks {
		if !strings.Contains(prompt, c) {
			t.Errorf("prompt 缺少关键内容 %q", c)
		}
	}
	if !strings.Contains(prompt, "严重 crit 4") {
		t.Errorf("crit 计数错误，prompt 片段: %s", prompt[:400])
	}
	// 严重资源应排在正常资源之前
	idxCrit := strings.Index(prompt, "elb-order")
	idxOK := strings.Index(prompt, "elb-healthy")
	if idxCrit < 0 || idxOK < 0 || idxCrit > idxOK {
		t.Errorf("异常资源未优先排列: crit=%d ok=%d", idxCrit, idxOK)
	}
}

func TestBuildHuaweiRootCausePromptEmpty(t *testing.T) {
	prompt := buildHuaweiRootCausePrompt("all", nil, nil)
	if !strings.Contains(prompt, "无资源快照") || !strings.Contains(prompt, "无拨测数据") {
		t.Errorf("空数据提示缺失: %s", prompt)
	}
}
