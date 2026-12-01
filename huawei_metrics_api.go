package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"time"

	"PromAI/pkg/database"
)

// CES 指标缓存：CES 数据本身是 5 分钟粒度，短时缓存可避免页面切换/阈值调整
// 重复打华为云（首次拉取要串行几十批 CES，是「异常加载有延迟」的主因）。
const hwMetricsCacheTTL = 60 * time.Second

// hwMetricsCompareDod / hwMetricsCompareWow 环比基准：
//
//	dod = 昨日同期（24h 前），wow = 上周同日（7×24h 前，推荐，规避周末无业务导致周一环比失真）。
const (
	hwMetricsCompareDod = "dod"
	hwMetricsCompareWow = "wow"
)

// normalizeHWCompare 把外部传入的 compare 归一化，非法值一律回落到 wow（上周同日）。
func normalizeHWCompare(s string) string {
	if s == hwMetricsCompareDod {
		return hwMetricsCompareDod
	}
	return hwMetricsCompareWow
}

// hwCompareOffset 返回该基准相对当前时间窗的回看偏移。
func hwCompareOffset(compare string) time.Duration {
	if compare == hwMetricsCompareDod {
		return 24 * time.Hour
	}
	return 7 * 24 * time.Hour
}

// hwCompareLabel 返回基准的中文说明，供前端展示，避免各处硬编码「昨日同期」。
func hwCompareLabel(compare string) string {
	if compare == hwMetricsCompareDod {
		return "昨日同期"
	}
	return "上周同日"
}

// 缓存 key 同时带 configID 与 compare：切换基准必须各存一份，否则会串数据。
type hwMetricsCacheKey struct {
	configID uint
	compare  string
}

var hwMetricsCache = struct {
	sync.Mutex
	byKey map[hwMetricsCacheKey]*hwMetricsCacheEntry
}{byKey: map[hwMetricsCacheKey]*hwMetricsCacheEntry{}}

type hwMetricsCacheEntry struct {
	resp      hwMetricsResponse
	updatedAt time.Time
}

func hwMetricsCacheGet(id uint, compare string, force bool) *hwMetricsResponse {
	if force {
		return nil
	}
	hwMetricsCache.Lock()
	defer hwMetricsCache.Unlock()
	e := hwMetricsCache.byKey[hwMetricsCacheKey{configID: id, compare: compare}]
	if e == nil || time.Since(e.updatedAt) > hwMetricsCacheTTL {
		return nil
	}
	cp := e.resp
	return &cp
}

func hwMetricsCachePut(id uint, compare string, v hwMetricsResponse) {
	hwMetricsCache.Lock()
	defer hwMetricsCache.Unlock()
	hwMetricsCache.byKey[hwMetricsCacheKey{configID: id, compare: compare}] = &hwMetricsCacheEntry{resp: v, updatedAt: time.Now()}
}

func hwMetricsCacheClear(id uint) {
	hwMetricsCache.Lock()
	defer hwMetricsCache.Unlock()
	if id == 0 {
		hwMetricsCache.byKey = map[hwMetricsCacheKey]*hwMetricsCacheEntry{}
		return
	}
	// 配置变更时清掉该配置的全部基准变体。
	for k := range hwMetricsCache.byKey {
		if k.configID == id {
			delete(hwMetricsCache.byKey, k)
		}
	}
}

// 业务透视 · 流量/负载真实指标（华为云 CES 云监控）。
//
// 接口：GET /api/promai/huawei/metrics?config_id=X
// 数据源：CES 批量查询监控数据 POST /V1.0/{project_id}/batch-query-metric-data
//   - SYS.ELB  m7_in_Bps / m8_out_Bps   网络流入 / 流出速率（Byte/s）
//   - SYS.ELB  m1_cps / mb_l7_qps      并发连接 / 7 层 QPS（实例级）
//   - SYS.ELB  m7_in_Bps / m8_out_Bps 每个「监听器」独立的网络流入 / 流出速率（Byte/s）
//     共享型（vlb，本项目全部）实测有效维度为 lbaas_instance_id(0层)+lbaas_listener_id(1层)；
//     独享型亦可用 lbaas_instance_id+lbaas_listener_id。仅用 lb_listener_id 或
//     lb_instance_id+lb_listener_id 实测均返回空数据点。
//   - SYS.ECS  cpu_util                主机 CPU（%）
//   - AGT.ECS  mem_usedPercent         主机内存（需主机安装 Agent）
//
// 重要：CES 指标是「按资源实例」上报的。若项目下没有 ELB / ECS 实例，
// 或 AK 缺少 ces:metricData:list 权限，接口返回 has_data:false + reason，
// 而不是 500。前端据此显示「暂无监控数据」，不再展示写死的演示曲线。

// ---------- CES 批量查询监控数据 的请求 / 响应结构 ----------

type cesDimension struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type cesMetricQuery struct {
	Namespace  string         `json:"namespace"`
	MetricName string         `json:"metric_name"`
	Dimensions []cesDimension `json:"dimensions"`
}

