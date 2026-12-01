package sync

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strings"
	"testing"
)

// 华为云官方示例（https://support.huaweicloud.com/devg-apisign/api-sign-algorithm-002.html）
// 官方给出的 HashedCanonicalRequest = b25362e603ee30f4f25e7858e8a7160fd36e803bb2dfe206278659d71a9bcd7a
// 这个向量同时锁定三个易错点：uri 尾斜杠、canonicalHeaders 结尾空行、payload hash。
func TestBuildHWSCanonicalRequestOfficialVector(t *testing.T) {
	cr, signed := BuildHWSCanonicalRequest(
		"GET",
		"/v1/77b6a44cba5143ab91d13ab9a8ff44fd/vpcs", // 故意不带尾斜杠，函数应补上
		"limit=2&marker=13551d6b-755d-4757-b956-536f674975c0",
		map[string]string{
			"Content-Type": "application/json",
			"Host":         "service.region.example.com",
			"X-Sdk-Date":   "20191115T033655Z",
		},
	)
	if got := sha256Hex(cr); got != "b25362e603ee30f4f25e7858e8a7160fd36e803bb2dfe206278659d71a9bcd7a" {
		t.Errorf("HashedCanonicalRequest 不匹配官方示例\n got: %s\nwant: %s\ncanonical_request=%q", got,
			"b25362e603ee30f4f25e7858e8a7160fd36e803bb2dfe206278659d71a9bcd7a", cr)
	}
	if signed != "content-type;host;x-sdk-date" {
		t.Errorf("SignedHeaders = %q", signed)
	}
	// 显式断言三处细节，便于失败时快速定位
	if !strings.Contains(cr, "/vpcs/\n") {
		t.Errorf("CanonicalURI 未补尾斜杠: %q", cr)
	}
	if !strings.Contains(cr, "x-sdk-date:20191115T033655Z\n\ncontent-type;host;x-sdk-date") {
		t.Errorf("canonicalHeaders 与 signedHeaders 之间缺少官方示例的空行: %q", cr)
	}
	if !strings.HasSuffix(cr, "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855") {
		t.Errorf("CanonicalRequest 末尾缺少空 body 的 payload hash: %q", cr)
	}
}

// 端到端验证：SignHWSRequest 产出的 Authorization 里的 Signature
// 必须能被"用同一份 CanonicalRequest 重算"复现，且 ECS URI 带尾斜杠。
func TestSignHWSRequestECS(t *testing.T) {
	req, err := http.NewRequest(http.MethodGet,
		"https://ecs.cn-north-4.myhuaweicloud.com/v1.1/cc91fb477dd7426bae5e2ba32d3bc755/cloudservers/detail?limit=100", nil)
	if err != nil {
		t.Fatal(err)
	}
	const ak = "TESTAK"
	const sk = "TESTSK"
	if err := SignHWSRequest(req, "cn-north-4", "cc91fb477dd7426bae5e2ba32d3bc755", ak, sk); err != nil {
		t.Fatal(err)
	}
	xSdkDate := req.Header.Get("X-Sdk-Date")
	if xSdkDate == "" {
		t.Fatal("X-Sdk-Date 未设置")
	}
	cr, signed := BuildHWSCanonicalRequest(
		req.Method, req.URL.EscapedPath(), canonicalQueryString(req.URL.RawQuery),
		map[string]string{"host": req.URL.Host, "x-sdk-date": xSdkDate},
	)
	if !strings.Contains(cr, "/cloudservers/detail/\n") {
		t.Errorf("ECS CanonicalURI 未补尾斜杠: %q", cr)
	}
	sts := "SDK-HMAC-SHA256\n" + xSdkDate + "\n" + sha256Hex(cr)
	mac := hmac.New(sha256.New, []byte(sk))
	mac.Write([]byte(sts))
	wantSig := hex.EncodeToString(mac.Sum(nil))
	auth := req.Header.Get("Authorization")
	if !strings.Contains(auth, "SignedHeaders="+signed) {
		t.Errorf("Authorization SignedHeaders 不符: %s", auth)
	}
	if !strings.Contains(auth, "Signature="+wantSig) {
		t.Errorf("Authorization Signature 不符\n got: %s\nwant sig: %s", auth, wantSig)
	}
	if !strings.Contains(auth, "Access="+ak) {
		t.Errorf("Authorization Access 不符: %s", auth)
	}
}

func TestCanonicalQueryStringSorted(t *testing.T) {
	if got := canonicalQueryString("marker=b&limit=100&offset=0"); got != "limit=100&marker=b&offset=0" {
		t.Errorf("canonicalQueryString = %q", got)
	}
}

// POST 带 body 时，CanonicalRequest 末段必须是 body 的 SHA-256（而非空 body 哈希）。
func TestBuildHWSCanonicalRequestWithPayload(t *testing.T) {
	payload := `{"metrics":[],"from":1,"to":2,"period":"300","filter":"average"}`
	cr, signed := BuildHWSCanonicalRequestWithPayload(
		"POST", "/V1.0/pid/batch-query-metric-data", "",
		map[string]string{"host": "ces.cn-north-4.myhuaweicloud.com", "x-sdk-date": "20261126T140000Z"},
		payload,
	)
	want := sha256Hex(payload)
	if !strings.HasSuffix(cr, want) {
		t.Errorf("POST CanonicalRequest 末段应为 body 哈希\n got tail: %s\n want: %s", cr[len(cr)-len(want):], want)
	}
	if strings.HasSuffix(cr, sha256Hex("")) {
		t.Errorf("POST 不应使用空 body 哈希: %q", cr)
	}
	if signed != "host;x-sdk-date" {
		t.Errorf("SignedHeaders = %q", signed)
	}
	// GET 变体必须仍用空 body 哈希（向后兼容）
	crGet, _ := BuildHWSCanonicalRequest("GET", "/v1/pid/vpcs", "limit=2", map[string]string{"host": "x"})
	if !strings.HasSuffix(crGet, sha256Hex("")) {
		t.Errorf("GET 变体应继续用空 body 哈希: %q", crGet)
	}
}

