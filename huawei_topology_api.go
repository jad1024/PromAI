package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	hwSync "PromAI/pkg/alerting/sync"
	"PromAI/pkg/database"
)

// 业务透视树：BU(资源标签) → 项目(企业项目EPS) → ELB → 后端组 → 主机(ECS)。
// 数据全部通过华为云 API 实时拉取，带短时缓存避免频繁调用。

const (
	hwTopoCacheTTL = 3 * time.Minute
	hwMaxServers   = 500
	hwMaxLB        = 200
)

type hwTopoNode struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Type   string `json:"type"` // bu / project / elb / pool / host
	Status string `json:"status"`
	Meta   string `json:"meta"`
	CPU    *int   `json:"cpu,omitempty"`
	Mem    *int   `json:"mem,omitempty"`
	// MemberIDs 只在监听器节点上出现：该监听器后端组里的 ECS 实例 ID / 无 ECS 成员的
	// 合成成员 ID。前端据此把「监听器 → 后端主机」一一对应，而不是展示全项目主机。
	MemberIDs []string `json:"member_ids,omitempty"`
	// Members 只在后端组节点上出现：单台后端成员的地址/端口，供「内网单机」拨测目标选择。
	Members  []hwTopoMember `json:"members,omitempty"`
	Children []*hwTopoNode  `json:"children"`
}

type hwTopoMember struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Address string `json:"address"`
	Port    int    `json:"port"`
}

type hwTopoKPI struct {
	BUCount      int `json:"bu_count"`
	ProjectCount int `json:"project_count"`
	ELBCount     int `json:"elb_count"`
	HostCount    int `json:"host_count"`
	Abnormal     int `json:"abnormal"`
}

type hwTopoResponse struct {
	ConfigID  uint          `json:"config_id"`
	UpdatedAt string        `json:"updated_at"`
	FromCache bool          `json:"from_cache"`
	KPI       hwTopoKPI     `json:"kpi"`
	Tree      []*hwTopoNode `json:"tree"`
}

var hwTopoCache = struct {
	sync.Mutex
	byConfig map[uint]*hwTopoResponse
}{byConfig: map[uint]*hwTopoResponse{}}

func hwTopoCacheGet(id uint) *hwTopoResponse {
	hwTopoCache.Lock()
	defer hwTopoCache.Unlock()
	v := hwTopoCache.byConfig[id]
	if v == nil {
		return nil
	}
	t, err := time.Parse(time.RFC3339, v.UpdatedAt)
	if err != nil || time.Since(t) > hwTopoCacheTTL {
		delete(hwTopoCache.byConfig, id)
		return nil
	}
	cp := *v
	return &cp
}

func hwTopoCachePut(id uint, v *hwTopoResponse) {
	hwTopoCache.Lock()
	defer hwTopoCache.Unlock()
	hwTopoCache.byConfig[id] = v
}

func hwTopoCacheClear(id uint) {
	hwTopoCache.Lock()
	if id == 0 {
		hwTopoCache.byConfig = map[uint]*hwTopoResponse{}
	} else {
		delete(hwTopoCache.byConfig, id)
	}
	hwTopoCache.Unlock()
	// 配置变更时指标缓存一并失效，避免换 AK/SK 后仍显示旧指标。
	hwMetricsCacheClear(id)
}

// ---------- 配置 CRUD ----------

