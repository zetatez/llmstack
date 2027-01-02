package gateway

import (
	"encoding/json"
	"strings"
	"testing"

	"llmstack/internal/models"
)

func decodeSSE(b []byte) []map[string]any {
	var out []map[string]any
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "data:") || line == "data: [DONE]" {
			continue
		}
		var m map[string]any
		if json.Unmarshal([]byte(strings.TrimSpace(strings.TrimPrefix(line, "data:"))), &m) == nil {
			out = append(out, m)
		}
	}
	return out
}

func TestDSMLParserSingleAndMultiple(t *testing.T) {
	ds := "<\uFF5CDSML\uFF5C"
	dc := "</\uFF5CDSML\uFF5C"
	content := "before " +
		ds + " calls>\n" + ds + " invoke name=\"exec_command\">\n" +
		ds + " parameter name=\"cmd\" string=\"true\">echo \"x\"" + dc + " parameter>\n" +
		ds + " parameter name=\"yield\" string=\"false\">100" + dc + " parameter>\n" +
		dc + " invoke>\n" + ds + " invoke name=\"read\">" + dc + " invoke>\n" +
		dc + " calls> after"
	segs := parseDSMLContent(content)
	var calls []*normalizedCall
	var texts []string
	for _, s := range segs {
		if s.Call != nil {
			calls = append(calls, s.Call)
		} else {
			texts = append(texts, s.Text)
		}
	}
	if len(calls) != 2 {
		t.Fatalf("want 2 calls, got %d: %#v", len(calls), segs)
	}
	if calls[0].Name != "exec_command" || calls[1].Name != "read" {
		t.Fatalf("names: %#v", calls)
	}
	var args map[string]any
	if err := json.Unmarshal([]byte(calls[0].Arguments), &args); err != nil || args["cmd"] != `echo "x"` || args["yield"] != float64(100) {
		t.Fatalf("args: %s err=%v", calls[0].Arguments, err)
	}
	if calls[1].Arguments != "{}" {
		t.Fatalf("missing params should be {}: %s", calls[1].Arguments)
	}
	if len(texts) != 2 || texts[0] != "before " || texts[1] != " after" {
		t.Fatalf("texts should be preserved: %#v", texts)
	}
}

func TestDSMLParserUnicodeAndMalformedFailClosed(t *testing.T) {
	ds := "<\uFF5CDSML\uFF5C"
	dc := "</\uFF5CDSML\uFF5C"
	content := "ok " + ds + " calls>" + ds + " invoke name=\"f\">" +
		ds + " parameter name=\"v\" string=\"true\">中文 \u4e2d" + dc + " parameter>" +
		dc + " invoke>" + dc + " calls> tail"
	segs := parseDSMLContent(content)
	if len(segs) != 3 || segs[1].Call == nil || segs[1].Call.Name != "f" {
		t.Fatalf("unicode parse: %#v", segs)
	}
	if !strings.Contains(segs[1].Call.Arguments, "中文") {
		t.Fatalf("unicode args: %s (segs=%#v)", segs[1].Call.Arguments, segs)
	}
	for _, bad := range []string{
		ds + " calls>" + ds + " invoke name=\"x\">truncated",
		"hello " + ds + " invoke name=\"x\">oops",
		ds + " calls>" + ds + " invoke name=\"x\">" + ds + " parameter name=\"a\">unterminated" + dc + " invoke>" + dc + " calls>",
	} {
		got := parseDSMLContent(bad)
		for _, s := range got {
			if s.Call != nil {
				t.Fatalf("malformed DSML must not produce calls: %q -> %#v", bad, got)
			}
			if strings.Contains(s.Text, ds) || strings.Contains(s.Text, dc) || strings.Contains(s.Text, "DSML") {
				t.Fatalf("DSML marker leaked from %q: %#v", bad, got)
			}
		}
	}
}

