package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"PromAI/pkg/database"
)

// 业务 API 主动拨测：配置按后端服务器组（pool）持久化到 SQLite，后台 ticker 定时探测并写回结果。
// 探测目标分两类：domain=公网域名（默认 https），internal=内网单台后端机器（默认 http）。
// 安全边界：target 由管理员通过带 JWT 的接口配置，属可信输入；但仍做 scheme 校验、
// link-local 黑名单、超时上限与响应体截断，避免被误用为任意内网探测代理。

const (
	probeTargetDomain   = "domain"   // 公网域名（静态 URL）
	probeTargetInternal = "internal" // 内网单机（静态 URL）
	probeTargetEcsTag   = "ecs_tag"  // ECS 标签动态发现：每轮按标签匹配全部 ACTIVE 主机
	probeTargetASGroup  = "as_group" // AS 伸缩组动态发现：每轮查组内当前实例

	probeIntervalDefault = 60               // 默认定时拨测周期（秒），0 表示关闭主动拨测
	probeIntervalSetting = "probe_interval_sec" // app_settings 中的周期配置键
	probeEngineTick      = 5 * time.Second  // 引擎检查周期的间隔（配置变化在此粒度内生效）
	probeMaxTimeout = 30 * time.Second // 单次探测超时上限
	probeMinTimeout = 200 * time.Millisecond
	probeMaxBody    = 64 * 1024 // 只读响应头部分，不落库 body
	probeMaxConcur  = 8         // 并发探测上限
	probeKeepLatest = 20        // 每个配置项保留最近 N 次结果（用于成功率）
)

// getProbeIntervalSec 读取主动拨测周期（秒）。
// 0 表示关闭主动拨测（仅保留手动"立即拨测"）；未配置或非法值回退到默认值。
func getProbeIntervalSec() int {
	if database.DB == nil {
		return probeIntervalDefault
	}
	var row database.AppSetting
	if err := database.DB.Where("key = ?", probeIntervalSetting).First(&row).Error; err != nil {
		return probeIntervalDefault
	}
	var sec int
	if _, err := fmt.Sscanf(strings.TrimSpace(row.Value), "%d", &sec); err != nil || sec < 0 || sec > 86400 {
		return probeIntervalDefault
	}
	return sec
}

type probeConfigItem struct {
	Name    string `json:"name"`
	Method  string `json:"method"`
	RelPath string `json:"rel_path"`
	Expect  int    `json:"expect"`
	Timeout int    `json:"timeout"`
	Enabled bool   `json:"enabled"`
}

type probeConfigGroup struct {
	PoolKey       string            `json:"pool_key"`
	PoolName      string            `json:"pool_name"`
	ListenerKey   string            `json:"listener_key,omitempty"`  // 存量兼容字段，前端不再使用
	ListenerName  string            `json:"listener_name,omitempty"` // 存量兼容字段，前端不再使用
	Project       string            `json:"project"`
	ELB           string            `json:"elb"`
	TargetType    string            `json:"target_type"`
	Target        string            `json:"target"`
	UriPrefix     string            `json:"uri_prefix"`
	CloudConfigID uint              `json:"cloud_config_id"`
	TagKey        string            `json:"tag_key"`
	TagValue      string            `json:"tag_value"`
	ASGroupID     string            `json:"as_group_id"`
	ASGroupName   string            `json:"as_group_name"`
	TargetPort    int               `json:"target_port"`
	Configs       []probeConfigItem `json:"configs"`
}

type probeResultDTO struct {
	Key         string `json:"key"`
	ConfigID    uint   `json:"config_id"`
	PoolKey     string `json:"pool_key"`
	ListenerKey string `json:"listener_key,omitempty"`
	TargetType  string `json:"target_type"`
	Name        string `json:"name"`
	Method      string `json:"method"`
	Path        string `json:"path"`
	Status      string `json:"status"`
	Code        int    `json:"code"`
	Latency     int64  `json:"latency"`
	Rate        int    `json:"rate"`
	CheckedAt   string `json:"checked_at"`
	Target      string `json:"target"`
	TargetHost  string `json:"target_host"` // 动态目标本轮实际探测的机器
}

func normalizeProbeTargetType(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case probeTargetInternal:
		return probeTargetInternal
	case probeTargetEcsTag:
		return probeTargetEcsTag
	case probeTargetASGroup:
		return probeTargetASGroup
	default:
		return probeTargetDomain
	}
}

func isDynamicProbeTarget(t string) bool {
	t = normalizeProbeTargetType(t)
	return t == probeTargetEcsTag || t == probeTargetASGroup
}

// ---------- 配置 CRUD ----------

