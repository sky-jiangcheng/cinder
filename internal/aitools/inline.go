package aitools

import (
	"encoding/json"
	"strconv"
	"strings"

	"repotory/internal/aiclient"
)

const (
	inlineOpen  = "<tool_call>"
	inlineClose = "</tool_call>"
	paramClose  = "</parameter>"
)

// InlineToolCalls parses the tool-call forms some models emit as CONTENT instead
// of the OpenAI tool_calls field. Two dialects are recognised (both from live
// incidents; see the parsers for provenance). Names must match a REGISTERED
// tool before anything runs; only the parameters' inner text is untrusted model
// output and is never executed as anything but a JSON argument value. Returns
// nil when the content carries no inline calls; the caller keeps the text as
// the answer.
func InlineToolCalls(content string) []aiclient.ToolCall {
	calls := nemotronToolCalls(content)
	if len(calls) == 0 {
		calls = dsmlToolCalls(content)
	}
	return calls
}

// nemotronToolCalls parses the <tool_call> wrapping <function=...> form,
// observed live against nvidia/nemotron on OpenRouter (2026-11-11): the header
// told the model which tools exist, it chose the right repo and date, and the
// loop never ran the call - the raw markup reached the user as the answer.
func nemotronToolCalls(content string) []aiclient.ToolCall {
	var calls []aiclient.ToolCall
	for {
		start := strings.Index(content, inlineOpen)
		if start < 0 {
			break
		}
		rest := content[start+len(inlineOpen):]
		end := strings.Index(rest, inlineClose)
		if end < 0 {
			break
		}
		body := rest[:end]
		content = rest[end+len(inlineClose):]
		call := aiclient.ToolCall{Type: "function"}
		if name := between(body, "<function=", ">"); name != "" {
			call.Function.Name = name
		}
		if call.Function.Name == "" {
			call.Function.Name = between(body, "<function>", "</function>")
		}
		if call.Function.Name == "" {
			continue
		}
		args := map[string]any{}
		for _, chunk := range strings.Split(body, "<parameter=")[1:] {
			eq := strings.Index(chunk, ">")
			if eq < 0 {
				continue
			}
			key := chunk[:eq]
			val := chunk[eq+1:]
			if !strings.Contains(val, paramClose) {
				continue
			}
			args[strings.TrimSpace(key)] = strings.TrimSpace(val[:strings.Index(val, paramClose)])
		}
		b, err := json.Marshal(args)
		if err != nil {
			continue
		}
		call.Function.Arguments = string(b)
		calls = append(calls, call)
	}
	return calls
}

