package sync

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"PromAI/pkg/database"
)

// 华为云 CES（云监控）规则同步。
// 通过 AK/SK 签名调用 ListAlarmRules：
//   GET https://ces.{region}.myhuaweicloud.com/V1.0/{project_id}/alarms?limit=100&start={alarm_id}
//
// 签名算法：SDK-HMAC-SHA256（华为云 API 签名 v3）。

const (
	defaultCESEndpoint = "ces.myhuaweicloud.com"
	cesAPIVersion      = "V1.0"
)

type cesAlarm struct {
	AlarmID      string `json:"alarm_id"`
	AlarmName    string `json:"alarm_name"`
	AlarmEnabled bool   `json:"alarm_enabled"`
	AlarmLevel   int    `json:"alarm_level"`
	AlarmState   string `json:"alarm_state"`
	Metric       struct {
		MetricName string `json:"metric_name"`
		Namespace  string `json:"namespace"`
		Dimensions []struct {
			Name  string `json:"name"`
			Value string `json:"value"`
		} `json:"dimensions"`
	} `json:"metric"`
	Condition struct {
		ComparisonOperator string `json:"comparison_operator"`
		Value              string `json:"value"`
		Count              int    `json:"count"`
		Period             int    `json:"period"`
		Filter             string `json:"filter"`
		Unit               string `json:"unit"`
	} `json:"condition"`
	AlarmDescription string `json:"alarm_description"`
}

type cesListResponse struct {
	Alarms   []cesAlarm `json:"alarms"`
	MetaData struct {
		Count  int    `json:"count"`
		Marker string `json:"marker"`
		Total  int    `json:"total"`
	} `json:"meta_data"`
}

// ValidateHuaweiAPIURL 校验发往华为云的请求 URL：必须 HTTPS、无 userinfo、
// 无端口，且域名为 myhuaweicloud.com 或其子域。
// 目的：防止配置里的 endpoint / region 被填成外部地址，把带 AK 与 HMAC 签名的
// Authorization 头发到非华为云主机（SSRF / 凭证外泄）。所有对外请求前都必须调用。
func ValidateHuaweiAPIURL(rawURL string) error {
	u, err := url.Parse(rawURL)
	if err != nil {
		return fmt.Errorf("华为云 endpoint 不是合法 URL: %w", err)
	}
	if u.Scheme != "https" {
		return fmt.Errorf("华为云 endpoint 必须使用 HTTPS（当前 scheme=%q）", u.Scheme)
	}
	if u.User != nil {
		return fmt.Errorf("华为云 endpoint 不允许携带用户名/密码")
	}
	if u.Port() != "" {
		return fmt.Errorf("华为云 endpoint 不允许指定端口")
	}
	host := strings.ToLower(u.Hostname())
	if host != "myhuaweicloud.com" && !strings.HasSuffix(host, ".myhuaweicloud.com") {
		return fmt.Errorf("华为云 endpoint 域名必须为 myhuaweicloud.com 或其子域（当前 %q）", host)
	}
	return nil
}

// normalizeCESEndpoint 校验并规范化 CES endpoint，只保留 scheme + host，
// 丢弃配置里的 path / query / fragment，避免拼接出非预期地址。
// 留空时按 region 生成默认地址；兼容用户只填域名（自动补 https）。
func normalizeCESEndpoint(raw, region string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		raw = "https://ces." + region + ".myhuaweicloud.com"
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	if err := ValidateHuaweiAPIURL(raw); err != nil {
		return "", err
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", err
	}
	return "https://" + strings.ToLower(u.Hostname()), nil
}

