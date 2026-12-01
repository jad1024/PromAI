package ai

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestNewStreamHTTPClientNoHardTimeout 验证流式客户端不再设置固定总超时，
// 而是只用 ResponseHeaderTimeout 限制首字节等待 —— 这是避免 reasoning 模型
// SSE 流被 120s 硬超时误杀的关键。
func TestNewStreamHTTPClientNoHardTimeout(t *testing.T) {
	c := newStreamHTTPClient("")
	if c.Timeout != 0 {
		t.Fatalf("流式客户端不应设置 Client.Timeout，当前=%v", c.Timeout)
	}
	tr, ok := c.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("Transport 类型异常: %T", c.Transport)
	}
	if tr.ResponseHeaderTimeout != 60*time.Second {
		t.Fatalf("ResponseHeaderTimeout 应为 60s，当前=%v", tr.ResponseHeaderTimeout)
	}
}

// TestStreamSimplePropagatesContext 验证 StreamSimple 把 opts.Ctx 透传到 provider 的
// StreamOptions，从而使外层无头分析超时能真正取消 HTTP 请求。
// 用 httptest 起一个 SSE 服务端：写入响应头后阻塞，直到客户端 context 取消。
func TestStreamSimplePropagatesContext(t *testing.T) {
	const cancelAfter = 300 * time.Millisecond

	requestDone := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(requestDone)
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		// 只写首字节，然后等待客户端断开
		_, _ = w.Write([]byte("data: {\"choices\":[]}\n\n"))
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		<-r.Context().Done() // 客户端取消后，服务端请求 context 也会结束
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), cancelAfter)
	defer cancel()

	model := &BaseModel{
		ID:       "test-model",
		Name:     "test",
		API:      ApiOpenAICompletions,
		Provider: ProviderOpenAI,
		BaseURL:  srv.URL,
		APIKey:   "test-key",
	}

	provider := NewOpenAICompletionsApiProvider()
	stream := provider.StreamSimple(model, Context{
		SystemPrompt: "test",
		Messages:     []Message{},
	}, &SimpleStreamOptions{
		StreamOptions: StreamOptions{
			Ctx:    ctx,
			APIKey: "test-key",
		},
	})

	// 消费事件直到流结束；context 取消后 processStream 应读到错误并结束。
	start := time.Now()
	for range stream.Events() {
	}
	elapsed := time.Since(start)

	select {
	case <-requestDone:
	case <-time.After(2 * time.Second):
		t.Fatal("客户端 context 取消后，服务端请求未感知到断开 —— Ctx 未正确传递")
	}

	// 应在取消后很快结束，而不是等到某个固定 120s 超时
	if elapsed > 3*time.Second {
		t.Fatalf("流结束耗时过长=%v，疑似未响应 context 取消", elapsed)
	}
	result := stream.Result()
	if result == nil || result.ErrorMessage == "" {
		t.Fatalf("取消后应返回带错误的 AssistantMessage，当前=%+v", result)
	}
	if !strings.Contains(strings.ToLower(result.ErrorMessage), "取消") &&
		!strings.Contains(strings.ToLower(result.ErrorMessage), "deadline") &&
		!strings.Contains(strings.ToLower(result.ErrorMessage), "canceled") {
		t.Fatalf("错误信息应表明取消/超时，当前=%q", result.ErrorMessage)
	}
}

// TestStreamCtxErrClassification 验证 context 类错误被正确识别分类。
func TestStreamCtxErrClassification(t *testing.T) {
	cases := []struct {
		err  error
		want string
	}{
		{context.DeadlineExceeded, "请求超时"},
		{context.Canceled, "请求被取消"},
		{errors.New("context deadline exceeded (Client.Timeout while reading body)"), "请求超时"},
		{errors.New("read: connection reset by peer"), ""},
		{nil, ""},
	}
	for _, tc := range cases {
		if got := streamCtxErr(tc.err); got != tc.want {
			t.Fatalf("streamCtxErr(%v)=%q, want=%q", tc.err, got, tc.want)
		}
	}
}