type cesBatchRequest struct {
	Metrics []cesMetricQuery `json:"metrics"`
	From    int64            `json:"from"`
	To      int64            `json:"to"`
	Period  string           `json:"period"`
	Filter  string           `json:"filter"`
}

type cesDatapoint struct {
	Average   *float64 `json:"average"`
	Timestamp int64    `json:"timestamp"`
}

type cesMetricResult struct {
	MetricName string         `json:"metric_name"`
	Dimensions []cesDimension `json:"dimensions"`
	Datapoints []cesDatapoint `json:"datapoints"`
	Unit       string         `json:"unit"`
}

type cesBatchResponse struct {
	Metrics []cesMetricResult `json:"metrics"`
}

// ---------- 对外返回的精简指标 ----------

type hwMetricPoint struct {
	T int64   `json:"t"` // 毫秒时间戳
	V float64 `json:"v"`
}

type hwHostMetric struct {
	ID   string  `json:"id"`
	Name string  `json:"name"`
	CPU  float64 `json:"cpu"`
	Mem  float64 `json:"mem"`
}

// hwListenerMetric 单个 ELB 监听器的出入网速率（CES 监听器维度，单位 Byte/s）。
type hwListenerMetric struct {
	ID     string  `json:"id"`     // 真实监听器 ID，对应资源树节点 "listener:<id>"
	ELBID  string  `json:"elb_id"` // 所属 ELB 实例 ID，前端据此把流量与后端主机一一对应
	Name   string  `json:"name"`   // 端口 · 协议
	Port   int     `json:"port"`
	InBps  float64 `json:"in_bps"`
	OutBps float64 `json:"out_bps"`
}

// hwELBMetric 单个 ELB 的内网/公网实时流量与所选基准环比（单位统一 Byte/s）。
// 公网流量取 EIP 的 SYS.VPC upstream_bandwidth / downstream_bandwidth（bit/s → Byte/s）；
// 内网流量 = ELB 总流量 - 公网流量，无 EIP 指标时记 0 并用 PublicAvailable 标识。
type hwELBMetric struct {
	ID            string  `json:"id"`
	Name          string  `json:"name"`
	EIP           string  `json:"eip,omitempty"`
	InBps         float64 `json:"in_bps"`
	OutBps        float64 `json:"out_bps"`
	PublicInBps   float64 `json:"public_in_bps"`
	PublicOutBps  float64 `json:"public_out_bps"`
	PrivateInBps  float64 `json:"private_in_bps"`
	PrivateOutBps float64 `json:"private_out_bps"`
	// 带宽口径（Mbit/s）与使用率（%）：带宽 = Byte/s × 8 / 1e6；
	// 使用率 = 带宽 / 带宽规格 × 100。BandwidthMbps=0 表示云 API 未上报规格，
	// 此时 Usage 字段为 -1（前端显示「—」，不拿臆测基准误导）。
	BandwidthMbps    float64 `json:"bandwidth_mbps"`       // 该 ELB 的带宽规格（Mbit/s），0=未上报
	InMbps           float64 `json:"in_mbps"`              // 当前总入网带宽 Mbit/s
	OutMbps          float64 `json:"out_mbps"`             // 当前总出网带宽 Mbit/s
	InUsagePct       float64 `json:"in_usage_pct"`         // 总入网使用率 %，-1=无规格
	OutUsagePct      float64 `json:"out_usage_pct"`        // 总出网使用率 %，-1=无规格
	PublicInUsage    float64 `json:"public_in_usage_pct"`  // 公网入网使用率 %，-1=无规格
	PublicOutUsage   float64 `json:"public_out_usage_pct"` // 公网出网使用率 %，-1=无规格
	// 环比字段：nil（JSON null）= 基准为 0 不可比，前端显示「—」且不告警。
	InChange         *float64 `json:"in_change"`          // 总入网环比 %，正=突增，负=突降
	OutChange        *float64 `json:"out_change"`         // 总出网环比 %
	PublicInChange   *float64 `json:"public_in_change"`   // 公网入网环比 %
	PublicOutChange  *float64 `json:"public_out_change"`  // 公网出网环比 %
	PrivateInChange  *float64 `json:"private_in_change"`  // 内网入网环比 %
	PrivateOutChange *float64 `json:"private_out_change"` // 内网出网环比 %
	PublicAvailable  bool    `json:"public_available"`
}

