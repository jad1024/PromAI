package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"PromAI/pkg/database"
)

func TestNormalizeProbeTargetType(t *testing.T) {
	cases := []struct{ in, want string }{
		{"domain", probeTargetDomain},
		{"INTERNAL", probeTargetInternal},
		{"ecs_tag", probeTargetEcsTag},
		{"AS_GROUP", probeTargetASGroup},
		{"", probeTargetDomain},
		{"unknown", probeTargetDomain},
	}
	for _, c := range cases {
		if got := normalizeProbeTargetType(c.in); got != c.want {
			t.Errorf("normalize(%q) = %q, want %q", c.in, got, c.want)
		}
	}
	for _, dyn := range []string{probeTargetEcsTag, probeTargetASGroup} {
		if !isDynamicProbeTarget(dyn) {
			t.Errorf("%s should be dynamic", dyn)
		}
	}
	for _, stat := range []string{probeTargetDomain, probeTargetInternal} {
		if isDynamicProbeTarget(stat) {
			t.Errorf("%s should be static", stat)
		}
	}
}

func TestBuildProbeURL(t *testing.T) {
	cases := []struct {
		name, target, prefix, rel, want, targetType string
		wantErr                                     bool
	}{
		{"拼接路径", "https://quote.example.com", "/quote/v1", "/snapshot", "https://quote.example.com/quote/v1/snapshot", probeTargetDomain, false},
		{"无 scheme 默认 https", "quote.example.com", "/v1", "kline", "https://quote.example.com/v1/kline", probeTargetDomain, false},
		{"内网单机默认 http", "10.0.0.1:8080", "/api/", "health", "http://10.0.0.1:8080/api/health", probeTargetInternal, false},
		{"内网单机显式 https", "https://10.0.0.1/", "/api/", "health", "https://10.0.0.1/api/health", probeTargetInternal, false},
		{"空 target", "", "/v1", "/x", "", probeTargetDomain, true},
		{"拒绝 ftp", "ftp://example.com", "", "/x", "", probeTargetDomain, true},
		{"拒绝 link-local", "http://169.254.169.254", "", "/latest", "", probeTargetInternal, true},
		{"域名探测拒绝裸 IP", "10.0.0.1", "", "/x", "", probeTargetDomain, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := buildProbeURLTyped(c.target, c.prefix, c.rel, c.targetType)
			if c.wantErr {
				if err == nil {
					t.Fatalf("期望报错，实际成功: %s", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("意外错误: %v", err)
			}
			if got != c.want {
				t.Fatalf("URL 不符: got %s want %s", got, c.want)
			}
		})
	}
}

func TestProbeTimeout(t *testing.T) {
	if probeTimeout(0) != 5*time.Second {
		t.Fatalf("默认超时应为 5s，实际 %s", probeTimeout(0))
	}
	if probeTimeout(50) != probeMinTimeout {
		t.Fatalf("过小超时应钳制到 %s，实际 %s", probeMinTimeout, probeTimeout(50))
	}
	if probeTimeout(999999) != probeMaxTimeout {
		t.Fatalf("过大超时应钳制到 %s，实际 %s", probeMaxTimeout, probeTimeout(999999))
	}
}

func TestDoProbe(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok":
			w.WriteHeader(200)
			w.Write([]byte("healthy"))
		case "/bad":
			w.WriteHeader(503)
		case "/slow":
			time.Sleep(600 * time.Millisecond)
			w.WriteHeader(200)
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()

	cases := []struct {
		name, rel string
		expect    int
		timeout   int
		want      string
		wantCode  int
	}{
		{"成功", "/ok", 200, 2000, "ok", 200},
		{"状态码不符", "/bad", 200, 2000, "fail", 503},
		{"超时", "/slow", 200, 200, "timeout", 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cfg := database.ApiProbeConfig{
				ID: 1, PoolKey: "pool:1", PoolName: "后端组1", TargetType: probeTargetInternal,
				Name: c.name, Method: "GET", Target: srv.URL, UriPrefix: "", RelPath: c.rel,
				ExpectCode: c.expect, TimeoutMs: c.timeout, Enabled: true,
			}
			got := doProbe(context.Background(), cfg, "", "")
			if got.Status != c.want {
				t.Fatalf("状态不符: got %s want %s (err=%s)", got.Status, c.want, got.ErrorMsg)
			}
			if c.wantCode > 0 && got.Code != c.wantCode {
				t.Fatalf("状态码不符: got %d want %d", got.Code, c.wantCode)
			}
			if got.LatencyMs < 0 {
				t.Fatalf("耗时异常: %d", got.LatencyMs)
			}
		})
	}
}

func TestChangePct(t *testing.T) {
	cases := []struct {
		name              string
		current, previous float64
		want              *float64 // nil = 不可比（基准为 0）
	}{
		{"持平", 100, 100, floatPtr(0)},
		{"突增", 150, 100, floatPtr(50)},
		{"突降", 60, 100, floatPtr(-40)},
		{"基准无流量-不可比", 10, 0, nil},
		{"两端都无流量-不可比", 0, 0, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := changePct(c.current, c.previous)
			if c.want == nil {
				if got != nil {
					t.Fatalf("基准为 0 应不可比(nil)，got %v", *got)
				}
				return
			}
			if got == nil || *got != *c.want {
				t.Fatalf("环比不符: got %v want %v", got, *c.want)
			}
		})
	}
}

func TestDoProbeInvalidTarget(t *testing.T) {
	cfg := database.ApiProbeConfig{ID: 1, PoolKey: "pool:bad", TargetType: probeTargetDomain, Name: "bad", Target: "ftp://x", ExpectCode: 200}
	got := doProbe(context.Background(), cfg, "", "")
	if got.Status != "fail" || !strings.Contains(got.ErrorMsg, "http/https") {
		t.Fatalf("非法 scheme 应被拒绝: %+v", got)
	}
}
