package main

import (
	"bufio"
	"encoding/json"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
)

// =============================================================================
// 服务依赖图：从日志 traceId 聚合出业务间上下游调用关系
//
// 数据源与链路分析一致（VictoriaLogs 的 Java 应用日志），不依赖独立 APM。
// 原理：同一 traceId 的日志按时间排序，service 字段的变化序列就是一次请求的
// 服务调用路径；相邻两个不同服务构成一条有向边 A→B。聚合 N 条 trace 后得到
// {nodes, edges}，边的 count 表示观测到的调用次数。
//
// 注意：这是时序推断（A 的日志出现在 B 之前），不是 span parentId 那种显式父子，
// 但足以回答「apigateway 告警是自己坏了还是 auth 挂了被带崩」这类排障问题。
// =============================================================================

type ServiceDepNode struct {
	Name       string `json:"name"`
	CallCount  int    `json:"call_count"`  // 作为调用方出现的次数
	CalledCount int   `json:"called_count"` // 作为被调方出现的次数
	Errors     int    `json:"errors"`      // 该服务出现 error/fatal 日志的 trace 数
}

type ServiceDepEdge struct {
	From  string `json:"from"`
	To    string `json:"to"`
	Count int    `json:"count"` // 观测到的调用次数
	Errors int   `json:"errors"` // 这条边相关的 error 日志次数
}

// handleServiceDependencies 聚合服务调用依赖。
// 参数：start / end / limit（日志条数，默认 5000）/ min_count（边最小次数，默认 1）/ field
func (a *AdminAPI) handleServiceDependencies(w http.ResponseWriter, r *http.Request) {
	if a.victoriaLogsURL() == "" {
		writeJSON(w, map[string]any{
			"nodes": []ServiceDepNode{}, "edges": []ServiceDepEdge{},
			"configured": false, "traces": 0,
		})
		return
	}

	field := strings.TrimSpace(r.URL.Query().Get("field"))
	if field == "" {
		field = "auto"
	}
	limit := 5000
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 && n <= 20000 {
			limit = n
		}
	}
	minCount := 1
	if v := r.URL.Query().Get("min_count"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 {
			minCount = n
		}
	}

	params := url.Values{}
	params.Set("query", "*")
	if s := r.URL.Query().Get("start"); s != "" {
		params.Set("start", s)
	} else {
		params.Set("start", "1h")
	}
	if e := r.URL.Query().Get("end"); e != "" {
		params.Set("end", e)
	}
	params.Set("limit", strconv.Itoa(limit))
	params.Set("sort_direction", "asc")
	body, ok := a.vlGet(w, "/select/logsql/query", params)
	if !ok {
		return
	}

	// 1) 按 traceId 分组，收集每条 trace 内按时间排序的 (service, level)。
	type logPoint struct {
		time    string
		service string
		level   string
	}
	traces := map[string][]logPoint{}
	sc := bufio.NewScanner(strings.NewReader(string(body)))
	sc.Buffer(make([]byte, 64*1024), 8*1024*1024)
	for sc.Scan() {
		var item map[string]any
		if err := json.Unmarshal(sc.Bytes(), &item); err != nil {
			continue
		}
		tid := extractLinkID(item, field)
		if tid == "" {
			continue
		}
		svc := firstNonEmpty(jsonFieldString(item, "service"), jsonFieldString(item, "app"), jsonFieldString(item, "application"))
		if svc == "" {
			continue // 没有 service 字段无法推断依赖
		}
		level := strings.ToLower(firstNonEmpty(jsonFieldString(item, "level"), jsonFieldString(item, "severity")))
		traces[tid] = append(traces[tid], logPoint{
			time: jsonFieldString(item, "_time"), service: svc, level: level,
		})
	}

	// 2) 每条 trace 按时间排序，相邻不同 service 构成一条边。
	type edgeKey struct{ from, to string }
	edgeCount := map[edgeKey]int{}
	edgeErrors := map[edgeKey]int{}
	nodeCall := map[string]int{}
	nodeCalled := map[string]int{}
	nodeErrors := map[string]int{}

	for _, points := range traces {
		sort.SliceStable(points, func(i, j int) bool { return points[i].time < points[j].time })
		// 每条 trace 内同一服务连续出现只算一次，避免日志刷屏放大计数。
		services := make([]string, 0, len(points))
		serviceErr := make([]bool, 0, len(points))
		lastSvc := ""
		for _, p := range points {
			isErr := strings.Contains(p.level, "error") || strings.Contains(p.level, "fatal")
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
		for i := range services {
			if serviceErr[i] {
				nodeErrors[services[i]]++
			}
		}
		if len(services) == 1 {
			nodeCall[services[0]]++
			continue
		}
		for i := 0; i < len(services)-1; i++ {
			from, to := services[i], services[i+1]
			if from == to {
				continue
			}
			k := edgeKey{from, to}
			edgeCount[k]++
			if serviceErr[i] || serviceErr[i+1] {
				edgeErrors[k]++
			}
			nodeCall[from]++
			nodeCalled[to]++
		}
	}

	// 3) 输出：边按 min_count 过滤并按次数降序，节点由边覆盖。
	edges := make([]ServiceDepEdge, 0, len(edgeCount))
	for k, cnt := range edgeCount {
		if cnt < minCount {
			continue
		}
		edges = append(edges, ServiceDepEdge{From: k.from, To: k.to, Count: cnt, Errors: edgeErrors[k]})
	}
	sort.Slice(edges, func(i, j int) bool {
		if edges[i].Count != edges[j].Count {
			return edges[i].Count > edges[j].Count
		}
		return edges[i].From < edges[j].From
	})

	nodes := make([]ServiceDepNode, 0, len(nodeCall)+len(nodeCalled))
	seen := map[string]bool{}
	for name := range nodeCall {
		if seen[name] {
			continue
		}
		seen[name] = true
		nodes = append(nodes, ServiceDepNode{Name: name, CallCount: nodeCall[name], CalledCount: nodeCalled[name], Errors: nodeErrors[name]})
	}
	for name := range nodeCalled {
		if seen[name] {
			continue
		}
		seen[name] = true
		nodes = append(nodes, ServiceDepNode{Name: name, CallCount: nodeCall[name], CalledCount: nodeCalled[name], Errors: nodeErrors[name]})
	}
	sort.Slice(nodes, func(i, j int) bool { return nodes[i].Name < nodes[j].Name })

	writeJSON(w, map[string]any{
		"nodes": nodes, "edges": edges, "traces": len(traces),
		"configured": true, "field": field, "window": r.URL.Query().Get("start"),
	})
}

func (a *AdminAPI) registerServiceDependencyHandlers(mux *http.ServeMux) {
	mux.HandleFunc("/api/promai/trace/service-deps", a.logRequest(a.authMiddleware(a.handleServiceDependencies)))
}
