package agent

import (
	"context"
	"testing"

	"github.com/jay-y/pi/pkg/ai"
)

// TestAgentLoopMaxTurns 验证 MaxTurns 能终止「工具调用 -> 再请求」死循环，
// 并在 AgentEventEnd 中透出累计 usage、轮次数与 max_turns 终止原因。
func TestAgentLoopMaxTurns(t *testing.T) {
	// 构造一个永远返回 toolCall 的 mock streamFn，模拟模型陷入工具循环。
	mockStream := func(model ai.Model, ctx ai.Context, opts *ai.SimpleStreamOptions) (*ai.AssistantMessageEventStream, error) {
		stream := ai.NewAssistantMessageEventStream()
		go func() {
			msg := ai.NewAssistantMessage(model.GetAPI(), model.GetProvider(), model.GetID())
			msg.StopReason = ai.StopReasonToolUse
			msg.Usage = ai.Usage{Input: 100, Output: 20, TotalTokens: 120}
			msg.Content = []ai.ContentBlock{ai.NewToolCall("call_1", "dummy_tool", map[string]any{})}
			stream.Push(&ai.AssistantMessageEventDone{
				Type: "done", Reason: ai.StopReasonToolUse, Message: msg,
			})
		}()
		return stream, nil
	}

	model := &ai.BaseModel{ID: "test-model", API: ai.ApiOpenAICompletions, Provider: ai.ProviderOpenAI}
	cfg := AgentLoopConfig{
		Model:            model,
		ConvertToLLM:     func(m []ai.Message) ([]ai.Message, error) { return m, nil },
		MaxTurns:         3,
		MaxRetryDelayMs:  1,
	}
	ctx := AgentContext{SystemPrompt: "test", Tools: []AgentTool{}}

	stream := AgentLoop([]ai.Message{ai.NewUserMessage("go")}, ctx, cfg, context.Background(), mockStream)

	var end *AgentEventEnd
	for ev := range stream.Events() {
		if e, ok := ev.(*AgentEventEnd); ok {
			end = e
		}
	}
	if end == nil {
		t.Fatal("no AgentEventEnd received")
	}
	if end.StopReason != "max_turns" {
		t.Fatalf("expected stop reason max_turns, got %q", end.StopReason)
	}
	if end.Turns != 3 {
		t.Fatalf("expected 3 turns, got %d", end.Turns)
	}
	if end.Usage.Input != 300 || end.Usage.Output != 60 || end.Usage.TotalTokens != 360 {
		t.Fatalf("unexpected accumulated usage: %+v", end.Usage)
	}
}

// TestAgentLoopNoLimitByDefault 验证 MaxTurns=0 时不因轮次终止（模型返回 stop 正常结束）。
func TestAgentLoopNoLimitByDefault(t *testing.T) {
	mockStream := func(model ai.Model, ctx ai.Context, opts *ai.SimpleStreamOptions) (*ai.AssistantMessageEventStream, error) {
		stream := ai.NewAssistantMessageEventStream()
		go func() {
			msg := ai.NewAssistantMessage(model.GetAPI(), model.GetProvider(), model.GetID())
			msg.StopReason = ai.StopReasonStop
			msg.Usage = ai.Usage{Input: 10, Output: 5, TotalTokens: 15}
			msg.Content = []ai.ContentBlock{ai.NewTextContentBlock("done")}
			stream.Push(&ai.AssistantMessageEventDone{
				Type: "done", Reason: ai.StopReasonStop, Message: msg,
			})
		}()
		return stream, nil
	}

	model := &ai.BaseModel{ID: "test-model", API: ai.ApiOpenAICompletions, Provider: ai.ProviderOpenAI}
	cfg := AgentLoopConfig{
		Model:        model,
		ConvertToLLM: func(m []ai.Message) ([]ai.Message, error) { return m, nil },
	}
	ctx := AgentContext{SystemPrompt: "test", Tools: []AgentTool{}}
	stream := AgentLoop([]ai.Message{ai.NewUserMessage("go")}, ctx, cfg, context.Background(), mockStream)

	var end *AgentEventEnd
	for ev := range stream.Events() {
		if e, ok := ev.(*AgentEventEnd); ok {
			end = e
		}
	}
	if end == nil {
		t.Fatal("no AgentEventEnd received")
	}
	if end.StopReason != "" {
		t.Fatalf("expected empty stop reason, got %q", end.StopReason)
	}
	if end.Turns != 1 {
		t.Fatalf("expected 1 turn, got %d", end.Turns)
	}
	if end.Usage.TotalTokens != 15 {
		t.Fatalf("unexpected usage: %+v", end.Usage)
	}
}
