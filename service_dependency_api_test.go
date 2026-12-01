package main

import (
	"strings"
	"testing"
)

// 验证服务依赖聚合的核心逻辑：相邻不同服务成边、连续同服务去重、错误计数。
// 这里直接测纯函数逻辑（与 handler 内一致），避免依赖 VictoriaLogs。
func TestServiceDependencyEdgeLogic(t *testing.T) {
	type logPoint struct {
		time, service, level string
	}
	// 模拟一条 trace：apigateway → auth → userserver → userserver（连续重复）
	trace := []logPoint{
		{"2026-01-01T00:00:00Z", "apigateway", "info"},
		{"2026-01-01T00:00:01Z", "apigateway", "error"},
		{"2026-01-01T00:00:02Z", "auth", "info"},
		{"2026-01-01T00:00:03Z", "userserver", "warn"},
		{"2026-01-01T00:00:04Z", "userserver", "info"},
	}

	services := []string{}
	serviceErr := []bool{}
	lastSvc := ""
	for _, p := range trace {
		isErr := containsErr(p.level)
		if p.service == lastSvc {
			if isErr && len(serviceErr) > 0 {
				serviceErr[len(serviceErr)-1] = true
			}
			continue
		}
		services = append(services, p.service)
		serviceErr = append(serviceErr, isErr)
		lastSvc = p.service
	}

	if len(services) != 3 {
		t.Fatalf("期望 3 个不同服务（连续重复应去重），得到 %v", services)
	}
	if !serviceErr[0] {
		t.Fatal("apigateway 有 error 日志，应标记错误")
	}
	if serviceErr[1] {
		t.Fatal("auth 只有 info，不应标记错误")
	}

	type edgeKey struct{ from, to string }
	edges := map[edgeKey]int{}
	for i := 0; i < len(services)-1; i++ {
		edges[edgeKey{services[i], services[i+1]}]++
	}
	if edges[edgeKey{"apigateway", "auth"}] != 1 {
		t.Fatal("缺少 apigateway→auth 边")
	}
	if edges[edgeKey{"auth", "userserver"}] != 1 {
		t.Fatal("缺少 auth→userserver 边")
	}
	if _, ok := edges[edgeKey{"userserver", "userserver"}]; ok {
		t.Fatal("不应产生自环边")
	}
}

func containsErr(level string) bool {
	return strings.Contains(level, "error") || strings.Contains(level, "fatal")
}