func syncHuaweiCloudRules(ctx context.Context, source *database.ExternalAlertSource) (created, updated, total int, err error) {
	if source.AccessKey == "" || source.SecretKey == "" {
		return 0, 0, 0, fmt.Errorf("华为云 AK/SK 未配置")
	}
	region := source.Region
	if region == "" {
		region = "cn-north-4"
	}
	projectID := source.ProjectID
	if projectID == "" {
		return 0, 0, 0, fmt.Errorf("华为云 project_id 未配置")
	}
	endpoint, err := normalizeCESEndpoint(source.URL, region)
	if err != nil {
		return 0, 0, 0, err
	}

	client := &http.Client{Timeout: 30 * time.Second}
	var all []cesAlarm
	start := ""
	for {
		q := "limit=100"
		if start != "" {
			q += "&start=" + start
		}
		reqURL := fmt.Sprintf("%s/%s/%s/alarms?%s", endpoint, cesAPIVersion, projectID, q)
		req, err := http.NewRequestWithContext(ctx, "GET", reqURL, nil)
		if err != nil {
			return 0, 0, 0, err
		}
		if err := SignHWSRequest(req, region, projectID, source.AccessKey, source.SecretKey); err != nil {
			return 0, 0, 0, err
		}
		resp, err := client.Do(req)
		if err != nil {
			return 0, 0, 0, fmt.Errorf("调用华为云 CES ListAlarmRules 失败: %w", err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != 200 {
			return 0, 0, 0, fmt.Errorf("华为云 CES 返回 %d: %s", resp.StatusCode, truncate(string(body), 300))
		}
		var list cesListResponse
		if err := json.Unmarshal(body, &list); err != nil {
			return 0, 0, 0, fmt.Errorf("华为云 CES 响应解析失败: %w", err)
		}
		all = append(all, list.Alarms...)
		if len(list.Alarms) == 0 || list.MetaData.Marker == "" || list.MetaData.Marker == start {
			break
		}
		start = list.MetaData.Marker
	}

	records := make([]database.ExternalRule, 0, len(all))
	for _, a := range all {
		cond := describeCESCondition(a)
		status := "disabled"
		if a.AlarmEnabled {
			status = "enabled"
		}
		raw, _ := json.Marshal(a)
		records = append(records, database.ExternalRule{
			ExternalID: a.AlarmID,
			RuleName:   a.AlarmName,
			Severity:   cesSeverity(a.AlarmLevel),
			Status:     status,
			Condition:  cond,
			RawJSON:    string(raw),
		})
	}

	created, updated = upsertExternalRules(source, records)
	log.Printf("[ExternalSync] 华为云[%s] 拉取告警规则 %d 条", source.Name, len(all))
	return created, updated, len(all), nil
}

func describeCESCondition(a cesAlarm) string {
	op := map[string]string{
		">": ">", ">=": ">=", "<": "<", "<=": "<=",
		"eq": "==", "ne": "!=",
	}[a.Condition.ComparisonOperator]
	if op == "" {
		op = a.Condition.ComparisonOperator
	}
	metric := a.Metric.MetricName
	if a.Metric.Namespace != "" {
		metric = a.Metric.Namespace + "." + metric
	}
	cond := fmt.Sprintf("%s %s %s", metric, op, a.Condition.Value)
	if a.Condition.Unit != "" {
		cond += " " + a.Condition.Unit
	}
	if a.Condition.Period > 0 || a.Condition.Count > 0 {
		cond += fmt.Sprintf(" (周期%ds 连续%d次)", a.Condition.Period, a.Condition.Count)
	}
	if a.AlarmDescription != "" {
		cond += " | " + a.AlarmDescription
	}
	return cond
}

func cesSeverity(level int) string {
	switch level {
	case 1:
		return "critical"
	case 2:
		return "warning"
	case 3, 4:
		return "info"
	default:
		return "warning"
	}
}

// ---------- 华为云 AK/SK 签名（SDK-HMAC-SHA256） ----------

// SignHWSRequest 为华为云 API 请求添加 SDK-HMAC-SHA256 签名头。
// 导出给业务树等模块复用；projectID 参与签名预留，当前签名头仅含 host 与 x-sdk-date。
func SignHWSRequest(req *http.Request, region, projectID, ak, sk string) error {
	now := time.Now().UTC()
	xSdkDate := now.Format("20060102T150405Z")
	req.Header.Set("X-Sdk-Date", xSdkDate)

	canonicalRequest, signedHeaders := BuildHWSCanonicalRequest(
		req.Method,
		req.URL.EscapedPath(),
		canonicalQueryString(req.URL.RawQuery),
		map[string]string{
			"host":       req.URL.Host,
			"x-sdk-date": xSdkDate,
		},
	)
	canonicalRequestHash := sha256Hex(canonicalRequest)

	// StringToSign
	stringToSign := "SDK-HMAC-SHA256\n" + xSdkDate + "\n" + canonicalRequestHash

	// Signature
	mac := hmac.New(sha256.New, []byte(sk))
	mac.Write([]byte(stringToSign))
	signature := hex.EncodeToString(mac.Sum(nil))

	auth := fmt.Sprintf("SDK-HMAC-SHA256 Access=%s, SignedHeaders=%s, Signature=%s", ak, signedHeaders, signature)
	req.Header.Set("Authorization", auth)
	return nil
}

// BuildHWSCanonicalRequest 按华为云 SDK-HMAC-SHA256 规范构造 CanonicalRequest。
//
// 两个历史坑（缺任一个都会导致 IAM 返回 401 verify ak sk signature failed）：
//  1. CanonicalURI 必须以 "/" 结尾。华为云服务端验签时会把路径规范化成带尾斜杠的形式
//     （官方示例签名 /v1/{pid}/vpcs/，而实际 curl 请求是 /v1/{pid}/vpcs?...）。
//  2. CanonicalRequest 共 6 段，最后一段必须是 RequestPayload 的 SHA-256；
//     GET 空 body 也要拼空串哈希 e3b0c442...，不能省略。
//
// canonicalHeaders 自身以 "\n" 结尾，strings.Join 再加一个 "\n" 形成官方示例中的空行，
// 这是规范的一部分，不要"优化"掉。
func BuildHWSCanonicalRequest(method, canonicalURI, canonicalQuery string, headers map[string]string) (string, string) {
	// GET / 空 body：RequestPayload 用空字符串哈希，保持向后兼容（含官方向量测试）。
	return BuildHWSCanonicalRequestWithPayload(method, canonicalURI, canonicalQuery, headers, "")
}

// BuildHWSCanonicalRequestWithPayload 与 BuildHWSCanonicalRequest 相同，
// 但 RequestPayload 段使用传入 body 的 SHA-256，供 POST（如 CES 批量查询指标）签名使用。
// 华为云服务端验签会用实际请求体重算该哈希，GET 必须传空串。
func BuildHWSCanonicalRequestWithPayload(method, canonicalURI, canonicalQuery string, headers map[string]string, payload string) (string, string) {
	if canonicalURI == "" {
		canonicalURI = "/"
	}
	if !strings.HasSuffix(canonicalURI, "/") {
		canonicalURI += "/"
	}

	normalized := make(map[string]string, len(headers))
	keys := make([]string, 0, len(headers))
	for k, v := range headers {
		lk := strings.ToLower(k)
		normalized[lk] = v
		keys = append(keys, lk)
	}
	sort.Strings(keys)
	// 参数名不可重复；重复时保留最后一个值（实际调用不会出现）
	keys = uniqueSorted(keys)

	var canonicalHeaders strings.Builder
	for _, k := range keys {
		canonicalHeaders.WriteString(k)
		canonicalHeaders.WriteString(":")
		canonicalHeaders.WriteString(strings.TrimSpace(normalized[k]))
		canonicalHeaders.WriteString("\n")
	}
	signedHeaders := strings.Join(keys, ";")

	return strings.Join([]string{
		method,
		canonicalURI,
		canonicalQuery,
		canonicalHeaders.String(),
		signedHeaders,
		sha256Hex(payload), // RequestPayload: POST 必须是真实 body 的哈希
	}, "\n"), signedHeaders
}

// SignHWSRequestWithBody 为带请求体的华为云 API（POST）添加 SDK-HMAC-SHA256 签名头。
// body 必须与实际发送的请求体字节完全一致，否则服务端验签 401。
func SignHWSRequestWithBody(req *http.Request, region, projectID, ak, sk string, body []byte) error {
	now := time.Now().UTC()
	xSdkDate := now.Format("20060102T150405Z")
	req.Header.Set("X-Sdk-Date", xSdkDate)
	req.Header.Set("Content-Type", "application/json")

	canonicalRequest, signedHeaders := BuildHWSCanonicalRequestWithPayload(
		req.Method,
		req.URL.EscapedPath(),
		canonicalQueryString(req.URL.RawQuery),
		map[string]string{
			"host":       req.URL.Host,
			"x-sdk-date": xSdkDate,
		},
		string(body),
	)
	canonicalRequestHash := sha256Hex(canonicalRequest)
	stringToSign := "SDK-HMAC-SHA256\n" + xSdkDate + "\n" + canonicalRequestHash

	mac := hmac.New(sha256.New, []byte(sk))
	mac.Write([]byte(stringToSign))
	signature := hex.EncodeToString(mac.Sum(nil))

	auth := fmt.Sprintf("SDK-HMAC-SHA256 Access=%s, SignedHeaders=%s, Signature=%s", ak, signedHeaders, signature)
	req.Header.Set("Authorization", auth)
	return nil
}

func uniqueSorted(keys []string) []string {
	if len(keys) <= 1 {
		return keys
	}
	out := keys[:1]
	for _, k := range keys[1:] {
		if k != out[len(out)-1] {
			out = append(out, k)
		}
	}
	return out
}

func canonicalQueryString(rawQuery string) string {
	if rawQuery == "" {
		return ""
	}
	params := strings.Split(rawQuery, "&")
	keys := make([]string, 0, len(params))
	pairs := make(map[string]string, len(params))
	for _, p := range params {
		if p == "" {
			continue
		}
		var k, v string
		if idx := strings.Index(p, "="); idx >= 0 {
			k, v = p[:idx], p[idx+1:]
		} else {
			k = p
		}
		keys = append(keys, k)
		pairs[k] = v
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, k+"="+pairs[k])
	}
	return strings.Join(parts, "&")
}

func sha256Hex(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}