// dsmlToolCalls parses the DSML special-token dialect, observed live on
// 2026-12-15 from a DeepSeek-family gateway model answering a tool-enabled ask:
// `<｜DSML｜ invoke name="tool">` blocks whose `<｜DSML｜ parameter name="key"
// string="bool">value` children carry a `string` attribute marking the value as
// text or number. The attribute is load-bearing: numeric schema fields must
// arrive as JSON numbers or the tool handler's typed unmarshal rejects them.
// The full-width pipes are that model family's token style; the ASCII variant
// is accepted too, since gateways normalize tokens differently. Only the exact
// observed shape is parsed — no fuzzy matching, so prose that merely mentions
// the syntax never triggers a call.
func dsmlToolCalls(content string) []aiclient.ToolCall {
	var calls []aiclient.ToolCall
	invokes := []struct{ open, close string }{
		{"<｜DSML｜ invoke name=\"", "</｜DSML｜ invoke>"},
		{"<|DSML| invoke name=\"", "</|DSML| invoke>"},
	}
	params := []struct{ open, close string }{
		{"<｜DSML｜ parameter name=\"", "</｜DSML｜ parameter>"},
		{"<|DSML| parameter name=\"", "</|DSML| parameter>"},
	}
	for {
		best, use := -1, 0
		for i, v := range invokes {
			if idx := strings.Index(content, v.open); idx >= 0 && (best < 0 || idx < best) {
				best, use = idx, i
			}
		}
		if best < 0 {
			break
		}
		inv := invokes[use]
		rest := content[best+len(inv.open):]
		q := strings.IndexByte(rest, '"')
		if q < 0 {
			break
		}
		name := strings.TrimSpace(rest[:q])
		end := strings.Index(rest[q:], inv.close)
		if end < 0 {
			break
		}
		body := rest[q : q+end]
		content = rest[q+end+len(inv.close):]
		if name == "" {
			continue
		}
		args := map[string]any{}
		for {
			pbest, puse := -1, 0
			for i, p := range params {
				if idx := strings.Index(body, p.open); idx >= 0 && (pbest < 0 || idx < pbest) {
					pbest, puse = idx, i
				}
			}
			if pbest < 0 {
				break
			}
			p := params[puse]
			pbody := body[pbest+len(p.open):]
			pq := strings.IndexByte(pbody, '"')
			if pq < 0 {
				break
			}
			key := pbody[:pq]
			after := pbody[pq+1:]
			gt := strings.IndexByte(after, '>')
			if gt < 0 {
				break
			}
			// The `string="true|false"` attribute sits between the key and the
			// `>`; the value sits after it, up to the parameter close. A header
			// without the attribute defaults to a string value.
			head, remain := after[:gt], after[gt+1:]
			isString := true
			attr, ok := strings.CutPrefix(head, ` string="`)
			if !ok {
				attr, ok = strings.CutPrefix(head, `string="`)
			}
			if ok {
				if flag, ok2 := strings.CutSuffix(attr, `"`); ok2 && flag == "false" {
					isString = false
				}
			}
			pclose := strings.Index(remain, p.close)
			if pclose < 0 {
				break
			}
			raw := strings.TrimSpace(remain[:pclose])
			if key != "" {
				if !isString {
					if f, err := strconv.ParseFloat(raw, 64); err == nil {
						args[key] = f
					} else {
						args[key] = raw
					}
				} else {
					args[key] = raw
				}
			}
			body = remain[pclose+len(p.close):]
		}
		b, err := json.Marshal(args)
		if err != nil {
			continue
		}
		call := aiclient.ToolCall{Type: "function"}
		call.Function.Name = name
		call.Function.Arguments = string(b)
		calls = append(calls, call)
	}
	return calls
}

// between returns the text between the first occurrence of open and the
// following close, or "" when either is missing. Named to stay clear of
// review_ai.go's byte-delimited between.
func between(s, open, close string) string {
	i := strings.Index(s, open)
	if i < 0 {
		return ""
	}
	rest := s[i+len(open):]
	j := strings.Index(rest, close)
	if j < 0 {
		return ""
	}
	return rest[:j]
}

// ContentWithoutInlineCalls strips the inline tool-call markup so a mixed turn
// (prose plus calls) does not repeat the call syntax around the answer. The
// full original content is still echoed to the provider on the follow-up
// round; this cleaned form is only for display if the turn ends up final.
func ContentWithoutInlineCalls(content string) string {
	out := content
	for {
		start := strings.Index(out, inlineOpen)
		if start < 0 {
			break
		}
		rest := out[start:]
		end := strings.Index(rest, inlineClose)
		if end < 0 {
			break
		}
		out = out[:start] + rest[end+len(inlineClose):]
	}
	// The DSML dialect: remove whole invoke blocks, then the calls wrapper
	// tokens, so a salvaged mixed turn reads as prose only.
	for _, inv := range []struct{ open, close string }{
		{"<｜DSML｜ invoke name=\"", "</｜DSML｜ invoke>"},
		{"<|DSML| invoke name=\"", "</|DSML| invoke>"},
	} {
		for {
			start := strings.Index(out, inv.open)
			if start < 0 {
				break
			}
			rest := out[start:]
			q := strings.IndexByte(rest, '"')
			if q < 0 {
				break
			}
			end := strings.Index(rest[q:], inv.close)
			if end < 0 {
				break
			}
			out = out[:start] + rest[q+end+len(inv.close):]
		}
	}
	for _, w := range []string{
		"<｜DSML｜ calls>", "</｜DSML｜ calls>",
		"<|DSML| calls>", "</|DSML| calls>",
	} {
		out = strings.ReplaceAll(out, w, "")
	}
	return strings.TrimSpace(out)
}