func (a *AdminAPI) handleProbeConfigs(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		var all []database.ApiProbeConfig
		if err := database.DB.Order("pool_key, listener_key, sort, id").Find(&all).Error; err != nil {
			writeError(w, 500, "读取拨测配置失败: "+err.Error())
			return
		}
		groups := map[string]*probeConfigGroup{}
		order := []string{}
		for _, c := range all {
			key := strings.TrimSpace(c.PoolKey)
			if key == "" {
				key = c.ListenerKey // 存量配置兼容读取
			}
			if key == "" {
				continue
			}
			g, ok := groups[key]
			if !ok {
				poolName := c.PoolName
				if poolName == "" {
					poolName = c.ListenerName
				}
				g = &probeConfigGroup{
					PoolKey: key, PoolName: poolName,
					Project: c.Project, ELB: c.ELB,
					TargetType: normalizeProbeTargetType(c.TargetType),
					Target:     c.Target, UriPrefix: c.UriPrefix,
					CloudConfigID: c.CloudConfigID,
					TagKey:        c.TagKey, TagValue: c.TagValue,
					ASGroupID: c.ASGroupID, ASGroupName: c.ASGroupName, TargetPort: c.TargetPort,
					Configs: []probeConfigItem{},
				}
				groups[key] = g
				order = append(order, key)
			}
			g.Configs = append(g.Configs, probeConfigItem{
				Name: c.Name, Method: c.Method, RelPath: c.RelPath,
				Expect: c.ExpectCode, Timeout: c.TimeoutMs, Enabled: c.Enabled,
			})
		}
		items := make([]*probeConfigGroup, 0, len(order))
		for _, k := range order {
			items = append(items, groups[k])
		}
		writeJSON(w, map[string]any{"items": items})

	case http.MethodPost:
		var g probeConfigGroup
		if err := json.NewDecoder(r.Body).Decode(&g); err != nil {
			writeError(w, 400, "请求解析失败: "+err.Error())
			return
		}
		g.PoolKey = strings.TrimSpace(g.PoolKey)
		if g.PoolKey == "" {
			g.PoolKey = strings.TrimSpace(g.ListenerKey) // 兼容旧客户端
		}
		if g.PoolKey == "" {
			writeError(w, 400, "pool_key 不能为空")
			return
		}
		g.PoolName = strings.TrimSpace(g.PoolName)
		if g.PoolName == "" {
			g.PoolName = g.ListenerName
		}
		g.TargetType = normalizeProbeTargetType(g.TargetType)
		g.Target = strings.TrimSpace(g.Target)
		g.UriPrefix = strings.TrimSpace(g.UriPrefix)
		g.TagKey = strings.TrimSpace(g.TagKey)
		g.TagValue = strings.TrimSpace(g.TagValue)
		g.ASGroupID = strings.TrimSpace(g.ASGroupID)
		g.ASGroupName = strings.TrimSpace(g.ASGroupName)
		// 动态目标不保存静态 URL；每轮探测前由标签/伸缩组实时解析出主机列表。
		if isDynamicProbeTarget(g.TargetType) {
			g.Target = ""
			if g.TargetPort < 1 || g.TargetPort > 65535 {
				g.TargetPort = 80
			}
			switch g.TargetType {
			case probeTargetEcsTag:
				if g.TagKey == "" || g.TagValue == "" {
					writeError(w, 400, "ECS 标签动态发现需要填写标签键和标签值")
					return
				}
			case probeTargetASGroup:
				if g.ASGroupID == "" {
					writeError(w, 400, "AS 伸缩组动态发现需要选择伸缩组")
					return
				}
			}
		} else if g.Target != "" {
			if _, err := buildProbeURLTyped(g.Target, g.UriPrefix, "/", g.TargetType); err != nil {
				writeError(w, 400, "探测地址无效: "+err.Error())
				return
			}
		}
		// 覆盖式保存：同一后端组先删旧配置与其结果，再插入新配置。
		tx := database.DB.Begin()
		var oldIDs []uint
		tx.Model(&database.ApiProbeConfig{}).
			Where("pool_key = ? OR (pool_key = '' AND listener_key = ?)", g.PoolKey, g.PoolKey).Pluck("id", &oldIDs)
		if len(oldIDs) > 0 {
			tx.Where("config_id IN ?", oldIDs).Delete(&database.ApiProbeResult{})
			tx.Where("id IN ?", oldIDs).Delete(&database.ApiProbeConfig{})
		}
		valid := 0
		for i, c := range g.Configs {
			c.Name = strings.TrimSpace(c.Name)
			c.RelPath = strings.TrimSpace(c.RelPath)
			if c.Name == "" || !c.Enabled {
				continue
			}
			if c.Method == "" {
				c.Method = "GET"
			}
			if c.Expect <= 0 {
				c.Expect = 200
			}
			if c.Timeout <= 0 {
				c.Timeout = 5000
			}
			row := database.ApiProbeConfig{
				PoolKey: g.PoolKey, PoolName: g.PoolName,
				ListenerKey: g.PoolKey, ListenerName: g.PoolName, // 存量兼容别名
				Project: g.Project, ELB: g.ELB,
				TargetType: g.TargetType, Target: g.Target, UriPrefix: g.UriPrefix,
				CloudConfigID: g.CloudConfigID,
				TagKey:        g.TagKey, TagValue: g.TagValue,
				ASGroupID: g.ASGroupID, ASGroupName: g.ASGroupName, TargetPort: g.TargetPort,
				Name: c.Name, Method: strings.ToUpper(c.Method), RelPath: c.RelPath,
				ExpectCode: c.Expect, TimeoutMs: c.Timeout, Enabled: c.Enabled, Sort: i,
			}
			if err := tx.Create(&row).Error; err != nil {
				tx.Rollback()
				writeError(w, 500, "保存配置失败: "+err.Error())
				return
			}
			valid++
		}
		if err := tx.Commit().Error; err != nil {
			writeError(w, 500, "提交配置失败: "+err.Error())
			return
		}
		auditLog("probe_config_save", fmt.Sprintf("pool=%s items=%d", g.PoolKey, valid))
		writeJSON(w, map[string]any{"ok": true, "saved": valid})

	case http.MethodDelete:
		key := strings.TrimSpace(r.URL.Query().Get("key"))
		if key == "" {
			writeError(w, 400, "缺少 key 参数")
			return
		}
		var ids []uint
		database.DB.Model(&database.ApiProbeConfig{}).
			Where("pool_key = ? OR listener_key = ?", key, key).Pluck("id", &ids)
		tx := database.DB.Begin()
		if len(ids) > 0 {
			tx.Where("config_id IN ?", ids).Delete(&database.ApiProbeResult{})
			tx.Where("id IN ?", ids).Delete(&database.ApiProbeConfig{})
		}
		tx.Commit()
		auditLog("probe_config_delete", "pool="+key)
		writeJSON(w, map[string]any{"ok": true})

	default:
		writeError(w, 405, "method not allowed")
	}
}

