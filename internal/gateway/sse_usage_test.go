package gateway

import (
	"strings"
	"testing"

	"llmstack/internal/models"
)

func TestSSEUsageCollectorLongStream(t *testing.T) {
	var c sseUsageCollector
	// 超过旧的 1MB 上限后再到达 usage 事件，且事件跨多次 Write 分包。
	for i := 0; i < 1400; i++ {
		c.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"" +
			strings.Repeat("x", 800) + "\"}}]}\n\n"))
	}
	usageLine := "data: {\"choices\":[],\"usage\":{\"prompt_tokens\":321,\"completion_tokens\":45}}\n\n"
	c.Write([]byte(usageLine[:17]))
	c.Write([]byte(usageLine[17:]))

	l := &models.RequestLog{}
	parseUsageFromSSE(c.Bytes(), l)
	if l.PromptTokens != 321 || l.CompletionTokens != 45 || l.TotalTokens != 366 {
		t.Fatalf("usage = %d/%d/%d, want 321/45/366", l.PromptTokens, l.CompletionTokens, l.TotalTokens)
	}
}

func TestSSEUsageCollectorKeepsOnlyUsageLines(t *testing.T) {
	var c sseUsageCollector
	c.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"hello\"}}]}\n\n"))
	if got := string(c.Bytes()); got != "" {
		t.Fatalf("non-usage data should not be retained, got %q", got)
	}
	c.Write([]byte("data: {\"usage\":{\"input_tokens\":7,\"output_tokens\":3}}"))
	l := &models.RequestLog{}
	parseUsageFromSSE(c.Bytes(), l)
	if l.PromptTokens != 7 || l.CompletionTokens != 3 {
		t.Fatalf("anthropic-style usage = %d/%d, want 7/3", l.PromptTokens, l.CompletionTokens)
	}
}
