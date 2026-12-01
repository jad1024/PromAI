package notify

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestBuildFeishuAggregationCardJSONV2 验证聚合卡片 2.0 的结构与着色语法。
func TestBuildFeishuAggregationCardJSONV2(t *testing.T) {
	payload, err := BuildFeishuAggregationCardJSON(
		"告警聚合 · 测试规则（1 条通知）", "red",
		[]AggCardHeaderTag{{Text: "致命", Color: "red"}, {Text: "1 条通知", Color: "turquoise"}},
		[]AggCardKV{{Label: "降噪效果", Value: "14 条告警 → 1 条通知"}},
		[]AggCardGroup{{
			Title: "NodeFilesystemUsage", SeverityLabel: "警告", SeverityColor: "orange",
			Items: []AggCardItem{{Instance: "192.168.2.170:9100", Value: "100%", Color: "red"}},
		}},
		"",
	)
	if err != nil {
		t.Fatalf("构建卡片失败: %v", err)
	}
	var msg struct {
		MsgType string `json:"msg_type"`
		Card    struct {
			Schema string `json:"schema"`
			Header struct {
				Template string `json:"template"`
				Subtitle *struct {
					Content string `json:"content"`
				} `json:"subtitle"`
				TextTagList []struct {
					Color string `json:"color"`
					Text  struct {
						Content string `json:"content"`
					} `json:"text"`
				} `json:"text_tag_list"`
			} `json:"header"`
			Body struct {
				Elements []struct {
					Tag     string `json:"tag"`
					Content string `json:"content"`
				} `json:"elements"`
			} `json:"body"`
		} `json:"card"`
	}
	if err := json.Unmarshal(payload, &msg); err != nil {
		t.Fatalf("卡片 JSON 非法: %v", err)
	}
	if msg.MsgType != "interactive" || msg.Card.Schema != "2.0" {
		t.Fatalf("应为卡片 2.0 交互消息: msgType=%s schema=%s", msg.MsgType, msg.Card.Schema)
	}
	if msg.Card.Header.Template != "red" {
		t.Fatalf("header 模板应随级别变红，实际 %s", msg.Card.Header.Template)
	}
	if len(msg.Card.Header.TextTagList) != 2 || msg.Card.Header.TextTagList[0].Color != "red" {
		t.Fatalf("标题徽章缺失: %+v", msg.Card.Header.TextTagList)
	}
	if msg.Card.Header.Subtitle == nil || msg.Card.Header.Subtitle.Content != "14 条告警 → 1 条通知" {
		t.Fatalf("副标题降噪效果缺失: %+v", msg.Card.Header.Subtitle)
	}
	joined := ""
	for _, el := range msg.Card.Body.Elements {
		joined += el.Content + "\n"
	}
	for _, want := range []string{
		"<text_tag color='orange'>警告</text_tag>",
		"<font color='red'>100%</font>",
		"NodeFilesystemUsage",
		"192.168.2.170:9100",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("卡片正文缺少 %q: %s", want, joined)
		}
	}
}
