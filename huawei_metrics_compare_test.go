package main

import (
	"testing"
	"time"
)

func TestNormalizeHWCompare(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"dod", hwMetricsCompareDod},
		{"wow", hwMetricsCompareWow},
		{"", hwMetricsCompareWow},        // 默认上周同日
		{"garbage", hwMetricsCompareWow}, // 非法值回落
		{"DOD", hwMetricsCompareWow},     // 大小写敏感，非法回落
	}
	for _, c := range cases {
		if got := normalizeHWCompare(c.in); got != c.want {
			t.Errorf("normalizeHWCompare(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestHWCompareOffset(t *testing.T) {
	if got := hwCompareOffset(hwMetricsCompareDod); got != 24*time.Hour {
		t.Errorf("dod offset = %s, want 24h", got)
	}
	if got := hwCompareOffset(hwMetricsCompareWow); got != 7*24*time.Hour {
		t.Errorf("wow offset = %s, want 168h", got)
	}
	// 非法值应走 wow 分支
	if got := hwCompareOffset("garbage"); got != 7*24*time.Hour {
		t.Errorf("invalid offset = %s, want 168h", got)
	}
}

func TestHWCompareLabel(t *testing.T) {
	if got := hwCompareLabel(hwMetricsCompareDod); got != "昨日同期" {
		t.Errorf("dod label = %q", got)
	}
	if got := hwCompareLabel(hwMetricsCompareWow); got != "上周同日" {
		t.Errorf("wow label = %q", got)
	}
}

func TestBpsToMbps(t *testing.T) {
	// 1 MB/s = 8 Mbit/s
	if got := bpsToMbps(1024 * 1024); got < 8.38 || got > 8.39 {
		t.Errorf("1MiB/s -> %f Mbit/s, want ~8.39", got)
	}
	if got := bpsToMbps(0); got != 0 {
		t.Errorf("0 -> %f, want 0", got)
	}
}

func TestUsagePct(t *testing.T) {
	if got := usagePct(400, 1000); got != 40 {
		t.Errorf("400/1000 = %f, want 40", got)
	}
	if got := usagePct(50, 0); got != -1 {
		t.Errorf("no capacity -> %f, want -1", got)
	}
	if got := usagePct(1000, 1000); got != 100 {
		t.Errorf("1000/1000 = %f, want 100", got)
	}
}