func TestChatToResponseDSMLAndStructuredTools(t *testing.T) {
	ds := "<\uFF5CDSML\uFF5C"
	dc := "</\uFF5CDSML\uFF5C"
	dsml := "I will run it. " + ds + " calls>" + ds + " invoke name=\"exec_command\">" +
		ds + " parameter name=\"cmd\" string=\"true\">ls" + dc + " parameter>" +
		dc + " invoke>" + dc + " calls>"
	chatMap := map[string]any{
		"id": "chatcmpl-1", "model": "m", "created": 1,
		"choices": []any{map[string]any{"index": 0, "message": map[string]any{
			"role": "assistant", "content": dsml, "reasoning_content": "think",
			"tool_calls": []any{map[string]any{
				"id": "call_up", "type": "function",
				"function": map[string]any{"name": "other", "arguments": `{"a":"中"}`},
			}},
		}}},
	}
	b, _ := json.Marshal(chatMap)
	out := chatToResponse(b, "disp", "up", &models.RequestLog{PromptTokens: 1, CompletionTokens: 2, TotalTokens: 3})
	if strings.Contains(string(out), "DSML") || strings.Contains(string(out), "\uFF5C") {
		t.Fatalf("DSML leaked: %s", out)
	}
	var resp map[string]any
	if err := json.Unmarshal(out, &resp); err != nil {
		t.Fatal(err)
	}
	output := resp["output"].([]any)
	if len(output) != 3 {
		t.Fatalf("want message + 2 function_calls, got %d: %s", len(output), out)
	}
	msg := output[0].(map[string]any)
	if msg["type"] != "message" || !strings.Contains(string(out), "I will run it.") {
		t.Fatalf("message missing: %s", out)
	}
	fc0 := output[1].(map[string]any)
	fc1 := output[2].(map[string]any)
	if fc0["type"] != "function_call" || fc0["name"] != "exec_command" || fc0["call_id"] == "" || !strings.Contains(fc0["arguments"].(string), `"ls"`) {
		t.Fatalf("dsml call bad: %#v", fc0)
	}
	if fc1["type"] != "function_call" || fc1["call_id"] != "call_up" || !strings.Contains(fc1["arguments"].(string), "中") {
		t.Fatalf("structured call bad: %#v", fc1)
	}
	usage := resp["usage"].(map[string]any)
	if usage["input_tokens"] != float64(1) || usage["output_tokens"] != float64(2) {
		t.Fatalf("usage: %v", usage)
	}
}

func TestChatToResponsePlainAndEmptyStillMessage(t *testing.T) {
	for _, content := range []string{"plain text", ""} {
		b, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{
			"index": 0, "message": map[string]any{"role": "assistant", "content": content},
		}}})
		out := chatToResponse(b, "d", "u", &models.RequestLog{})
		var resp map[string]any
		_ = json.Unmarshal(out, &resp)
		output := resp["output"].([]any)
		if len(output) != 1 || output[0].(map[string]any)["type"] != "message" {
			t.Fatalf("content %q -> %s", content, out)
		}
		if strings.Contains(string(out), "function_call") || strings.Contains(string(out), "DSML") {
			t.Fatalf("unexpected tool/DSML: %s", out)
		}
	}
}

func TestResponsesSSEDSMLToolEvents(t *testing.T) {
	ds := "<\uFF5CDSML\uFF5C"
	dc := "</\uFF5CDSML\uFF5C"
	var buf strings.Builder
	r := &responsesSSE{sw: &sseEmitter{w: &buf}}
	line1 := "reasoning"
	line2 := "before " + ds + " calls>" + ds + " invoke name=\"exec_command\">" + ds + " parameter name=\"cmd\" string=\"true\">pwd" + dc + " parameter>" + dc + " invoke>" + dc + " calls>"
	chunk1, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"reasoning_content": "r", "content": line1}}}})
	chunk2, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"content": line2}}}})
	r.ingestFrame([]byte("data: " + string(chunk1) + "\n\n"))
	r.ingestFrame([]byte("data: " + string(chunk2) + "\n\n"))
	r.finalize("up")
	s := buf.String()
	for _, want := range []string{
		"reasoning_summary_text.delta", "output_item.added", "content_part.added",
		"output_text.delta", "function_call_arguments.delta", "function_call_arguments.done",
		"output_item.done", `"type":"function_call"`, `"name":"exec_command"`, `"call_id":`,
		"before ", "pwd",
	} {
		if !strings.Contains(s, want) {
			t.Fatalf("missing %q in stream:\n%s", want, s)
		}
	}
	if strings.Contains(s, "DSML") || strings.Contains(s, "\uFF5C") {
		t.Fatalf("DSML leaked in stream: %s", s)
	}
	out := r.buildOutput()
	if len(out) != 3 {
		t.Fatalf("want reasoning + message + function_call, got %d: %#v", len(out), out)
	}
}

