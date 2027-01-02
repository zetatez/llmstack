package gateway

import (
	"encoding/json"
	"strings"
	"testing"

	"llmstack/internal/models"
)

// TestCodexResponsesToChatDeveloperAndContentParts ensures Codex-style
// Responses requests can be consumed by chat/completions-only upstreams such
// as DeepSeek: developer role is downgraded and text parts are flattened.
func TestCodexResponsesToChatDeveloperAndContentParts(t *testing.T) {
	body := `{
		"model":"deepseek-v4.1-flash",
		"instructions":"system instruction",
		"input":[
			{"type":"message","role":"developer","content":[{"type":"input_text","text":"dev rules"}]},
			{"type":"message","role":"user","content":[
				{"type":"input_text","text":"hello "},
				{"type":"input_text","text":"world"},
				{"type":"input_image","image_url":"https://example.com/a.png"},
				{"type":"input_file","filename":"spec.md"}
			]}
		],
		"tools":[{"type":"function","name":"exec","description":"run","parameters":{"type":"object","properties":{"cmd":{"type":"string"}}}}],
		"tool_choice":{"type":"function","name":"exec"},
		"parallel_tool_calls":false,
		"max_output_tokens":128,
		"text":{"format":{"type":"json_schema","name":"answer","strict":true,"schema":{"type":"object"}}},
		"reasoning":{"effort":"medium"},
		"stream":true
	}`
	var rb responsesBody
	if err := json.Unmarshal([]byte(body), &rb); err != nil {
		t.Fatal(err)
	}
	out, err := responsesToChat(rb)
	if err != nil {
		t.Fatal(err)
	}
	var chat map[string]any
	if err := json.Unmarshal(out, &chat); err != nil {
		t.Fatal(err)
	}
	msgs := chat["messages"].([]any)
	if len(msgs) != 3 {
		t.Fatalf("want system/developer-as-system/user, got %d: %s", len(msgs), out)
	}
	if msgs[0].(map[string]any)["role"] != "system" || msgs[1].(map[string]any)["role"] != "system" {
		t.Fatalf("roles not translated: %s", out)
	}
	content, _ := msgs[2].(map[string]any)["content"].(string)
	for _, want := range []string{"hello world", "[image: https://example.com/a.png]", "[file: spec.md]"} {
		if !strings.Contains(content, want) {
			t.Fatalf("content missing %q: %q", want, content)
		}
	}
	if chat["max_tokens"] != float64(128) || chat["reasoning_effort"] != "medium" || chat["stream"] != true {
		t.Fatalf("compat fields wrong: %s", out)
	}
	if _, ok := chat["response_format"]; !ok {
		t.Fatalf("text.format json_schema should become response_format: %s", out)
	}
}

func TestCodexResponsesNonStreamingDeepSeekToolOutput(t *testing.T) {
	chat := []byte(`{
		"id":"chatcmpl-deepseek",
		"model":"deepseek-v4.1-flash",
		"created":123,
		"choices":[{"index":0,"message":{"role":"assistant","content":"thinking text","reasoning_content":"reason","tool_calls":[{"id":"call_1","type":"function","function":{"name":"exec","arguments":"{\"cmd\":\"pwd\"}"}}]},"finish_reason":"tool_calls"}]
	}`)
	out := chatToResponse(chat, "deepseek-v4.1-flash", "deepseek-v4.1-flash", &models.RequestLog{PromptTokens: 1, CompletionTokens: 2, TotalTokens: 3})
	var resp map[string]any
	if err := json.Unmarshal(out, &resp); err != nil {
		t.Fatal(err)
	}
	output := resp["output"].([]any)
	if len(output) < 2 {
		t.Fatalf("want message+function_call, got %s", out)
	}
	joined := string(out)
	for _, want := range []string{`"type":"message"`, `"type":"function_call"`, `"name":"exec"`, `"call_id":"call_1"`} {
		if !strings.Contains(joined, want) {
			t.Fatalf("response missing %q: %s", want, out)
		}
	}
}

// Codex parallel tool calls arrive as consecutive function_call items; they
// must become one assistant message with multiple tool_calls for DeepSeek and
// other chat/completions-compatible upstreams.
func TestCodexResponsesMergesAdjacentAssistantToolCalls(t *testing.T) {
	body := `{
		"model":"deepseek-v4.1-flash",
		"input":[
			{"type":"message","role":"user","content":"run both"},
			{"type":"message","role":"assistant","content":"working"},
			{"type":"function_call","call_id":"call_1","name":"exec","arguments":"{\"cmd\":\"pwd\"}"},
			{"type":"function_call","call_id":"call_2","name":"read","arguments":"{\"path\":\"a.go\"}"},
			{"type":"function_call_output","call_id":"call_1","output":"/tmp"},
			{"type":"function_call_output","call_id":"call_2","output":"package main"}
		]
	}`
	var rb responsesBody
	if err := json.Unmarshal([]byte(body), &rb); err != nil {
		t.Fatal(err)
	}
	out, err := responsesToChat(rb)
	if err != nil {
		t.Fatal(err)
	}
	var chat map[string]any
	if err := json.Unmarshal(out, &chat); err != nil {
		t.Fatal(err)
	}
	msgs := chat["messages"].([]any)
	if len(msgs) != 4 {
		t.Fatalf("want user + merged assistant + 2 tool messages, got %d: %s", len(msgs), out)
	}
	assistant := msgs[1].(map[string]any)
	if assistant["role"] != "assistant" || assistant["content"] != "working" {
		t.Fatalf("assistant merge lost content: %s", out)
	}
	calls, _ := assistant["tool_calls"].([]any)
	if len(calls) != 2 {
		t.Fatalf("want 2 merged tool_calls, got %d: %s", len(calls), out)
	}
}