// 端到端：SignHWSRequestWithBody 产出的 Signature 必须能用同一份 CanonicalRequest 复现。
func TestSignHWSRequestWithBody(t *testing.T) {
	body := []byte(`{"from":1,"to":2}`)
	req, err := http.NewRequest(http.MethodPost,
		"https://ces.cn-north-4.myhuaweicloud.com/V1.0/pid/batch-query-metric-data", nil)
	if err != nil {
		t.Fatal(err)
	}
	const ak = "TESTAK"
	const sk = "TESTSK"
	if err := SignHWSRequestWithBody(req, "cn-north-4", "pid", ak, sk, body); err != nil {
		t.Fatal(err)
	}
	if got := req.Header.Get("Content-Type"); got != "application/json" {
		t.Errorf("Content-Type = %q", got)
	}
	xSdkDate := req.Header.Get("X-Sdk-Date")
	cr, signed := BuildHWSCanonicalRequestWithPayload(
		req.Method, req.URL.EscapedPath(), canonicalQueryString(req.URL.RawQuery),
		map[string]string{"host": req.URL.Host, "x-sdk-date": xSdkDate}, string(body),
	)
	sts := "SDK-HMAC-SHA256\n" + xSdkDate + "\n" + sha256Hex(cr)
	mac := hmac.New(sha256.New, []byte(sk))
	mac.Write([]byte(sts))
	wantSig := hex.EncodeToString(mac.Sum(nil))
	auth := req.Header.Get("Authorization")
	if !strings.Contains(auth, "Signature="+wantSig) {
		t.Errorf("Signature 不符\n got: %s\nwant sig: %s", auth, wantSig)
	}
	if !strings.Contains(auth, "SignedHeaders="+signed) {
		t.Errorf("SignedHeaders 不符: %s", auth)
	}
}

// endpoint 白名单：只允许 HTTPS + myhuaweicloud.com 域，防止带 AK 签名的请求外发。
func TestValidateHuaweiAPIURL(t *testing.T) {
	ok := []string{
		"https://ces.cn-north-4.myhuaweicloud.com/V1.0/pid/alarms?limit=100",
		"https://ecs.cn-north-4.myhuaweicloud.com/v1.1/pid/cloudservers/detail",
		"https://ces.myhuaweicloud.com/V1.0/pid/alarms",
		"https://elb.cn-east-3.myhuaweicloud.com/v3/pid/elb/listeners",
	}
	for _, u := range ok {
		if err := ValidateHuaweiAPIURL(u); err != nil {
			t.Errorf("合法 URL 被拒绝 %q: %v", u, err)
		}
	}
	bad := []string{
		"http://ces.cn-north-4.myhuaweicloud.com/V1.0/pid/alarms",  // 非 HTTPS
		"https://evil.com/V1.0/pid/alarms",                         // 外部域名
		"https://ces.cn-north-4.myhuaweicloud.com.evil.com/alarms", // 后缀伪装
		"https://user:pw@ces.cn-north-4.myhuaweicloud.com/alarms",  // userinfo
		"https://ces.cn-north-4.myhuaweicloud.com:8443/alarms",     // 指定端口
		"https://127.0.0.1/alarms",                                 // 内网
		"not-a-url",                                                // 无 scheme
	}
	for _, u := range bad {
		if err := ValidateHuaweiAPIURL(u); err == nil {
			t.Errorf("非法 URL 未被拒绝: %q", u)
		}
	}
}

func TestNormalizeCESEndpoint(t *testing.T) {
	cases := []struct {
		name, raw, region, want string
		wantErr                 bool
	}{
		{"留空用默认", "", "cn-north-4", "https://ces.cn-north-4.myhuaweicloud.com", false},
		{"标准地址带尾斜杠", "https://ces.cn-north-4.myhuaweicloud.com/", "cn-north-4", "https://ces.cn-north-4.myhuaweicloud.com", false},
		{"只填域名自动补 https", "ces.cn-north-4.myhuaweicloud.com", "cn-north-4", "https://ces.cn-north-4.myhuaweicloud.com", false},
		{"丢弃多余 path/query", "https://ces.cn-north-4.myhuaweicloud.com/foo?x=1", "cn-north-4", "https://ces.cn-north-4.myhuaweicloud.com", false},
		{"外部域名拒绝", "https://evil.com/ces", "cn-north-4", "", true},
		{"http 拒绝", "http://ces.cn-north-4.myhuaweicloud.com", "cn-north-4", "", true},
		{"region 注入拒绝", "", "cn-north-4.evil.com/x", "", true},
	}
	for _, tc := range cases {
		got, err := normalizeCESEndpoint(tc.raw, tc.region)
		if tc.wantErr {
			if err == nil {
				t.Errorf("%s: 期望报错，实际返回 %q", tc.name, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: 意外报错: %v", tc.name, err)
			continue
		}
		if got != tc.want {
			t.Errorf("%s: got %q want %q", tc.name, got, tc.want)
		}
	}
}