func TestResponsesSSEStructuredToolCallsAndParameters(t *testing.T) {
	var buf strings.Builder
	r := &responsesSSE{sw: &sseEmitter{w: &buf}}
	for _, p := range []string{
		`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"exec","arguments":"{\"cmd\":"}}]}}]}`,
		`{"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"ls\"}"}}]}}]}`,
		`{"choices":[{"delta":{"tool_calls":[{"index":1,"id":"call_2","function":{"name":"read","arguments":""}}]}}]}`,
	} {
		r.ingestFrame([]byte("data: " + p + "\n\n"))
	}
	r.finalize("up")
	out := r.buildOutput()
	if len(out) != 2 {
		t.Fatalf("want 2 function calls, got %d: %#v", len(out), out)
	}
	fc := out[0].(map[string]any)
	if fc["type"] != "function_call" || fc["call_id"] != "call_1" || fc["name"] != "exec" || fc["arguments"] != `{"cmd":"ls"}` {
		t.Fatalf("first call: %#v", fc)
	}
	fc2 := out[1].(map[string]any)
	if fc2["call_id"] != "call_2" || fc2["arguments"] != "{}" {
		t.Fatalf("second call: %#v", fc2)
	}
	events := decodeSSE([]byte(buf.String()))
	var added, delta, done, itemDone int
	for _, e := range events {
		switch e["type"] {
		case "response.output_item.added":
			added++
		case "response.function_call_arguments.delta":
			delta++
		case "response.function_call_arguments.done":
			done++
		case "response.output_item.done":
			itemDone++
		}
	}
	if added != 2 || delta != 2 || done != 2 || itemDone != 2 {
		t.Fatalf("event counts added=%d delta=%d done=%d itemDone=%d", added, delta, done, itemDone)
	}
}

func TestResponsesToChatToolsAndToolOutputs(t *testing.T) {
	body := `{"model":"m","input":[{"type":"message","role":"user","content":"hi"},{"type":"function_call","call_id":"call_1","name":"exec","arguments":"{\"cmd\":\"ls\"}"},{"type":"function_call_output","call_id":"call_1","output":"ok"}],"tools":[{"type":"function","name":"exec","description":"run","parameters":{"type":"object","properties":{"cmd":{"type":"string"}}}}],"tool_choice":{"type":"function","name":"exec"},"parallel_tool_calls":false,"reasoning":{"effort":"low"},"stream":true}`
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
		t.Fatalf("want user/assistant/tool messages, got %d: %s", len(msgs), out)
	}
	if msgs[1].(map[string]any)["role"] != "assistant" || msgs[2].(map[string]any)["role"] != "tool" || msgs[2].(map[string]any)["tool_call_id"] != "call_1" {
		t.Fatalf("tool history translation: %s", out)
	}
	tools := chat["tools"].([]any)
	fn := tools[0].(map[string]any)["function"].(map[string]any)
	if fn["name"] != "exec" {
		t.Fatalf("tools: %s", out)
	}
	if chat["reasoning_effort"] != "low" || chat["parallel_tool_calls"] != false {
		t.Fatalf("reasoning/parallel: %s", out)
	}
	if _, ok := chat["tool_choice"]; !ok {
		t.Fatalf("tool_choice missing: %s", out)
	}
}