// ---------- 结果查询 ----------

func loadProbeResults() ([]probeResultDTO, string) {
	var cfgs []database.ApiProbeConfig
	database.DB.Where("enabled = ?", true).Order("id").Find(&cfgs)
	if len(cfgs) == 0 {
		return []probeResultDTO{}, ""
	}
	cfgByID := map[uint]database.ApiProbeConfig{}
	for _, c := range cfgs {
		cfgByID[c.ID] = c
	}
	var results []database.ApiProbeResult
	database.DB.Order("config_id, id desc").Find(&results)

	// 按 (config_id, target_host) 分组：动态目标一台机器一条结果，各自算成功率。
	type resultKey struct {
		configID uint
		host     string
	}
	perTarget := map[resultKey][]database.ApiProbeResult{}
	for _, r := range results {
		if _, ok := cfgByID[r.ConfigID]; !ok {
			continue
		}
		k := resultKey{configID: r.ConfigID, host: r.TargetHost}
		if len(perTarget[k]) < probeKeepLatest {
			perTarget[k] = append(perTarget[k], r)
		}
	}
	out := make([]probeResultDTO, 0, len(perTarget))
	checked := ""
	for _, c := range cfgs {
		// 动态目标：把该 config 下当前所有目标主机都列出来；静态目标只有一个空 host 分组。
		hosts := map[string]bool{}
		for k := range perTarget {
			if k.configID == c.ID {
				hosts[k.host] = true
			}
		}
		for host := range hosts {
			window := perTarget[resultKey{configID: c.ID, host: host}]
			if len(window) == 0 {
				continue
			}
			latest := window[0]
			okCount := 0
			for _, w := range window {
				if w.Status == "ok" {
					okCount++
				}
			}
			rate := okCount * 100 / len(window)
			ts := latest.CheckedAt.Format("15:04:05")
			if checked == "" || ts > checked {
				checked = ts
			}
			poolKey := c.PoolKey
			if poolKey == "" {
				poolKey = c.ListenerKey
			}
			poolName := c.PoolName
			if poolName == "" {
				poolName = c.ListenerName
			}
			base := strings.TrimRight(c.Target, "/")
			if host != "" {
				base = host
			}
			out = append(out, probeResultDTO{
				Key: strconv.FormatUint(uint64(c.ID), 10) + ":" + host, ConfigID: c.ID,
				PoolKey: poolKey, ListenerKey: c.ListenerKey,
				TargetType: normalizeProbeTargetType(c.TargetType),
				Name:       c.Name, Method: c.Method,
				Path:   base + c.UriPrefix + c.RelPath,
				Status: latest.Status, Code: latest.Code, Latency: latest.LatencyMs,
				Rate: rate, CheckedAt: ts, Target: poolName, TargetHost: host,
			})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		rank := map[string]int{"fail": 0, "timeout": 1, "ok": 2}
		if rank[out[i].Status] != rank[out[j].Status] {
			return rank[out[i].Status] < rank[out[j].Status]
		}
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].TargetHost < out[j].TargetHost
	})
	return out, checked
}