func (a *AdminAPI) handleHuaweiConfigs(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		var items []database.HuaweiCloudConfig
		database.DB.Order("id desc").Find(&items)
		out := make([]map[string]any, 0, len(items))
		for _, c := range items {
			out = append(out, map[string]any{
				"id": c.ID, "name": c.Name, "region": c.Region, "project_id": c.ProjectID,
				"access_key": maskHwKey(c.AccessKey), "secret_key": maskHwKey(c.SecretKey),
				"bu_tag_key": c.BuTagKey, "ep_name_tag_key": c.EpNameTagKey,
				"enabled": c.Enabled, "last_test_at": c.LastTestAt,
				"last_test_ok": c.LastTestOK, "last_test_msg": c.LastTestMsg,
			})
		}
		writeJSON(w, map[string]any{"items": out})

	case http.MethodPost:
		var req database.HuaweiCloudConfig
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, 400, "请求解析失败: "+err.Error())
			return
		}
		req.Name = strings.TrimSpace(req.Name)
		req.Region = strings.TrimSpace(req.Region)
		req.ProjectID = strings.TrimSpace(req.ProjectID)
		req.AccessKey = strings.TrimSpace(req.AccessKey)
		req.SecretKey = strings.TrimSpace(req.SecretKey)
		if req.Name == "" || req.Region == "" || req.ProjectID == "" {
			writeError(w, 400, "名称/区域/项目ID 不能为空")
			return
		}
		if req.ID > 0 {
			// 更新：脱敏占位值（****）不覆盖原凭证
			var old database.HuaweiCloudConfig
			if err := database.DB.First(&old, req.ID).Error; err != nil {
				writeError(w, 404, "配置不存在")
				return
			}
			if strings.HasPrefix(req.SecretKey, "****") || strings.Contains(req.SecretKey, maskHwKey(old.SecretKey)) {
				req.SecretKey = old.SecretKey
			}
			if strings.HasPrefix(req.AccessKey, "****") || strings.Contains(req.AccessKey, maskHwKey(old.AccessKey)) {
				req.AccessKey = old.AccessKey
			}
			req.CreatedAt = old.CreatedAt
			// Save 触发 BeforeSave hook， SecretKey 自动加密（已是 enc: 前缀会跳过）
			req.LastTestAt, req.LastTestOK, req.LastTestMsg = old.LastTestAt, old.LastTestOK, old.LastTestMsg
			if err := database.DB.Save(&req).Error; err != nil {
				writeError(w, 500, "更新失败: "+err.Error())
				return
			}
		} else {
			if err := database.DB.Create(&req).Error; err != nil {
				writeError(w, 500, "创建失败: "+err.Error())
				return
			}
		}
		hwTopoCacheClear(req.ID)
		auditLog("huawei_config_save", fmt.Sprintf("id=%d name=%s", req.ID, req.Name))
		writeJSON(w, map[string]any{"ok": true, "id": req.ID})

	default:
		writeError(w, 405, "method not allowed")
	}
}

func (a *AdminAPI) handleHuaweiConfigByID(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete {
		writeError(w, 405, "method not allowed")
		return
	}
	idStr := strings.TrimPrefix(r.URL.Path, "/api/promai/huawei/configs/")
	id, err := strconv.ParseUint(idStr, 10, 64)
	if err != nil {
		writeError(w, 400, "无效 ID")
		return
	}
	if err := database.DB.Delete(&database.HuaweiCloudConfig{}, uint(id)).Error; err != nil {
		writeError(w, 500, "删除失败: "+err.Error())
		return
	}
	hwTopoCacheClear(uint(id))
	writeJSON(w, map[string]any{"ok": true})
}

func maskHwKey(s string) string {
	if s == "" {
		return ""
	}
	if len(s) <= 8 {
		return "****"
	}
	return s[:4] + "****" + s[len(s)-4:]
}

// ---------- 连通性测试 ----------