type hwMetricsResponse struct {
	OK           bool               `json:"ok"`
	HasData      bool               `json:"has_data"`
	Reason       string             `json:"reason,omitempty"`
	Region       string             `json:"region,omitempty"`
	EIP          string             `json:"eip,omitempty"`       // ELB 绑定的公网 IP（取第一个）
	Bandwidth    string             `json:"bandwidth,omitempty"` // 公网带宽规格
	ELBCount     int                `json:"elb_count"`
	HostCount    int                `json:"host_count"`
	UpdatedAt    string             `json:"updated_at"`
	From         int64              `json:"from"`
	To           int64              `json:"to"`
	Period       string             `json:"period"`
	Unit         string             `json:"unit,omitempty"` // 流量单位 Byte/s
	Compare      string             `json:"compare"`        // 环比基准：dod=昨日同期 / wow=上周同日
	CompareLabel string             `json:"compare_label"`  // 基准中文说明，供前端直接展示
	InSeries     []hwMetricPoint    `json:"in_series"`
	OutSeries    []hwMetricPoint    `json:"out_series"`
	InCurrent    float64            `json:"in_current"`
	OutCurrent   float64            `json:"out_current"`
	Concurrency  float64            `json:"concurrency"`
	QPS          float64            `json:"qps"`
	Hosts        []hwHostMetric     `json:"hosts"`
	Listeners    []hwListenerMetric `json:"listeners"`
	ELBs         []hwELBMetric      `json:"elbs"` // 每张 ELB 的内外网实时流量与所选基准环比
}

// eipBandwidthBitPerSec 把 CES SYS.VPC 带宽指标（bit/s）按 8 换算为 Byte/s。
const eipBandwidthBitPerSec = float64(8)

// queryCESBatch 调 CES 批量查询，解析失败或非 200 时返回可展示的原因，不抛错。
func queryCESBatch(ctx context.Context, c *hwClient, pid string, q cesBatchRequest) (cesBatchResponse, int, string) {
	body, status, err := c.post(ctx, "ces", "/V1.0/"+pid+"/batch-query-metric-data", q, 12*time.Second)
	if err != nil {
		return cesBatchResponse{}, 0, "CES 请求失败: " + err.Error()
	}
	if status == 401 || status == 403 {
		return cesBatchResponse{}, status, fmt.Sprintf("CES 返回 %d：AK 缺少 ces:metricData:list（CES 只读）权限，或无 CES 访问权限", status)
	}
	if status != 200 {
		return cesBatchResponse{}, status, fmt.Sprintf("CES 返回 %d: %s", status, truncateHW(string(body), 200))
	}
	var resp cesBatchResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		return cesBatchResponse{}, status, "CES 响应解析失败: " + err.Error()
	}
	return resp, status, ""
}

// sumSeries 把多个实例的同一指标按时间戳求和，得到「项目总流量」时序。
func sumSeries(results []cesMetricResult, metricName string) []hwMetricPoint {
	byTime := map[int64]float64{}
	for _, r := range results {
		if r.MetricName != metricName {
			continue
		}
		for _, dp := range r.Datapoints {
			if dp.Average == nil {
				continue
			}
			byTime[dp.Timestamp] += *dp.Average
		}
	}
	points := make([]hwMetricPoint, 0, len(byTime))
	for t, v := range byTime {
		points = append(points, hwMetricPoint{T: t, V: v})
	}
	// 按时间升序
	for i := 1; i < len(points); i++ {
		for j := i; j > 0 && points[j].T < points[j-1].T; j-- {
			points[j], points[j-1] = points[j-1], points[j]
		}
	}
	return points
}

func lastValue(points []hwMetricPoint) float64 {
	if len(points) == 0 {
		return 0
	}
	return points[len(points)-1].V
}

// avgSeries 取时间窗均值做同比基准，比单点更抗 CES 5 分钟粒度抖动。
func avgSeries(points []hwMetricPoint) float64 {
	if len(points) == 0 {
		return 0
	}
	var sum float64
	for _, p := range points {
		sum += p.V
	}
	return sum / float64(len(points))
}

func maxHWFloat(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}

// bpsToMbps 把 Byte/s 换算为 Mbit/s（1 Byte = 8 bit，1 Mbit = 1e6 bit）。
func bpsToMbps(bps float64) float64 {
	return bps * 8 / 1e6
}

// usagePct 计算带宽使用率：当前带宽 / 带宽规格 × 100。
// 规格 <= 0（云 API 未上报）时返回 -1，前端据此显示「—」，避免拿臆测基准误导。
func usagePct(mbps, capacityMbps float64) float64 {
	if capacityMbps <= 0 {
		return -1
	}
	return mbps * 100 / capacityMbps
}

// changePct 计算当前相对所选基准（昨日同期 / 上周同日）的变化百分比。
// 基准为 0（无数据 / 无流量）时无法计算环比，返回 nil 表示「不可比」：
// JSON 序列化为 null，前端显示「—」且不参与任何异常判定。
// 注意：不能再用 +100% 表示「从无到有」，会被当成 >=100% 严重突增误报。
func changePct(current, previous float64) *float64 {
	if previous <= 0 {
		return nil
	}
	v := (current - previous) * 100 / previous
	return &v
}