func (a *AdminAPI) handleProbeResults(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, 405, "method not allowed")
		return
	}
	items, checkedAt := loadProbeResults()
	writeJSON(w, map[string]any{"items": items, "checked_at": checkedAt, "total": len(items)})
}

func (a *AdminAPI) handleProbeRun(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, 405, "method not allowed")
		return
	}
	// 可选 body：{"keys": ["biz:xxx", "pool:xxx"]}。
	// keys 为空/缺省时拨测全部任务；否则只拨测选中的任务（支持单个/多个/全部）。
	var req struct {
		Keys []string `json:"keys"`
	}
	if r.Body != nil {
		_ = json.NewDecoder(io.LimitReader(r.Body, 64*1024)).Decode(&req)
	}
	selected := map[string]bool{}
	for _, k := range req.Keys {
		if k = strings.TrimSpace(k); k != "" {
			selected[k] = true
		}
	}
	n, err := runAllProbes(r.Context(), selected)
	if err != nil {
		writeError(w, 500, "拨测执行失败: "+err.Error())
		return
	}
	items, checkedAt := loadProbeResults()
	auditLog("probe_run", fmt.Sprintf("checked=%d selected=%d", n, len(selected)))
	writeJSON(w, map[string]any{"ok": true, "checked": n, "items": items, "checked_at": checkedAt})
}

// handleProbeSettings 读写主动拨测周期（秒）。0 表示关闭主动拨测，仅保留手动立即拨测。
func (a *AdminAPI) handleProbeSettings(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, map[string]any{"interval_sec": getProbeIntervalSec()})
	case http.MethodPost, http.MethodPut:
		var req struct {
			IntervalSec *int `json:"interval_sec"`
		}
		if r.Body == nil || json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req) != nil || req.IntervalSec == nil {
			writeError(w, 400, "缺少 interval_sec")
			return
		}
		sec := *req.IntervalSec
		if sec < 0 || sec > 86400 {
			writeError(w, 400, "interval_sec 必须在 0~86400 之间（0=关闭主动拨测）")
			return
		}
		val := strconv.Itoa(sec)
		if database.DB == nil {
			writeError(w, 500, "数据库未初始化")
			return
		}
		var existing database.AppSetting
		if err := database.DB.Where("key = ?", probeIntervalSetting).First(&existing).Error; err == nil {
			database.DB.Model(&existing).Update("value", val)
		} else {
			database.DB.Create(&database.AppSetting{Key: probeIntervalSetting, Value: val, UpdatedAt: time.Now()})
		}
		auditLog("probe_interval_set", val)
		writeJSON(w, map[string]any{"ok": true, "interval_sec": sec})
	default:
		writeError(w, 405, "method not allowed")
	}
}

// ---------- 拨测引擎 ----------

// buildProbeURL 兼容旧调用：默认按公网域名处理（无 scheme 时补 https）。
func buildProbeURL(target, prefix, rel string) (string, error) {
	return buildProbeURLTyped(target, prefix, rel, probeTargetDomain)
}