func (a *AdminAPI) handleHuaweiTest(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, 405, "method not allowed")
		return
	}
	var req struct {
		ID        uint   `json:"id"`
		Region    string `json:"region"`
		ProjectID string `json:"project_id"`
		AccessKey string `json:"access_key"`
		SecretKey string `json:"secret_key"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, 400, "请求解析失败: "+err.Error())
		return
	}
	c := database.HuaweiCloudConfig{}
	if req.ID > 0 {
		if err := database.DB.First(&c, req.ID).Error; err != nil {
			writeError(w, 404, "配置不存在")
			return
		}
	} else {
		c.Region, c.ProjectID, c.AccessKey, c.SecretKey = req.Region, req.ProjectID, req.AccessKey, req.SecretKey
	}
	client := newHWClient(c)
	ctx := context.Background()
	// 一次探测多组 ECS 查询，直接定位「200 但 0 台」的根因：
	//   all = enterprise_project_id=all_granted_eps（跨全部已授权企业项目）
	//   def = 不带该参数（仅默认企业项目）
	// 若 all=0 但 def>0，说明主机在默认企业项目，资源树应回退到 def。
	type ecsProbe struct {
		status int
		count  int
		errMsg string
	}
	probeECS := func(extra string) ecsProbe {
		path := "/v1.1/" + c.ProjectID + "/cloudservers/detail?limit=100" + extra
		body, status, err := client.get(ctx, "ecs", path, 8*time.Second)
		if err != nil {
			return ecsProbe{status: 0, errMsg: err.Error()}
		}
		if status != 200 {
			return ecsProbe{status: status, errMsg: truncateHW(string(body), 200)}
		}
		var er struct {
			Servers []json.RawMessage `json:"servers"`
		}
		_ = json.Unmarshal(body, &er)
		return ecsProbe{status: status, count: len(er.Servers)}
	}
	all := probeECS("&enterprise_project_id=all_granted_eps")
	def := probeECS("")

	if all.errMsg != "" && def.errMsg != "" {
		msg := fmt.Sprintf("ECS 连通性失败: all=%s / default=%s", all.errMsg, def.errMsg)
		if req.ID > 0 {
			database.DB.Model(&database.HuaweiCloudConfig{}).Where("id = ?", req.ID).Updates(map[string]any{"last_test_at": time.Now(), "last_test_ok": false, "last_test_msg": msg})
		}
		writeJSON(w, map[string]any{"ok": false, "message": msg})
		return
	}

	// 顺带探测 ELB：企业项目级 IAM 授权必须带 enterprise_project_id，否则华为云统一返回 403。
	// 403 才说明 AK/SK 确实缺少 ELB ReadOnly 权限，资源树将只有主机层。
	_, elbStatus, elbErr := client.get(ctx, "elb", "/v3/"+c.ProjectID+"/elb/loadbalancers?limit=1&enterprise_project_id=all_granted_eps", 8*time.Second)
	if elbErr != nil {
		elbStatus = 0
	}

	serverCount := all.count
	if serverCount == 0 {
		serverCount = def.count
	}
	ok := serverCount > 0
	msg := fmt.Sprintf("ECS 可见主机：全部企业项目 %d 台 / 默认企业项目 %d 台（Region=%s）", all.count, def.count, c.Region)
	if !ok {
		msg += "；两种查询均为 0：请确认 Region/ProjectID 正确、该 AK 有 ECS ReadOnly 权限，且主机在当前项目下"
	} else if all.count == 0 && def.count > 0 {
		msg += "；主机在默认企业项目（资源树会自动回退到默认项目查询）"
	}
	if elbStatus != 200 {
		msg += fmt.Sprintf("；ELB 列表返回 %d（IAM 权限不足或授权作用范围不匹配，资源树将只有主机层）", elbStatus)
	}
	if req.ID > 0 {
		database.DB.Model(&database.HuaweiCloudConfig{}).Where("id = ?", req.ID).Updates(map[string]any{"last_test_at": time.Now(), "last_test_ok": ok, "last_test_msg": msg})
	}
	writeJSON(w, map[string]any{
		"ok": ok, "message": msg,
		"ecs_status": all.status, "server_count": serverCount,
		"ecs_all_count": all.count, "ecs_default_count": def.count,
		"elb_status": elbStatus,
	})
}

// ---------- 资源树 ----------

func (a *AdminAPI) handleHuaweiTopology(w http.ResponseWriter, r *http.Request) {
	configID, _ := strconv.ParseUint(r.URL.Query().Get("config_id"), 10, 64)
	force := r.URL.Query().Get("refresh") == "1"
	if configID == 0 {
		var first database.HuaweiCloudConfig
		// 用 Limit(1).Find 避免 First() 未命中时打印 record not found 噪音
		res := database.DB.Where("enabled = ?", true).Order("id desc").Limit(1).Find(&first)
		if res.Error == nil && res.RowsAffected > 0 {
			configID = uint64(first.ID)
		}
	}
	if configID == 0 {
		writeJSON(w, map[string]any{"error": "未配置华为云 API，请先在设置页新增配置", "tree": []*hwTopoNode{}, "kpi": hwTopoKPI{}})
		return
	}
	if !force {
		if cached := hwTopoCacheGet(uint(configID)); cached != nil {
			cached.FromCache = true
			writeJSON(w, cached)
			return
		}
	}
	var c database.HuaweiCloudConfig
	if err := database.DB.First(&c, configID).Error; err != nil {
		writeError(w, 404, "配置不存在")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	result, err := buildHuaweiTopology(ctx, c)
	if err != nil {
		writeJSON(w, map[string]any{"error": err.Error(), "tree": []*hwTopoNode{}, "kpi": hwTopoKPI{}})
		return
	}
	hwTopoCachePut(uint(configID), result)
	writeJSON(w, result)
}

type hwClient struct {
	cfg    database.HuaweiCloudConfig
	client *http.Client
}

func newHWClient(c database.HuaweiCloudConfig) *hwClient {
	return &hwClient{cfg: c, client: &http.Client{Timeout: 20 * time.Second}}
}

func (h *hwClient) get(ctx context.Context, service, path string, timeout time.Duration) ([]byte, int, error) {
	region := h.cfg.Region
	if region == "" {
		region = "cn-north-4"
	}
	endpoint := "https://" + service + "." + region + ".myhuaweicloud.com"
	url := endpoint + path
	// 发出带 AK 签名的请求前强制校验目标域名，防止 region 配置注入把请求转发出去。
	if err := hwSync.ValidateHuaweiAPIURL(url); err != nil {
		return nil, 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, 0, err
	}
	if err := hwSync.SignHWSRequest(req, region, h.cfg.ProjectID, h.cfg.AccessKey, h.cfg.SecretKey); err != nil {
		return nil, 0, err
	}
	client := h.client
	if timeout > 0 {
		client = &http.Client{Timeout: timeout}
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	return body, resp.StatusCode, nil
}

// post 供 CES 批量查询监控数据（POST + JSON body）使用。
// payload 用 bytes.Reader 保证签名 body 与实际发送字节一致。
func (h *hwClient) post(ctx context.Context, service, path string, payload any, timeout time.Duration) ([]byte, int, error) {
	region := h.cfg.Region
	if region == "" {
		region = "cn-north-4"
	}
	endpoint := "https://" + service + "." + region + ".myhuaweicloud.com"
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, 0, err
	}
	reqURL := endpoint + path
	if err := hwSync.ValidateHuaweiAPIURL(reqURL); err != nil {
		return nil, 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, reqURL, bytes.NewReader(raw))
	if err != nil {
		return nil, 0, err
	}
	if err := hwSync.SignHWSRequestWithBody(req, region, h.cfg.ProjectID, h.cfg.AccessKey, h.cfg.SecretKey, raw); err != nil {
		return nil, 0, err
	}
	client := h.client
	if timeout > 0 {
		client = &http.Client{Timeout: timeout}
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	return body, resp.StatusCode, nil
}

type hwServer struct {
	ID                string `json:"id"`
	Name              string `json:"name"`
	Status            string `json:"status"`
	EnterpriseProject string `json:"enterprise_project_id"`
	Tags              []struct {
		Key   string `json:"key"`
		Value string `json:"value"`
	} `json:"tags"`
	Addresses map[string][]struct {
		Addr string `json:"addr"`
	} `json:"addresses"`
}

type hwLB struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Status   string `json:"operating_status"`
	Provider string `json:"provider"`
	// GET /elb/loadbalancers 会内嵌监听器 ID 列表，可作为归属关系的兜底来源。
	Listeners []struct {
		ID string `json:"id"`
	} `json:"listeners"`
}

type hwListener struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	ProtocolPort int    `json:"protocol_port"`
	Protocol     string `json:"protocol"`
	// 华为云 ELB v3 的 GET /elb/listeners 不返回 loadbalancer_id，
	// 而是返回 loadbalancers:[{id:...}]；旧版/部分接口才是单值 loadbalancer_id。
	// 两者都解析，组装时统一走 lbIDs()，否则监听器会全部挂不上 ELB。
	LoadBalancerID string `json:"loadbalancer_id"`
	LoadBalancers  []struct {
		ID string `json:"id"`
	} `json:"loadbalancers"`
	PoolID string `json:"default_pool_id"`
}

// protocolLabel 把华为云 ELB 原始协议枚举转成中文可读标签。
// TERMINATED_HTTPS 表示 HTTPS 在 ELB 上终结证书、ELB→后端走 HTTP，
// 是标准协议而非异常；在数据源层统一转换，避免各前端组件漏改后仍露出原始枚举值。
func protocolLabel(p string) string {
	switch strings.ToUpper(p) {
	case "TERMINATED_HTTPS":
		return "HTTPS · 证书卸载到 ELB"
	case "HTTPS", "HTTP", "TCP", "UDP":
		return strings.ToUpper(p)
	case "":
		return "—"
	default:
		return p
	}
}

// lbIDs 返回监听器所属的负载均衡器 ID（兼容单值字段与数组字段两种返回形态）。
func (l hwListener) lbIDs() []string {
	ids := make([]string, 0, 1+len(l.LoadBalancers))
	if l.LoadBalancerID != "" {
		ids = append(ids, l.LoadBalancerID)
	}
	for _, x := range l.LoadBalancers {
		if x.ID != "" && x.ID != l.LoadBalancerID {
			ids = append(ids, x.ID)
		}
	}
	return ids
}

func containsHW(ids []string, want string) bool {
	for _, id := range ids {
		if id == want {
			return true
		}
	}
	return false
}

type hwPool struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Status string `json:"operating_status"`
	// 注意：ELB v3 的 pools 响应里 members 是对象数组，不是字符串数组。
	// 旧代码用 []string 解析会导致整个 pools 响应反序列化失败，监听器一律没有后端组。
	// 成员通过 pools/{id}/members 单独查询，这里不解析该字段。
}

type hwMember struct {
	ID           string `json:"id"`
	ServerID     string `json:"server_id"`   // 老版本字段，当前 v3 不再返回
	InstanceID   string `json:"instance_id"` // v3 真实字段：后端成员对应的 ECS 实例 ID
	Name         string `json:"name"`
	Address      string `json:"address"`
	ProtocolPort int    `json:"protocol_port"`
	OperStatus   string `json:"operating_status"`
}

func buildHuaweiTopology(ctx context.Context, c database.HuaweiCloudConfig) (*hwTopoResponse, error) {
	client := newHWClient(c)
	pid := c.ProjectID

	// 1) ECS 全部主机（含标签），分页。
	// 优先用 enterprise_project_id=all_granted_eps 跨全部已授权企业项目；
	// 若返回 0 台（AK 无法枚举企业项目、或主机都在默认企业项目），自动回退到不带该参数的默认查询。
	fetchServers := func(extra string) ([]hwServer, error) {
		out := []hwServer{}
		marker := ""
		for len(out) < hwMaxServers {
			path := fmt.Sprintf("/v1.1/%s/cloudservers/detail?limit=100%s", pid, extra)
			if marker != "" {
				path += "&marker=" + marker
			}
			body, status, err := client.get(ctx, "ecs", path, 15*time.Second)
			if err != nil {
				return nil, err
			}
			if status != 200 {
				return nil, fmt.Errorf("ECS 列表返回 %d: %s", status, truncateHW(string(body), 200))
			}
			var page struct {
				Servers []hwServer `json:"servers"`
			}
			if err := json.Unmarshal(body, &page); err != nil {
				return nil, fmt.Errorf("ECS 响应解析失败: %w", err)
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
	servers, err := fetchServers("&enterprise_project_id=all_granted_eps")
	if err != nil {
		return nil, err
	}
	if len(servers) == 0 {
		log.Printf("[HWTopo] all_granted_eps 查询到 0 台主机，回退到默认企业项目查询")
		servers, err = fetchServers("")
		if err != nil {
			return nil, err
		}
	}

	// 2) ELB 负载均衡器 + 监听器 + 后端组 + 成员
	//    企业项目级 IAM 授权下，华为云要求每个 list 请求都带 enterprise_project_id，
	//    否则返回 SYS.0403（no identity-based policy allows ...）。统一用 all_granted_eps 跨全部已授权企业项目。
	lbs := []hwLB{}
	body, status, err := client.get(ctx, "elb", fmt.Sprintf("/v3/%s/elb/loadbalancers?limit=%d&enterprise_project_id=all_granted_eps", pid, hwMaxLB), 15*time.Second)
	if err != nil {
		return nil, err
	}
	if status == 200 {
		var lbResp struct {
			LBs []hwLB `json:"loadbalancers"`
		}
		if err := json.Unmarshal(body, &lbResp); err == nil {
			lbs = lbResp.LBs
		}
	} else {
		log.Printf("[HWTopo] ELB 列表返回 %d（资源树仍可展示主机层）", status)
	}

	listeners := []hwListener{}
	body, status, err = client.get(ctx, "elb", fmt.Sprintf("/v3/%s/elb/listeners?limit=500&enterprise_project_id=all_granted_eps", pid), 15*time.Second)
	if err == nil && status == 200 {
		var lr struct {
			Listeners []hwListener `json:"listeners"`
		}
		if err := json.Unmarshal(body, &lr); err == nil {
			listeners = lr.Listeners
		}
	}
	pools := []hwPool{}
	body, status, err = client.get(ctx, "elb", fmt.Sprintf("/v3/%s/elb/pools?limit=500&enterprise_project_id=all_granted_eps", pid), 15*time.Second)
	if err == nil && status == 200 {
		var pr struct {
			Pools []hwPool `json:"pools"`
		}
		if err := json.Unmarshal(body, &pr); err == nil {
			pools = pr.Pools
		}
	}

	// 3) 组装：serverID → 主机节点
	buTagKey := c.BuTagKey
	if buTagKey == "" {
		buTagKey = "所属1"
	}
	epTagKey := c.EpNameTagKey
	if epTagKey == "" {
		epTagKey = "Project"
	}
	serverByID := map[string]hwServer{}
	for _, s := range servers {
		serverByID[s.ID] = s
	}
	hostNode := func(sid string) *hwTopoNode {
		s, ok := serverByID[sid]
		if !ok {
			return nil
		}
		name := s.Name
		if name == "" {
			name = sid[:minHW(8, len(sid))]
		}
		status := "ok"
		if strings.EqualFold(s.Status, "ACTIVE") {
			status = "ok"
		} else if strings.EqualFold(s.Status, "SHUTOFF") || strings.EqualFold(s.Status, "ERROR") {
			status = "crit"
		}
		return &hwTopoNode{ID: "host:" + s.ID, Name: name, Type: "host", Status: status,
			Meta: fmt.Sprintf("ECS %s · %s", s.Status, firstHWServerIP(s))}
	}

	// BU → 项目 → 主机（无 ELB 关联的主机也进树）
	buOrder := []string{}
	buMap := map[string]*hwTopoNode{}
	projOfServer := map[string]*hwTopoNode{}
	for _, s := range servers {
		bu := "未分组"
		proj := "未分组"
		for _, t := range s.Tags {
			if t.Key == buTagKey && t.Value != "" {
				bu = t.Value
			}
			if t.Key == epTagKey && t.Value != "" {
				proj = t.Value
			}
		}
		if bu == "" {
			bu = "未分组"
		}
		if proj == "" {
			proj = "未分组"
		}
		buNode := buMap[bu]
		if buNode == nil {
			buNode = &hwTopoNode{ID: "bu:" + bu, Name: bu, Type: "bu", Status: "ok", Children: []*hwTopoNode{}}
			buMap[bu] = buNode
			buOrder = append(buOrder, bu)
		}
		pkey := bu + "/" + proj
		pNode := projOfServer[pkey]
		if pNode == nil {
			pNode = &hwTopoNode{ID: "proj:" + pkey, Name: proj, Type: "project", Status: "ok", Children: []*hwTopoNode{}}
			projOfServer[pkey] = pNode
			buNode.Children = append(buNode.Children, pNode)
		}
		if h := hostNode(s.ID); h != nil {
			pNode.Children = append(pNode.Children, h)
		}
	}

	// ELB → 监听器 → 后端组 → 成员，挂到项目下
	poolByID := map[string]hwPool{}
	for _, p := range pools {
		poolByID[p.ID] = p
	}
	membersByPool := map[string][]hwMember{}
	// 逐个后端组查询成员（拿 instance_id 才能把 ECS 主机挂到 ELB 下）。
	// 281 个后端组串行请求实测要 30+ 秒，用 8 并发压到 5 秒内。
	var memMu sync.Mutex
	sem := make(chan struct{}, 8)
	var memWg sync.WaitGroup
	for _, p := range pools {
		memWg.Add(1)
		go func(poolID string) {
			defer memWg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			mBody, mStatus, mErr := client.get(ctx, "elb", fmt.Sprintf("/v3/%s/elb/pools/%s/members?enterprise_project_id=all_granted_eps", pid, poolID), 10*time.Second)
			if mErr != nil || mStatus != 200 {
				return
			}
			var mr struct {
				Members []hwMember `json:"members"`
			}
			if json.Unmarshal(mBody, &mr) == nil && len(mr.Members) > 0 {
				memMu.Lock()
				membersByPool[poolID] = mr.Members
				memMu.Unlock()
			}
		}(p.ID)
	}
	memWg.Wait()
	// listener 归属 LB 的兜底映射：来自 GET /elb/loadbalancers 内嵌的 listeners 数组。
	// 某些监听器详情的 loadbalancers 数组可能为空，此时用它仍能正确挂到 ELB 下。
	listenerLB := map[string]string{}
	for _, lb := range lbs {
		for _, l := range lb.Listeners {
			if l.ID != "" {
				listenerLB[l.ID] = lb.ID
			}
		}
	}
	belongsTo := func(ln hwListener, lbID string) bool {
		if containsHW(ln.lbIDs(), lbID) {
			return true
		}
		// 仅当监听器自身没报任何归属时，才用 LB 内嵌映射兜底，避免误挂。
		return len(ln.lbIDs()) == 0 && listenerLB[ln.ID] == lbID
	}

	for _, lb := range lbs {
		lbNode := &hwTopoNode{ID: "elb:" + lb.ID, Name: lb.Name, Type: "elb", Status: statusFromHW(lb.Status),
			Meta: fmt.Sprintf("%s · %s", lb.Provider, lb.Status), Children: []*hwTopoNode{}}
		for _, ln := range listeners {
			if !belongsTo(ln, lb.ID) {
				continue
			}
			// 节点名直接用 ELB API 返回的监听器真实 name（如 IMServer_443-8080），
			// 不再用「端口 · 协议文案」拼接——那会让 CES 真实指标对象在看板上找不到对应名字。
			// 端口/协议降级到 meta，需要时仍可查看，但不占用卡片主标题。
			listenerName := strings.TrimSpace(ln.Name)
			if listenerName == "" {
				listenerName = fmt.Sprintf("%d · %s", ln.ProtocolPort, protocolLabel(ln.Protocol))
			}
			lNode := &hwTopoNode{ID: "listener:" + ln.ID, Name: listenerName,
				Type: "elb", Status: "ok",
				Meta:     fmt.Sprintf("监听器 · %d · %s", ln.ProtocolPort, protocolLabel(ln.Protocol)),
				Children: []*hwTopoNode{}}
			if p, ok := poolByID[ln.PoolID]; ok {
				pNode := &hwTopoNode{ID: "pool:" + p.ID, Name: p.Name, Type: "pool", Status: statusFromHW(p.Status),
					Meta: fmt.Sprintf("后端组 · %s", p.Status), Children: []*hwTopoNode{}}
				for _, m := range membersByPool[p.ID] {
					// ELB v3 的后端成员字段是 instance_id（不是 server_id）。实测 89 个成员里
					// 83 个能用 instance_id 精确对应到 ECS 主机；旧代码只读 server_id，
					// 导致所有监听器都挂不上主机，链路视图只能平铺全项目 ECS。
					sid := m.InstanceID
					if sid == "" {
						sid = m.ServerID
					}
					h := hostNode(sid)
					if h == nil {
						// 少数成员没有 ECS 实例（裸 IP 加入后端组）：保留成员本身，
						// 用 member:<id> 合成节点，确保监听器仍有真实后端可展示。
						mid := m.ID
						if mid == "" {
							mid = m.Address
						}
						if mid == "" {
							continue
						}
						label := m.Name
						if label == "" {
							label = m.Address
						}
						if label == "" {
							label = mid[:minHW(8, len(mid))]
						}
						h = &hwTopoNode{ID: "member:" + mid, Name: label, Type: "host", Status: statusFromHW(m.OperStatus),
							Meta: fmt.Sprintf("ELB 后端成员 · %s:%d", m.Address, m.ProtocolPort)}
					} else {
						h.Meta = fmt.Sprintf("ECS %s · %s:%d", strings.ToUpper(m.OperStatus), m.Address, m.ProtocolPort)
					}
					pNode.Children = append(pNode.Children, h)
					pNode.MemberIDs = append(pNode.MemberIDs, h.ID)
					pNode.Members = append(pNode.Members, hwTopoMember{
						ID: h.ID, Name: h.Name, Address: m.Address, Port: m.ProtocolPort,
					})
					lNode.MemberIDs = append(lNode.MemberIDs, h.ID)
				}
				if len(pNode.Children) == 0 {
					pNode.Meta = "后端组 · 暂无可用成员"
				}
				lNode.Children = append(lNode.Children, pNode)
			}
			lbNode.Children = append(lbNode.Children, lNode)
		}
		// ELB 归属项目：tags 里的项目标签 / 默认挂第一个项目
		bu := "未分组"
		proj := "未分组"
		if len(buOrder) > 0 {
			bu, proj = buOrder[0], ""
		}
		pkey := bu + "/" + proj
		pNode := projOfServer[pkey]
		if pNode == nil && len(buMap) > 0 {
			b := buMap[buOrder[0]]
			if len(b.Children) > 0 {
				pNode = b.Children[0]
			}
		}
		if pNode == nil {
			pNode = &hwTopoNode{ID: "proj:未分组/未分组", Name: "未分组", Type: "project", Status: "ok", Children: []*hwTopoNode{}}
			if buMap[bu] == nil {
				buMap[bu] = &hwTopoNode{ID: "bu:未分组", Name: "未分组", Type: "bu", Status: "ok", Children: []*hwTopoNode{}}
				buOrder = append(buOrder, bu)
			}
			buMap[bu].Children = append(buMap[bu].Children, pNode)
		}
		pNode.Children = append(pNode.Children, lbNode)
	}

	// 汇总状态与健康分
	tree := []*hwTopoNode{}
	kpi := hwTopoKPI{BUCount: len(buMap)}
	for _, bu := range buOrder {
		b := buMap[bu]
		kpi.ProjectCount += len(b.Children)
		rollupHW(b)
		if b.Status == "crit" || b.Status == "warn" {
			kpi.Abnormal++
		}
		tree = append(tree, b)
	}
	// 同一台 ECS 可能出现在项目平铺层和多个监听器的后端组里；KPI 按 ID 去重，
	// 否则「393 台主机」会随监听器数量虚增。
	seenHosts := map[string]bool{}
	var walk func(*hwTopoNode)
	walk = func(n *hwTopoNode) {
		switch n.Type {
		case "elb":
			// 监听器也标成 type=elb，但 ID 前缀是 listener:；只统计真实负载均衡器，
			// 否则 KPI 会把「41 个 LB + 134 个监听器」算成 175 个 ELB。
			if strings.HasPrefix(n.ID, "elb:") {
				kpi.ELBCount++
			}
		case "host":
			if !seenHosts[n.ID] {
				seenHosts[n.ID] = true
				kpi.HostCount++
			}
		}
		for _, ch := range n.Children {
			walk(ch)
		}
	}
	for _, b := range tree {
		walk(b)
	}
	sort.SliceStable(tree, func(i, j int) bool { return hwStatusRank(tree[i].Status) < hwStatusRank(tree[j].Status) })
	for _, b := range tree {
		sortHWChildren(b)
	}
	resp := &hwTopoResponse{ConfigID: c.ID, UpdatedAt: time.Now().UTC().Format(time.RFC3339), KPI: kpi, Tree: tree}
	return resp, nil
}

func rollupHW(n *hwTopoNode) {
	for _, ch := range n.Children {
		rollupHW(ch)
	}
	if len(n.Children) == 0 {
		return // 叶子节点保留自身状态，不被汇总覆盖
	}
	rank := 3
	for _, ch := range n.Children {
		if r := hwStatusRank(ch.Status); r < rank {
			rank = r
		}
	}
	switch rank {
	case 0:
		n.Status = "crit"
	case 1:
		n.Status = "warn"
	default: // 2=ok, 3=无子节点
		n.Status = "ok"
	}
}

func sortHWChildren(n *hwTopoNode) {
	sort.SliceStable(n.Children, func(i, j int) bool {
		ri, rj := hwStatusRank(n.Children[i].Status), hwStatusRank(n.Children[j].Status)
		if ri != rj {
			return ri < rj
		}
		return n.Children[i].Name < n.Children[j].Name
	})
	for _, ch := range n.Children {
		sortHWChildren(ch)
	}
}

func hwStatusRank(s string) int {
	switch s {
	case "crit":
		return 0
	case "warn":
		return 1
	default:
		return 2
	}
}

func statusFromHW(s string) string {
	switch strings.ToLower(s) {
	case "online", "active", "available":
		return "ok"
	case "degraded":
		return "warn"
	case "offline", "error", "frozen":
		return "crit"
	default:
		return "ok"
	}
}

func firstHWServerIP(s hwServer) string {
	for _, addrs := range s.Addresses {
		for _, a := range addrs {
			if a.Addr != "" {
				return a.Addr
			}
		}
	}
	return ""
}

func minHW(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func truncateHW(s string, n int) string {
	s = strings.ReplaceAll(s, "\n", " ")
	if len(s) > n {
		return s[:n]
	}
	return s
}
