package main

import (
	"testing"
)

func TestHWStatusRankAndFromHW(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"ONLINE", "ok"}, {"ACTIVE", "ok"}, {"degraded", "warn"},
		{"OFFLINE", "crit"}, {"ERROR", "crit"}, {"", "ok"},
	}
	for _, c := range cases {
		if got := statusFromHW(c.in); got != c.want {
			t.Errorf("statusFromHW(%q)=%q, want %q", c.in, got, c.want)
		}
	}
	if hwStatusRank("crit") >= hwStatusRank("warn") || hwStatusRank("warn") >= hwStatusRank("ok") {
		t.Error("状态排序应满足 crit < warn < ok")
	}
}

func TestRollupHWTopic(t *testing.T) {
	n := &hwTopoNode{ID: "bu:test", Type: "bu", Status: "ok", Children: []*hwTopoNode{
		{ID: "p1", Type: "project", Status: "ok", Children: []*hwTopoNode{
			{ID: "h1", Type: "host", Status: "ok"},
			{ID: "h2", Type: "host", Status: "crit"},
		}},
		{ID: "p2", Type: "project", Status: "ok", Children: []*hwTopoNode{
			{ID: "h3", Type: "host", Status: "warn"},
		}},
	}}
	rollupHW(n)
	if n.Status != "crit" {
		t.Errorf("根 BU 应汇总为 crit，实际 %q", n.Status)
	}
	if n.Children[0].Status != "crit" || n.Children[1].Status != "warn" {
		t.Errorf("子项目状态汇总错误: %q / %q", n.Children[0].Status, n.Children[1].Status)
	}
}

func TestSortHWChildren(t *testing.T) {
	n := &hwTopoNode{Children: []*hwTopoNode{
		{Name: "ok-a", Status: "ok"},
		{Name: "crit-a", Status: "crit"},
		{Name: "warn-a", Status: "warn"},
		{Name: "crit-b", Status: "crit"},
	}}
	sortHWChildren(n)
	want := []string{"crit-a", "crit-b", "warn-a", "ok-a"}
	for i, w := range want {
		if n.Children[i].Name != w {
			t.Errorf("位置 %d 期望 %s，实际 %s", i, w, n.Children[i].Name)
		}
	}
}

func TestMaskHWKey(t *testing.T) {
	if got := maskHwKey(""); got != "" {
		t.Errorf("空串应返回空，实际 %q", got)
	}
	if got := maskHwKey("short"); got != "****" {
		t.Errorf("短串应全遮蔽，实际 %q", got)
	}
	got := maskHwKey("abcdefghijkl")
	if got != "abcd****ijkl" {
		t.Errorf("长串脱敏错误: %q", got)
	}
}