// buildProbeURLTyped 拼接并校验探测 URL。
// domain：公网域名探测，无 scheme 默认 https，不允许直接写裸 IP；
// internal：内网单机探测，无 scheme 默认 http，允许后端成员的私网 IP:端口。
// 两类都拒绝非 http(s) scheme 与 link-local 地址（云元数据端点）。
func buildProbeURLTyped(target, prefix, rel, targetType string) (string, error) {
	base := strings.TrimSpace(target)
	if base == "" {
		return "", fmt.Errorf("target 不能为空")
	}
	if !strings.Contains(base, "://") {
		scheme := "https://"
		if normalizeProbeTargetType(targetType) == probeTargetInternal {
			scheme = "http://"
		}
		base = scheme + base
	}
	u, err := url.Parse(base)
	if err != nil {
		return "", fmt.Errorf("target 解析失败: %w", err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", fmt.Errorf("仅允许 http/https，当前为 %q", scheme)
	}
	host := u.Hostname()
	if host == "" {
		return "", fmt.Errorf("target 缺少主机名")
	}
	if ip := net.ParseIP(host); ip != nil {
		if ip.IsLinkLocalUnicast() {
			return "", fmt.Errorf("拒绝 link-local 地址（可能是云元数据端点）")
		}
		if normalizeProbeTargetType(targetType) == probeTargetDomain {
			return "", fmt.Errorf("域名探测请填写公网域名，不要直接填 IP；内网单机请切换目标类型")
		}
	}
	full := strings.TrimRight(base, "/") + "/" + strings.TrimLeft(prefix, "/")
	if rel != "" && rel != "/" {
		full = strings.TrimRight(full, "/") + "/" + strings.TrimLeft(rel, "/")
	}
	fullURL, err := url.Parse(full)
	if err != nil || fullURL.Host == "" {
		return "", fmt.Errorf("拼接后的 URL 无效: %s", full)
	}
	return full, nil
}

func probeTimeout(ms int) time.Duration {
	if ms <= 0 {
		return 5 * time.Second
	}
	d := time.Duration(ms) * time.Millisecond
	if d < probeMinTimeout {
		d = probeMinTimeout
	}
	if d > probeMaxTimeout {
		d = probeMaxTimeout
	}
	return d
}

func doProbe(ctx context.Context, c database.ApiProbeConfig, targetURL, targetHost string) database.ApiProbeResult {
	result := database.ApiProbeResult{
		ConfigID: c.ID, PoolKey: c.PoolKey, ListenerKey: c.ListenerKey,
		TargetType: normalizeProbeTargetType(c.TargetType),
		Name:       c.Name, Method: c.Method, Path: c.RelPath, CheckedAt: time.Now(),
		TargetHost: targetHost,
	}
	if targetURL == "" {
		targetURL = c.Target
	}
	fullURL, err := buildProbeURLTyped(targetURL, c.UriPrefix, c.RelPath, c.TargetType)
	if err != nil {
		result.Status, result.ErrorMsg = "fail", err.Error()
		return result
	}
	method := strings.ToUpper(c.Method)
	if method == "" {
		method = "GET"
	}
	req, err := http.NewRequestWithContext(ctx, method, fullURL, nil)
	if err != nil {
		result.Status, result.ErrorMsg = "fail", err.Error()
		return result
	}
	client := &http.Client{
		Timeout: probeTimeout(c.TimeoutMs),
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 3 {
				return fmt.Errorf("重定向次数过多")
			}
			return nil
		},
	}
	start := time.Now()
	resp, err := client.Do(req)
	result.LatencyMs = time.Since(start).Milliseconds()
	if err != nil {
		if ne, ok := err.(net.Error); ok && ne.Timeout() {
			result.Status = "timeout"
		} else if strings.Contains(strings.ToLower(err.Error()), "context deadline exceeded") {
			result.Status = "timeout"
		} else {
			result.Status = "fail"
		}
		result.ErrorMsg = err.Error()
		if len(result.ErrorMsg) > 280 {
			result.ErrorMsg = result.ErrorMsg[:280]
		}
		return result
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, io.LimitReader(resp.Body, probeMaxBody))
	result.Code = resp.StatusCode
	result.Status = "fail"
	if resp.StatusCode == c.ExpectCode || (c.ExpectCode == 0 && resp.StatusCode >= 200 && resp.StatusCode < 300) {
		result.Status = "ok"
	}
	if result.Status == "fail" {
		result.ErrorMsg = fmt.Sprintf("期望 %d，实际 %d", c.ExpectCode, resp.StatusCode)
	}
	return result
}

// probeTargetHost 动态解析出的一台目标机器：URL 用于探测，Host 用于结果归因。
type probeTargetHost struct {
	URL  string
	Host string
}

// resolveProbeCloudConfig 取该探测配置绑定的华为云配置；未绑定时回退到第一个启用的配置。
func resolveProbeCloudConfig(cfgID uint) (database.HuaweiCloudConfig, error) {
	var c database.HuaweiCloudConfig
	if cfgID > 0 {
		if err := database.DB.First(&c, cfgID).Error; err != nil {
			return c, fmt.Errorf("探测绑定的华为云配置 %d 不存在: %w", cfgID, err)
		}
		return c, nil
	}
	if err := database.DB.Where("enabled = ?", true).Order("id").First(&c).Error; err != nil {
		return c, fmt.Errorf("未找到启用的华为云配置: %w", err)
	}
	return c, nil
}