// pointsByDimension 从 CES 批量结果中取指定指标 + 指定维度值的时序。
// ELB 实例维度可能是 lbaas_instance_id 或 lb_instance_id，调用方传候选维度名即可。
func pointsByDimension(results []cesMetricResult, metric string, dimNames []string, id string) []hwMetricPoint {
	out := []hwMetricPoint{}
	if id == "" {
		return out
	}
	for _, r := range results {
		if r.MetricName != metric {
			continue
		}
		matched := false
		for _, d := range r.Dimensions {
			for _, name := range dimNames {
				if d.Name == name && d.Value == id {
					matched = true
					break
				}
			}
			if matched {
				break
			}
		}
		if !matched {
			continue
		}
		for _, dp := range r.Datapoints {
			if dp.Average == nil {
				continue
			}
			out = append(out, hwMetricPoint{T: dp.Timestamp, V: *dp.Average})
		}
	}
	return out
}

// handleHuaweiMetrics 返回流量/负载真实指标；无资源或无权限时优雅返回 has_data:false。
func (a *AdminAPI) handleHuaweiMetrics(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, 405, "method not allowed")
		return
	}
	// 统一初始化切片，保证任何返回路径下 series/hosts 都是 [] 而非 null（前端契约一致）。
	emptyResp := func(reason string) hwMetricsResponse {
		return hwMetricsResponse{OK: false, HasData: false, Reason: reason,
			InSeries: []hwMetricPoint{}, OutSeries: []hwMetricPoint{},
			Hosts: []hwHostMetric{}, Listeners: []hwListenerMetric{}, ELBs: []hwELBMetric{}}
	}
	configID, _ := strconv.ParseUint(r.URL.Query().Get("config_id"), 10, 64)
	if configID == 0 {
		writeJSON(w, emptyResp("缺少 config_id"))
		return
	}
	// 环比基准：默认上周同日（wow），规避周末无业务导致周一环比失真。
	// 用户可显式传 compare=dod 切回昨日同期。
	compare := normalizeHWCompare(r.URL.Query().Get("compare"))
	force := r.URL.Query().Get("refresh") == "1"
	// 命中短时缓存直接返回；refresh=1 或配置变更时强制重新拉取。
	if cached := hwMetricsCacheGet(uint(configID), compare, force); cached != nil {
		writeJSON(w, *cached)
		return
	}
	var c database.HuaweiCloudConfig
	if err := database.DB.First(&c, uint(configID)).Error; err != nil {
		writeJSON(w, emptyResp("华为云配置不存在"))
		return
	}
	client := newHWClient(c)
	ctx := context.Background()
	pid := c.ProjectID
	region := c.Region
	if region == "" {
		region = "cn-north-4"
	}

	respData := hwMetricsResponse{
		OK: true, Region: region, UpdatedAt: time.Now().Format("2006-01-02 15:04:05"),
		Period: "300", Unit: "Byte/s",
		Compare: compare, CompareLabel: hwCompareLabel(compare),
		InSeries: []hwMetricPoint{}, OutSeries: []hwMetricPoint{},
		Hosts: []hwHostMetric{}, Listeners: []hwListenerMetric{}, ELBs: []hwELBMetric{},
	}

	// 时间窗：最近 1 小时，5 分钟粒度；to 往前推 5 分钟避开未完成的聚合周期。
	// 对比窗长度固定 1 小时，回看偏移由基准决定：
	//   dod=24h（昨日同期），wow=7×24h（上周同日，规避周末无业务导致周一环比失真）。
	now := time.Now()
	to := now.Add(-5 * time.Minute).Truncate(time.Minute).UnixMilli()
	from := to - int64(time.Hour/time.Millisecond)
	prevOffset := int64(hwCompareOffset(compare) / time.Millisecond)
	prevTo := to - prevOffset
	prevFrom := from - prevOffset
	respData.From, respData.To = from, to

	// 1) 先拿 ELB 实例列表。没有 ELB 就没有任何 ELB 流量指标，直接短路，不发无效 CES 请求。
	//    同时提取 ELB 绑定的公网 IP / 带宽，供链路视图「公网入口」展示。
	//    企业项目级授权必须带 enterprise_project_id，否则 IAM 返回 403。
	elbIDs := []string{}
	type elbInfo struct {
		ID, Name, EIP, PublicIPID string
		Bandwidth                 *int
	}
	elbInfos := []elbInfo{}
	elbStatus := 0
	var elbErr error
	if body, status, err := client.get(ctx, "elb", fmt.Sprintf("/v3/%s/elb/loadbalancers?limit=200&enterprise_project_id=all_granted_eps", pid), 10*time.Second); err == nil && status == 200 {
		var lr struct {
			LBs []struct {
				ID        string `json:"id"`
				Name      string `json:"name"`
				PublicIps []struct {
					ID        string `json:"publicip_id"`
					Address   string `json:"publicip_address"`
					Bandwidth *int   `json:"bandwidth"`
				} `json:"publicips"`
				EIPs []struct {
					ID      string `json:"eip_id"`
					Address string `json:"eip_address"`
					IP      string `json:"ipv4_eip_address"`
				} `json:"eips"`
				Bandwidth *int `json:"bandwidth"`
			} `json:"loadbalancers"`
		}
		if json.Unmarshal(body, &lr) == nil {
			for _, lb := range lr.LBs {
				if lb.ID != "" {
					elbIDs = append(elbIDs, lb.ID)
				}
				info := elbInfo{ID: lb.ID, Name: lb.Name, Bandwidth: lb.Bandwidth}
				for _, p := range lb.PublicIps {
					if info.EIP == "" {
						info.EIP = p.Address
					}
					if info.PublicIPID == "" {
						info.PublicIPID = p.ID
					}
					if info.Bandwidth == nil && p.Bandwidth != nil {
						info.Bandwidth = p.Bandwidth
					}
				}
				for _, e := range lb.EIPs {
					if info.EIP == "" {
						if e.IP != "" {
							info.EIP = e.IP
						} else {
							info.EIP = e.Address
						}
					}
					if info.PublicIPID == "" {
						info.PublicIPID = e.ID
					}
				}
				elbInfos = append(elbInfos, info)
				if respData.EIP == "" && info.EIP != "" {
					respData.EIP = info.EIP
					if info.Bandwidth != nil && *info.Bandwidth > 0 {
						respData.Bandwidth = fmt.Sprintf("%d Mbit/s", *info.Bandwidth)
					}
				}
			}
		}
	} else if status == 403 || status == 401 {
		elbStatus = status
		log.Printf("[HWMetrics] ELB 列表返回 %d（IAM 只读权限不足，无法获取实例 ID）", status)
	} else {
		elbStatus = status
		elbErr = err
	}
	respData.ELBCount = len(elbIDs)

	// 2) 实例级流量：查「全部」ELB（旧代码只取前 4 个，公网总流量被严重低估）。
	//    实测该账号 42 个 ELB 中 41 个有 CES 数据；维度 lbaas_instance_id 有数据，
	//    lb_instance_id 无数据。两种维度不能同时提交求和，否则同一实例会被重复计数。
	//    CES batch-query-metric-data 单次可提交 40 个指标（已实测 200/40），分批提交。
	cesReason := ""
	var reasonMu sync.Mutex
	// 分批并发提交：原先 32 批串行、每批一次 CES 请求，是「加载 20s+」的主因。
	// 用 6 路信号量控制并发，避免瞬时打满华为云 API 限流。
	queryBatchWindow := func(ms []cesMetricQuery, batchFrom, batchTo int64) []cesMetricResult {
		type batchJob struct {
			q   cesBatchRequest
			res []cesMetricResult
		}
		jobs := make([]*batchJob, 0, (len(ms)+39)/40)
		for start := 0; start < len(ms); start += 40 {
			end := start + 40
			if end > len(ms) {
				end = len(ms)
			}
			jobs = append(jobs, &batchJob{q: cesBatchRequest{
				Metrics: ms[start:end], From: batchFrom, To: batchTo, Period: "300", Filter: "average",
			}})
		}
		sem := make(chan struct{}, 6)
		var wg sync.WaitGroup
		for _, j := range jobs {
			wg.Add(1)
			sem <- struct{}{}
			go func(j *batchJob) {
				defer wg.Done()
				defer func() { <-sem }()
				cr, _, reason := queryCESBatch(ctx, client, pid, j.q)
				j.res = cr.Metrics
				if reason != "" {
					reasonMu.Lock()
					if cesReason == "" {
						cesReason = reason
					}
					reasonMu.Unlock()
				}
			}(j)
		}
		wg.Wait()
		out := make([]cesMetricResult, 0, len(ms))
		for _, j := range jobs {
			out = append(out, j.res...)
		}
		return out
	}
	queryBatch := func(ms []cesMetricQuery) []cesMetricResult {
		return queryBatchWindow(ms, from, to)
	}
	hasPoints := func(rs []cesMetricResult) bool {
		for _, r := range rs {
			for _, dp := range r.Datapoints {
				if dp.Average != nil {
					return true
				}
			}
		}
		return false
	}
	buildInstanceQueries := func(dim string, metrics ...string) []cesMetricQuery {
		ms := make([]cesMetricQuery, 0, len(elbIDs)*len(metrics))
		for _, id := range elbIDs {
			for _, mn := range metrics {
				ms = append(ms, cesMetricQuery{Namespace: "SYS.ELB", MetricName: mn,
					Dimensions: []cesDimension{{Name: dim, Value: id}}})
			}
		}
		return ms
	}
	allCESResults := queryBatch(buildInstanceQueries("lbaas_instance_id", "m7_in_Bps", "m8_out_Bps", "m1_cps", "mb_l7_qps"))
	// 少数账号/区域用 lb_instance_id 上报实例级指标，仅在前一种维度完全空时才回退，
	// 避免两种维度同时有数据时重复累加。
	instanceDim := "lbaas_instance_id"
	if !hasPoints(allCESResults) {
		if fb := queryBatch(buildInstanceQueries("lb_instance_id", "m7_in_Bps", "m8_out_Bps", "m1_cps", "mb_l7_qps")); hasPoints(fb) {
			allCESResults = fb
			instanceDim = "lb_instance_id"
		}
	}

	respData.InSeries = sumSeries(allCESResults, "m7_in_Bps")
	respData.OutSeries = sumSeries(allCESResults, "m8_out_Bps")
	respData.InCurrent = lastValue(respData.InSeries)
	respData.OutCurrent = lastValue(respData.OutSeries)
	respData.Concurrency = lastValue(sumSeries(allCESResults, "m1_cps"))
	respData.QPS = lastValue(sumSeries(allCESResults, "mb_l7_qps"))

	// 2.2) 所选基准同期总流量 + EIP 公网/内网拆分。
	//     只查入/出两个指标（不查并发/QPS），避免环比把 CES 批量数翻倍。
	prevInstanceResults := queryBatchWindow(buildInstanceQueries(instanceDim, "m7_in_Bps", "m8_out_Bps"), prevFrom, prevTo)
	if instanceDim != "lbaas_instance_id" && !hasPoints(prevInstanceResults) {
		prevInstanceResults = queryBatchWindow(buildInstanceQueries("lbaas_instance_id", "m7_in_Bps", "m8_out_Bps"), prevFrom, prevTo)
	}
	// 公网指标：SYS.VPC 的 EIP 出/入网带宽（bit/s）。无 EIP ID 或无权限时跳过，内网流量记 0。
	publicIPIDs := []string{}
	for _, info := range elbInfos {
		if info.PublicIPID != "" {
			publicIPIDs = append(publicIPIDs, info.PublicIPID)
		}
	}
	buildEIPQueries := func() []cesMetricQuery {
		ms := make([]cesMetricQuery, 0, len(publicIPIDs)*2)
		for _, id := range publicIPIDs {
			ms = append(ms,
				cesMetricQuery{Namespace: "SYS.VPC", MetricName: "downstream_bandwidth", Dimensions: []cesDimension{{Name: "publicip_id", Value: id}}},
				cesMetricQuery{Namespace: "SYS.VPC", MetricName: "upstream_bandwidth", Dimensions: []cesDimension{{Name: "publicip_id", Value: id}}},
			)
		}
		return ms
	}
	publicResults := []cesMetricResult{}
	prevPublicResults := []cesMetricResult{}
	if len(publicIPIDs) > 0 {
		publicResults = queryBatch(buildEIPQueries())
		prevPublicResults = queryBatchWindow(buildEIPQueries(), prevFrom, prevTo)
	}
	for _, info := range elbInfos {
		if info.ID == "" {
			continue
		}
		em := &hwELBMetric{ID: info.ID, Name: info.Name, EIP: info.EIP, PublicAvailable: info.PublicIPID != ""}
		inPts := pointsByDimension(allCESResults, "m7_in_Bps", []string{instanceDim, "lbaas_instance_id", "lb_instance_id"}, info.ID)
		outPts := pointsByDimension(allCESResults, "m8_out_Bps", []string{instanceDim, "lbaas_instance_id", "lb_instance_id"}, info.ID)
		em.InBps = lastValue(inPts)
		em.OutBps = lastValue(outPts)
		// 带宽口径：字节速率 → Mbit/s；使用率 = 带宽 / 规格。
		// 规格取该 ELB 上报的 bandwidth（优先实例规格，回退 EIP 带宽），未上报记 0 → 使用率 -1。
		var capacity float64
		if info.Bandwidth != nil && *info.Bandwidth > 0 {
			capacity = float64(*info.Bandwidth)
		}
		em.BandwidthMbps = capacity
		em.InMbps = bpsToMbps(em.InBps)
		em.OutMbps = bpsToMbps(em.OutBps)
		em.InUsagePct = usagePct(em.InMbps, capacity)
		em.OutUsagePct = usagePct(em.OutMbps, capacity)
		prevIn := avgSeries(pointsByDimension(prevInstanceResults, "m7_in_Bps", []string{instanceDim, "lbaas_instance_id", "lb_instance_id"}, info.ID))
		prevOut := avgSeries(pointsByDimension(prevInstanceResults, "m8_out_Bps", []string{instanceDim, "lbaas_instance_id", "lb_instance_id"}, info.ID))
		em.InChange = changePct(avgSeries(inPts), prevIn)
		em.OutChange = changePct(avgSeries(outPts), prevOut)
		if info.PublicIPID != "" {
			pubInPts := pointsByDimension(publicResults, "downstream_bandwidth", []string{"publicip_id"}, info.PublicIPID)
			pubOutPts := pointsByDimension(publicResults, "upstream_bandwidth", []string{"publicip_id"}, info.PublicIPID)
			em.PublicInBps = lastValue(pubInPts) / eipBandwidthBitPerSec
			em.PublicOutBps = lastValue(pubOutPts) / eipBandwidthBitPerSec
			em.PrivateInBps = maxHWFloat(em.InBps-em.PublicInBps, 0)
			em.PrivateOutBps = maxHWFloat(em.OutBps-em.PublicOutBps, 0)
			prevPubIn := avgSeries(pointsByDimension(prevPublicResults, "downstream_bandwidth", []string{"publicip_id"}, info.PublicIPID)) / eipBandwidthBitPerSec
			prevPubOut := avgSeries(pointsByDimension(prevPublicResults, "upstream_bandwidth", []string{"publicip_id"}, info.PublicIPID)) / eipBandwidthBitPerSec
			em.PublicInChange = changePct(avgSeries(pubInPts)/eipBandwidthBitPerSec, prevPubIn)
			em.PublicOutChange = changePct(avgSeries(pubOutPts)/eipBandwidthBitPerSec, prevPubOut)
			em.PrivateInChange = changePct(avgSeries(inPts)-avgSeries(pubInPts)/eipBandwidthBitPerSec, maxHWFloat(prevIn-prevPubIn, 0))
			em.PrivateOutChange = changePct(avgSeries(outPts)-avgSeries(pubOutPts)/eipBandwidthBitPerSec, maxHWFloat(prevOut-prevPubOut, 0))
			em.PublicInUsage = usagePct(bpsToMbps(em.PublicInBps), em.BandwidthMbps)
			em.PublicOutUsage = usagePct(bpsToMbps(em.PublicOutBps), em.BandwidthMbps)
			if len(pubInPts) == 0 && len(pubOutPts) == 0 {
				em.PublicAvailable = false
			}
		}
		respData.ELBs = append(respData.ELBs, *em)
	}

	// 2.5) 每个监听器独立的入网 / 出网速率。
	//      CES 的 m7_in_Bps / m8_out_Bps 官方测量对象就是「弹性负载均衡-监听器」
	//      （elb_bp_1000.html 表6），所以不需要拿 ELB 实例总量分摊，直接按监听器维度查。
	//      独享型维度 lbaas_listener_id；共享型是 lb_instance_id(0层)+lb_listener_id(1层)。
	//      无 ELB 实例（或 ELB 列表权限不足）时整段跳过，零无效 CES 调用。
	if len(elbIDs) > 0 {
		listenerInfos := []hwListener{}
		if body, status, err := client.get(ctx, "elb", fmt.Sprintf("/v3/%s/elb/listeners?limit=200&enterprise_project_id=all_granted_eps", pid), 10*time.Second); err == nil && status == 200 {
			var lr struct {
				Listeners []hwListener `json:"listeners"`
			}
			if json.Unmarshal(body, &lr) == nil {
				listenerInfos = lr.Listeners
			}
		}
		// 关键：共享型（本项目 42 个 ELB 全是 vlb 共享型）监听器级的 CES 维度
		// 必须是 lbaas_instance_id(0层) + lbaas_listener_id(1层)。
		// 旧代码用的 lb_instance_id+lb_listener_id 和单维 lbaas_listener_id
		// 在实测中全部返回 0 个数据点，导致「暂无 CES 监听器指标」。
		// 查询全部监听器（不再只取前 4 个），保证链路里每个监听器都有真实数值。
		lisQueries := []cesMetricQuery{}
		for _, ln := range listenerInfos {
			if ln.ID == "" {
				continue
			}
			lbIDs := ln.lbIDs()
			if len(lbIDs) == 0 {
				continue
			}
			dim := []cesDimension{
				{Name: "lbaas_instance_id", Value: lbIDs[0]},
				{Name: "lbaas_listener_id", Value: ln.ID},
			}
			lisQueries = append(lisQueries,
				cesMetricQuery{Namespace: "SYS.ELB", MetricName: "m7_in_Bps", Dimensions: dim},
				cesMetricQuery{Namespace: "SYS.ELB", MetricName: "m8_out_Bps", Dimensions: dim},
			)
		}
		lisResults := queryBatch(lisQueries)
		// 按 CES 返回 dimensions 里的 listener id 归集；以最后一层维度为准。
		lisIn := map[string]float64{}
		lisOut := map[string]float64{}
		for _, r := range lisResults {
			if r.MetricName != "m7_in_Bps" && r.MetricName != "m8_out_Bps" {
				continue
			}
			lid := ""
			for _, d := range r.Dimensions {
				if (d.Name == "lbaas_listener_id" || d.Name == "lb_listener_id") && d.Value != "" {
					lid = d.Value
					break
				}
			}
			if lid == "" || len(r.Datapoints) == 0 {
				continue
			}
			var v float64
			for i := len(r.Datapoints) - 1; i >= 0; i-- {
				if r.Datapoints[i].Average != nil {
					v = *r.Datapoints[i].Average
					break
				}
			}
			if r.MetricName == "m7_in_Bps" {
				lisIn[lid] = v
			} else {
				lisOut[lid] = v
			}
		}
		for _, ln := range listenerInfos {
			if ln.ID == "" {
				continue
			}
			label := ln.Name
			if label == "" {
				label = protocolLabel(ln.Protocol)
			}
			elbID := ""
			if ids := ln.lbIDs(); len(ids) > 0 {
				elbID = ids[0]
			}
			respData.Listeners = append(respData.Listeners, hwListenerMetric{
				ID: ln.ID, ELBID: elbID, Name: fmt.Sprintf("%d · %s", ln.ProtocolPort, label), Port: ln.ProtocolPort,
				InBps: lisIn[ln.ID], OutBps: lisOut[ln.ID],
			})
		}
	}

	// 3) 主机 CPU / 内存：分页拉取全部 ECS，再分批查 SYS.ECS / AGT.ECS。
	//    旧实现只取第一页且只查前 4 台，实测 100 台主机里仅 4 台有指标，
	//    其余全是 -1 —— 这是「ECS 指标获取不了」的直接原因。
	hostIDs := []hwHostMetric{}
	ecsMarker := ""
	for page := 0; page < 30; page++ { // 3000 台上限保护
		ecsURL := fmt.Sprintf("/v1.1/%s/cloudservers/detail?limit=100&enterprise_project_id=all_granted_eps", pid)
		if ecsMarker != "" {
			ecsURL += "&marker=" + url.QueryEscape(ecsMarker)
		}
		body, status, err := client.get(ctx, "ecs", ecsURL, 15*time.Second)
		if err != nil || status != 200 {
			break
		}
		var er struct {
			Servers []struct {
				ID   string `json:"id"`
				Name string `json:"name"`
			} `json:"servers"`
		}
		if json.Unmarshal(body, &er) != nil {
			break
		}
		for _, s := range er.Servers {
			if s.ID != "" {
				hostIDs = append(hostIDs, hwHostMetric{ID: s.ID, Name: s.Name, CPU: -1, Mem: -1})
			}
		}
		if len(er.Servers) < 100 {
			break
		}
		next := er.Servers[len(er.Servers)-1].ID
		if next == "" || next == ecsMarker {
			break
		}
		ecsMarker = next
	}
	respData.HostCount = len(hostIDs)
	if len(hostIDs) > 0 {
		cpuByID := map[string]float64{}
		memByID := map[string]float64{}
		// 每台主机 2 个指标（CPU + 内存），统一交给 queryBatch 并发分批提交。
		hm := make([]cesMetricQuery, 0, len(hostIDs)*2)
		for _, h := range hostIDs {
			hm = append(hm,
				cesMetricQuery{Namespace: "SYS.ECS", MetricName: "cpu_util", Dimensions: []cesDimension{{Name: "instance_id", Value: h.ID}}},
				cesMetricQuery{Namespace: "AGT.ECS", MetricName: "mem_usedPercent", Dimensions: []cesDimension{{Name: "instance_id", Value: h.ID}}},
			)
		}
		for _, m := range queryBatch(hm) {
			if len(m.Dimensions) == 0 || len(m.Datapoints) == 0 {
				continue
			}
			id := m.Dimensions[0].Value
			dp := m.Datapoints[len(m.Datapoints)-1]
			if dp.Average == nil {
				continue
			}
			if m.MetricName == "cpu_util" {
				cpuByID[id] = *dp.Average
			} else if m.MetricName == "mem_usedPercent" {
				memByID[id] = *dp.Average
			}
		}
		for _, h := range hostIDs {
			if v, ok := cpuByID[h.ID]; ok {
				h.CPU = v
			}
			if v, ok := memByID[h.ID]; ok {
				h.Mem = v
			}
			respData.Hosts = append(respData.Hosts, h)
		}
	}

	// 4) 判定 has_data：有任何时序点或主机指标即视为有数据。
	if len(respData.InSeries) > 0 || len(respData.OutSeries) > 0 || respData.Concurrency > 0 || respData.QPS > 0 {
		respData.HasData = true
	}
	for _, h := range respData.Hosts {
		if h.CPU >= 0 || h.Mem >= 0 {
			respData.HasData = true
			break
		}
	}
	for _, ln := range respData.Listeners {
		if ln.InBps > 0 || ln.OutBps > 0 {
			respData.HasData = true
			break
		}
	}
	for _, elb := range respData.ELBs {
		if elb.InBps > 0 || elb.OutBps > 0 || elb.PublicInBps > 0 || elb.PublicOutBps > 0 {
			respData.HasData = true
			break
		}
	}
	if !respData.HasData {
		switch {
		case elbStatus == 401 || elbStatus == 403:
			respData.Reason = fmt.Sprintf("ELB 列表查询返回 %d：IAM 只读权限不足，请为当前 AK 补充 elb:loadbalancers:list（及 listeners / pools / members 的 list）权限", elbStatus)
		case elbErr != nil:
			respData.Reason = "ELB 列表查询失败（网络或 endpoint 异常），请先点「测试连通性」确认 Region / 项目 ID 配置"
		case len(elbIDs) == 0:
			respData.Reason = "当前项目（含企业项目）下没有 ELB 实例，CES 无流量监控数据；请确认 ELB 是否在 AK 可见的企业项目内"
		case cesReason != "":
			respData.Reason = cesReason
		default:
			respData.Reason = "CES 返回空数据点：ELB 可能刚创建、暂无业务流量，或缺少 ces:metricData:list 权限 / 实例维度未上报"
		}
	}
	hwMetricsCachePut(uint(configID), compare, respData)
	writeJSON(w, respData)
}
