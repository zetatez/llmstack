package gateway

import (
	"encoding/json"
	"html"
	"regexp"
	"strings"
)

const (
	dsmlOpen   = "<\uFF5CDSML\uFF5C"
	dsmlClose  = "</\uFF5CDSML\uFF5C"
	dsmlCallsO = dsmlOpen + " calls>"
	dsmlCallsC = dsmlClose + " calls>"
	dsmlInvO   = dsmlOpen + " invoke"
	dsmlInvC   = dsmlClose + " invoke>"
	dsmlParO   = dsmlOpen + " parameter"
	dsmlParC   = dsmlClose + " parameter>"
)

type normalizedCall struct {
	CallID    string
	Name      string
	Arguments string
}

type normalizedSegment struct {
	Text string
	Call *normalizedCall
}

var dsmlAttrRe = regexp.MustCompile(`([A-Za-z_][A-Za-z0-9_-]*)\s*=\s*"([^"]*)"`)

func dsmlAttrs(s string) map[string]string {
	out := map[string]string{}
	for _, m := range dsmlAttrRe.FindAllStringSubmatch(s, -1) {
		if len(m) == 3 {
			out[m[1]] = html.UnescapeString(m[2])
		}
	}
	return out
}

func dsmlArguments(params map[string]any) string {
	if len(params) == 0 {
		return "{}"
	}
	b, err := json.Marshal(params)
	if err != nil {
		return "{}"
	}
	return string(b)
}

// parseDSMLContent converts DeepSeek DSML text calls to normalized calls while
// keeping ordinary assistant text. Malformed/truncated DSML is dropped so
// control markers are never exposed to clients.
func parseDSMLContent(content string) []normalizedSegment {
	content = strings.ReplaceAll(content, "<|DSML|", dsmlOpen)
	content = strings.ReplaceAll(content, "</|DSML|", dsmlClose)
	var segs []normalizedSegment
	addText := func(s string) {
		if s != "" && strings.TrimSpace(s) != "" {
			segs = append(segs, normalizedSegment{Text: s})
		}
	}
	pos, textStart := 0, 0
	for pos < len(content) {
		idx := strings.Index(content[pos:], dsmlOpen)
		if idx < 0 {
			break
		}
		idx += pos
		addText(content[textStart:idx])
		rest := content[idx:]
		if strings.HasPrefix(rest, dsmlCallsC) {
			pos, textStart = idx+len(dsmlCallsC), idx+len(dsmlCallsC)
			continue
		}
		if !strings.HasPrefix(rest, dsmlCallsO) {
			gt := strings.IndexByte(rest, '>')
			if gt < 0 {
				pos, textStart = len(content), len(content)
				break
			}
			pos, textStart = idx+gt+1, idx+gt+1
			continue
		}
		blockStart := idx + len(dsmlCallsO)
		closeRel := strings.Index(content[blockStart:], dsmlCallsC)
		if closeRel < 0 {
			pos, textStart = len(content), len(content)
			break
		}
		blockEnd := blockStart + closeRel
		block := content[blockStart:blockEnd]
		p := 0
		for {
			invRel := strings.Index(block[p:], dsmlInvO)
			if invRel < 0 {
				break
			}
			invStart := p + invRel
			openRel := strings.IndexByte(block[invStart:], '>')
			if openRel < 0 {
				break
			}
			openEnd := invStart + openRel + 1
			invAttrs := dsmlAttrs(block[invStart+len(dsmlInvO) : openEnd-1])
			invCloseRel := strings.Index(block[openEnd:], dsmlInvC)
			if invCloseRel < 0 {
				break
			}
			invEnd := openEnd + invCloseRel
			body := block[openEnd:invEnd]
			params := map[string]any{}
			malformed := false
			q := 0
			for {
				parRel := strings.Index(body[q:], dsmlParO)
				if parRel < 0 {
					break
				}
				parStart := q + parRel
				parOpen := strings.IndexByte(body[parStart:], '>')
				if parOpen < 0 {
					malformed = true
					break
				}
				parOpenEnd := parStart + parOpen + 1
				pat := dsmlAttrs(body[parStart+len(dsmlParO) : parOpenEnd-1])
				parCloseRel := strings.Index(body[parOpenEnd:], dsmlParC)
				if parCloseRel < 0 {
					malformed = true
					break
				}
				parEnd := parOpenEnd + parCloseRel
				val := body[parOpenEnd:parEnd]
				name := pat["name"]
				if name == "" {
					malformed = true
					break
				}
				if strings.EqualFold(pat["string"], "false") {
					var v any
					if json.Unmarshal([]byte(val), &v) == nil {
						params[name] = v
					} else {
						params[name] = val
					}
				} else {
					params[name] = html.UnescapeString(val)
				}
				q = parEnd + len(dsmlParC)
			}
			if !malformed {
				if name := invAttrs["name"]; name != "" {
					segs = append(segs, normalizedSegment{Call: &normalizedCall{
						CallID:    "call_" + randHex(10),
						Name:      name,
						Arguments: dsmlArguments(params),
					}})
				}
			}
			p = invEnd + len(dsmlInvC)
		}
		pos, textStart = blockEnd+len(dsmlCallsC), blockEnd+len(dsmlCallsC)
	}
	if textStart < len(content) {
		addText(content[textStart:])
	}
	return segs
}

type chatToolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	} `json:"function"`
}

func chatArgsString(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return "{}"
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		if strings.TrimSpace(s) == "" || !json.Valid([]byte(s)) {
			return "{}"
		}
		return s
	}
	t := strings.TrimSpace(string(raw))
	if t == "" || !json.Valid([]byte(t)) {
		return "{}"
	}
	return t
}

func normalizeStructuredCalls(calls []chatToolCall) []*normalizedCall {
	out := make([]*normalizedCall, 0, len(calls))
	for _, c := range calls {
		if c.Function.Name == "" {
			continue
		}
		id := c.ID
		if id == "" {
			id = "call_" + randHex(10)
		}
		out = append(out, &normalizedCall{
			CallID:    id,
			Name:      c.Function.Name,
			Arguments: chatArgsString(c.Function.Arguments),
		})
	}
	return out
}

func functionCallItem(c *normalizedCall) map[string]any {
	args := c.Arguments
	if args == "" {
		args = "{}"
	}
	return map[string]any{
		"id": "fc_" + randHex(10), "type": "function_call", "status": "completed",
		"call_id": c.CallID, "name": c.Name, "arguments": args,
	}
}