// listProbeServers 分页拉取当前配置下全部 ECS（跨全部已授权企业项目，0 台时回退默认项目）。
func listProbeServers(ctx context.Context, client *hwClient, pid string) ([]hwServer, error) {
	fetch := func(extra string) ([]hwServer, error) {
		out := []hwServer{}
		marker := ""
		for len(out) < 2000 {
			path := fmt.Sprintf("/v1.1/%s/cloudservers/detail?limit=100%s", pid, extra)
			if marker != "" {
				path += "&marker=" + marker
			}
			body, status, err := client.get(ctx, "ecs", path, 12*time.Second)
			if err != nil {
				return nil, err
			}
			if status != 200 {
				return nil, fmt.Errorf("ECS 列表返回 %d: %s", status, truncateHW(string(body), 160))
			}
			var page struct {
				Servers []hwServer `json:"servers"`
			}
			if err := json.Unmarshal(body, &page); err != nil {
				return nil, err
			}
			out = append(out, page.Servers...)
			if len(page.Servers) < 100 {
				break
			}
			marker = page.Servers[len(page.Servers)-1].ID
			if marker == "" {
				break
			}
		}
		return out, nil
	}
	servers, err := fetch("&enterprise_project_id=all_granted_eps")
	if err != nil {
		return nil, err
	}
	if len(servers) == 0 {
		return fetch("")
	}
	return servers, nil
}

