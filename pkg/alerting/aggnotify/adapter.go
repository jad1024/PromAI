// Package aggnotify 实现"告警聚合适配器"：把短时间内同类的原始告警事件
// 收集到窗口，窗口结束后合并成一张卡片，通过可插拔的通知适配器推送。
//
// 设计要点：
//   - Adapter 为渠道适配器接口，按 ChannelType 注册；内置 feishu / text（钉钉、企微、webhook）。
//   - Engine 负责窗口聚合与 flush，不关心具体渠道协议。
//   - AI 根因分析由规则上的 AIAnalysisEnabled 独立开关控制，关闭时纯聚合、零 token。
package aggnotify

import (
	"context"
	"encoding/json"
	"fmt"
	"log"

	"PromAI/pkg/database"
	"PromAI/pkg/notify"
)

// AggregateCard 聚合卡片：引擎渲染好的内容，交给适配器按渠道发送。
type AggregateCard struct {
	Title          string                    // 卡片标题（含规则名与通知条数）
	HeaderTemplate string                    // 飞书 header 颜色：red/orange/blue
	HeaderTags     []notify.AggCardHeaderTag // 卡片 2.0 标题后缀徽章（级别/通知条数）
	Meta           []notify.AggCardKV        // 元信息（两列网格：窗口/降噪/规模/级别）
	Groups         []notify.AggCardGroup     // 分组明细（alertname 一次 + 实例/值 + 热力色）
	PlainText      string                    // 非卡片渠道的纯文本
	AISummary      string                    // AI 根因分析（可为空）
}

// Adapter 通知渠道适配器：把聚合卡片投递到具体渠道。
type Adapter interface {
	// ChannelType 对应 NotificationChannel.ChannelType（feishu/dingtalk/wechat_work/webhook）
	ChannelType() string
	Send(ctx context.Context, ch *database.NotificationChannel, card *AggregateCard) error
}

var registry = map[string]Adapter{}

// Register 注册渠道适配器（同名覆盖）。
func Register(a Adapter) {
	registry[a.ChannelType()] = a
}

// Get 按渠道类型取适配器，未注册返回 nil。
func Get(channelType string) Adapter {
	return registry[channelType]
}

// RegisteredTypes 返回已注册的渠道类型（供前端/日志展示）。
func RegisteredTypes() []string {
	out := make([]string, 0, len(registry))
	for k := range registry {
		out = append(out, k)
	}
	return out
}

// feishuAdapter 飞书互动卡片适配器
type feishuAdapter struct{}

func (feishuAdapter) ChannelType() string { return "feishu" }
func (feishuAdapter) Send(ctx context.Context, ch *database.NotificationChannel, card *AggregateCard) error {
	var cfg notify.FeishuConfig
	if err := decodeConfig(ch.ConfigJSON, &cfg); err != nil {
		return err
	}
	return notify.SendFeishuAggregationCard(ctx, cfg, card.Title, card.HeaderTemplate, card.HeaderTags, card.Meta, card.Groups, card.AISummary)
}

// textAdapter 纯文本适配器（钉钉 / 企业微信 / webhook）
type textAdapter struct{ channelType string }

func (a textAdapter) ChannelType() string { return a.channelType }
func (a textAdapter) Send(ctx context.Context, ch *database.NotificationChannel, card *AggregateCard) error {
	text := card.PlainText
	if card.AISummary != "" {
		text += "\n\n【AI 根因分析】\n" + card.AISummary
	}
	switch a.channelType {
	case "dingtalk":
		var cfg notify.DingtalkConfig
		if err := decodeConfig(ch.ConfigJSON, &cfg); err != nil {
			return err
		}
		return notify.SendDingtalkText(ctx, cfg, card.Title, text)
	case "wechat_work":
		var cfg notify.WeChatWorkConfig
		if err := decodeConfig(ch.ConfigJSON, &cfg); err != nil {
			return err
		}
		return notify.SendWeChatWorkText(ctx, cfg, card.Title, text)
	case "webhook":
		var cfg notify.WebhookConfig
		if err := decodeConfig(ch.ConfigJSON, &cfg); err != nil {
			return err
		}
		return notify.SendWebhookText(ctx, cfg, card.Title, text)
	default:
		return fmt.Errorf("渠道类型 %s 无对应适配器", a.channelType)
	}
}

// decodeConfig 解析渠道配置（AfterFind 已解密敏感字段）
func decodeConfig(raw string, out interface{}) error {
	if raw == "" {
		return nil
	}
	return json.Unmarshal([]byte(raw), out)
}

func init() {
	Register(feishuAdapter{})
	Register(textAdapter{channelType: "dingtalk"})
	Register(textAdapter{channelType: "wechat_work"})
	Register(textAdapter{channelType: "webhook"})
	log.Printf("[AggNotify] 已注册渠道适配器: %v", RegisteredTypes())
}