// resolveDynamicTargets 每轮探测前重新解析动态目标：
// ecs_tag → 当前所有带指定标签且 ACTIVE 的 ECS 私网 IP；
// as_group → 伸缩组当前 INSERVICE/NORMAL 实例 ID，再到 ECS 列表匹配私网 IP。
// 因此 AS 扩缩容后无需改配置，下一轮自动生效。
func resolveDynamicTargets(ctx context.Context, c database.ApiProbeConfig) ([]probeTargetHost, error) {
	tt := normalizeProbeTargetType(c.TargetType)
	if !isDynamicProbeTarget(tt) {
		return nil, nil
	}
	hwCfg, err := resolveProbeCloudConfig(c.CloudConfigID)
	if err != nil {
		return nil, err
	}
	client := newHWClient(hwCfg)
	pid := hwCfg.ProjectID
	port := c.TargetPort
	if port < 1 || port > 65535 {
		port = 80
	}
	servers, err := listProbeServers(ctx, client, pid)
	if err != nil {
		return nil, err
	}
	serverByID := map[string]hwServer{}
	for _, s := range servers {
		serverByID[s.ID] = s
	}

	wanted := map[string]bool{} // ECS ID 集合；标签模式直接匹配，AS 模式由实例列表填充
	if tt == probeTargetEcsTag {
		for _, s := range servers {
			if !strings.EqualFold(s.Status, "ACTIVE") {
				continue
			}
			for _, t := range s.Tags {
				if t.Key == c.TagKey && t.Value == c.TagValue {
					wanted[s.ID] = true
					break
				}
			}
		}
	} else {
		// AS 伸缩组实例：只读接口，按 INSERVICE + NORMAL 过滤，分页拉全。
		start := 0
		for {
			path := fmt.Sprintf("/autoscaling-api/v1/%s/scaling_group_instance/%s/list?limit=100&start_number=%d&life_cycle_state=INSERVICE&health_status=NORMAL",
				pid, url.PathEscape(c.ASGroupID), start)
			body, status, err := client.get(ctx, "as", path, 12*time.Second)
			if err != nil {
				return nil, err
			}
			if status != 200 {
				return nil, fmt.Errorf("AS 伸缩组实例列表返回 %d: %s", status, truncateHW(string(body), 160))
			}
			var page struct {
				TotalNumber int `json:"total_number"`
				Instances   []struct {
					InstanceID string `json:"instance_id"`
				} `json:"scaling_group_instances"`
			}
			if err := json.Unmarshal(body, &page); err != nil {
				return nil, fmt.Errorf("AS 实例响应解析失败: %w", err)
			}
			for _, ins := range page.Instances {
				if ins.InstanceID != "" {
					wanted[ins.InstanceID] = true
				}
			}
			start += len(page.Instances)
			if len(page.Instances) < 100 || start >= page.TotalNumber {
				break
			}
		}
	}

	// 有序输出，保证结果稳定。
	ids := make([]string, 0, len(wanted))
	for id := range wanted {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := make([]probeTargetHost, 0, len(ids))
	for _, id := range ids {
		s, ok := serverByID[id]
		if !ok || !strings.EqualFold(s.Status, "ACTIVE") {
			continue
		}
		ip := firstHWServerIP(s)
		if ip == "" {
			continue
		}
		host := net.JoinHostPort(ip, strconv.Itoa(port))
		out = append(out, probeTargetHost{URL: "http://" + host, Host: host + " · " + s.Name})
	}
	return out, nil
}

// probeJob 一次实际探测任务：静态目标直接用配置 URL，动态目标每轮解析出的每台机器各一条。
type probeJob struct {
	cfg  database.ApiProbeConfig
	url  string
	host string
}

// runAllProbes 执行一次拨测。selected 非空时只拨测指定任务（按 pool_key/listener_key 匹配），
// 为空时拨测全部启用任务。这样前端"立即拨测"可单选/多选/全选。
func runAllProbes(parent context.Context, selected map[string]bool) (int, error) {
	var cfgs []database.ApiProbeConfig
	if err := database.DB.Where("enabled = ?", true).Find(&cfgs).Error; err != nil {
		return 0, err
	}
	if len(selected) > 0 {
		filtered := cfgs[:0]
		for _, c := range cfgs {
			key := strings.TrimSpace(c.PoolKey)
			if key == "" {
				key = c.ListenerKey
			}
			if selected[key] {
				filtered = append(filtered, c)
			}
		}
		cfgs = filtered
	}
	if len(cfgs) == 0 {
		return 0, nil
	}
	ctx, cancel := context.WithTimeout(parent, 50*time.Second)
	defer cancel()

	// 动态目标先解析成具体主机（每项配置只解析一次），再与静态目标合并为任务列表。
	jobs := make([]probeJob, 0, len(cfgs))
	for _, c := range cfgs {
		if !isDynamicProbeTarget(c.TargetType) {
			jobs = append(jobs, probeJob{cfg: c})
			continue
		}
		targets, err := resolveDynamicTargets(ctx, c)
		if err != nil {
			log.Printf("[Probe] 动态目标解析失败 config=%d type=%s: %v", c.ID, c.TargetType, err)
			// 解析失败也写一条 fail 结果，让前端能看到「规则失效」而不是静默无数据。
			jobs = append(jobs, probeJob{cfg: c, host: "目标解析失败", url: ""})
			continue
		}
		if len(targets) == 0 {
			jobs = append(jobs, probeJob{cfg: c, host: "无匹配主机", url: ""})
			continue
		}
		for _, t := range targets {
			jobs = append(jobs, probeJob{cfg: c, url: t.URL, host: t.Host})
		}
	}
	if len(jobs) == 0 {
		return 0, nil
	}

	sem := make(chan struct{}, probeMaxConcur)
	results := make([]database.ApiProbeResult, len(jobs))
	var wg sync.WaitGroup
	for i := range jobs {
		wg.Add(1)
		sem <- struct{}{}
		go func(idx int, j probeJob) {
			defer wg.Done()
			defer func() { <-sem }()
			results[idx] = doProbe(ctx, j.cfg, j.url, j.host)
		}(i, jobs[i])
	}
	wg.Wait()

	// 串行写库，避免 SQLite 并发锁。保留策略按 (config_id, target_host) 分组，
	// 避免动态目标主机多时互相挤掉历史。
	written := 0
	for _, r := range results {
		if r.Status == "" {
			continue
		}
		if err := database.DB.Create(&r).Error; err != nil {
			log.Printf("[Probe] 写结果失败 config=%d: %v", r.ConfigID, err)
			continue
		}
		written++
		var keepIDs []uint
		database.DB.Model(&database.ApiProbeResult{}).
			Where("config_id = ? AND target_host = ?", r.ConfigID, r.TargetHost).
			Order("id desc").Limit(probeKeepLatest).Pluck("id", &keepIDs)
		if len(keepIDs) == probeKeepLatest {
			database.DB.Where("config_id = ? AND target_host = ? AND id NOT IN ?", r.ConfigID, r.TargetHost, keepIDs).
				Delete(&database.ApiProbeResult{})
		}
	}
	return written, nil
}

// probeTargetCatalog 返回配置弹窗可选的动态目标来源：ECS 标签清单 + AS 伸缩组清单。
func (a *AdminAPI) handleProbeTargets(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, 405, "method not allowed")
		return
	}
	cfgID, _ := strconv.ParseUint(r.URL.Query().Get("config_id"), 10, 64)
	hwCfg, err := resolveProbeCloudConfig(uint(cfgID))
	if err != nil {
		writeError(w, 400, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	client := newHWClient(hwCfg)
	pid := hwCfg.ProjectID

	// ECS 标签：聚合当前主机上的全部标签键/值及命中主机数，供前端选择。
	type probeTagItem struct {
		Key   string `json:"key"`
		Value string `json:"value"`
		Count int    `json:"count"`
	}
	tags := []probeTagItem{}
	tagCount := map[string]int{}
	ecsErr := ""
	if servers, err := listProbeServers(ctx, client, pid); err == nil {
		for _, s := range servers {
			if !strings.EqualFold(s.Status, "ACTIVE") {
				continue
			}
			seen := map[string]bool{}
			for _, t := range s.Tags {
				if t.Key == "" || t.Value == "" {
					continue
				}
				k := t.Key + "\x00" + t.Value
				if !seen[k] {
					seen[k] = true
					tagCount[k]++
				}
			}
		}
		for k, count := range tagCount {
			parts := strings.SplitN(k, "\x00", 2)
			tags = append(tags, probeTagItem{Key: parts[0], Value: parts[1], Count: count})
		}
	} else {
		ecsErr = err.Error()
		log.Printf("[Probe] 读取 ECS 标签目录失败: %v", err)
	}
	sort.Slice(tags, func(i, j int) bool {
		if tags[i].Key != tags[j].Key {
			return tags[i].Key < tags[j].Key
		}
		return tags[i].Value < tags[j].Value
	})

	// AS 伸缩组：只读列举。
	groups := []map[string]any{}
	asErr := ""
	start := 0
	for {
		path := fmt.Sprintf("/autoscaling-api/v1/%s/scaling_group?limit=100&start_number=%d&enterprise_project_id=all_granted_eps", pid, start)
		body, status, err := client.get(ctx, "as", path, 12*time.Second)
		if err != nil || status != 200 {
			if err != nil {
				asErr = err.Error()
			} else {
				asErr = fmt.Sprintf("AS 列表返回 %d: %s", status, truncateHW(string(body), 160))
			}
			break
		}
		var page struct {
			TotalNumber int `json:"total_number"`
			Groups      []struct {
				ID     string `json:"scaling_group_id"`
				Name   string `json:"scaling_group_name"`
				Status string `json:"scaling_group_status"`
				Count  int    `json:"current_instance_number"`
			} `json:"scaling_groups"`
		}
		if json.Unmarshal(body, &page) != nil {
			asErr = "AS 伸缩组响应解析失败"
			break
		}
		for _, g := range page.Groups {
			groups = append(groups, map[string]any{
				"id": g.ID, "name": g.Name, "status": g.Status, "count": g.Count,
			})
		}
		start += len(page.Groups)
		if len(page.Groups) < 100 || start >= page.TotalNumber {
			break
		}
	}
	writeJSON(w, map[string]any{"tags": tags, "groups": groups, "ecs_error": ecsErr, "as_error": asErr})
}

// startProbeEngine 启动后台拨测引擎。
// 周期从 app_settings.probe_interval_sec 动态读取（秒）；0 表示关闭主动拨测，仅保留手动触发。
// 每 probeEngineTick 检查一次是否到期，配置变更无需重启即可生效。
func startProbeEngine() {
	go func() {
		lastRun := time.Now()
		lastLoggedSec := -1
		ticker := time.NewTicker(probeEngineTick)
		defer ticker.Stop()
		run := func() {
			n, err := runAllProbes(context.Background(), nil)
			if err != nil {
				log.Printf("[Probe] 定时拨测失败: %v", err)
				return
			}
			if n > 0 {
				log.Printf("[Probe] 定时拨测完成: %d 项", n)
			}
		}
		// 首次检查：若周期>0 则延迟一个周期后才首跑（避免启动即全量探测）。
		for range ticker.C {
			sec := getProbeIntervalSec()
			if sec != lastLoggedSec {
				if sec == 0 {
					log.Printf("[Probe] 主动拨测已关闭（周期=0），仅支持手动立即拨测")
				} else {
					log.Printf("[Probe] 主动拨测周期=%ds", sec)
				}
				lastLoggedSec = sec
			}
			if sec == 0 {
				lastRun = time.Now() // 关闭期间不累积"欠账"，重新开启后从 0 计时
				continue
			}
			if time.Since(lastRun) >= time.Duration(sec)*time.Second {
				lastRun = time.Now()
				run()
			}
		}
	}()
	sec := getProbeIntervalSec()
	if sec == 0 {
		log.Printf("[Probe] 拨测引擎已启动（主动拨测关闭，周期=0）")
	} else {
		log.Printf("[Probe] 拨测引擎已启动，周期 %ds", sec)
	}
}
