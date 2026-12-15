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
	// earliestAnyOpen returns the earliest index of ANY invoke-open in s.
	// Inside a block being scanned, a further open means the block never
	// closed: DSML invoke blocks do not nest, so the later open starts a new
	// block and the unterminated one is markup, not a call. (The open that
	// started this block is already consumed, so it cannot reappear in s.)
	earliestAnyOpen := func(s string) int {
		best := -1
		for _, v := range invokes {
			if i := strings.Index(s, v.open); i >= 0 && (best < 0 || i < best) {
				best = i
			}
		}
		return best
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
		// The body runs to the first close of ANY dialect: gateways normalize
		// special tokens inconsistently within one block (observed: full-width
		// open, ASCII close, and the reverse). Two more guards keep one bad
		// block from corrupting the round:
		//   - another invoke OPENING before the close means this one never
		//     closed (DSML blocks do not nest): skip this occurrence, so the
		//     well-formed invoke behind it still runs instead of being
		//     swallowed as its body (2026-12-15 live: a missing close turned
		//     the whole round into raw markup as the answer);
		//   - no close of any dialect: skip forward, keep scanning.
		bodyAt, end, closeTok := q, strings.Index(rest[q:], inv.close), inv.close
		if end < 0 {
			for _, alt := range invokes {
				if alt.close != inv.close {
					if e2 := strings.Index(rest[q:], alt.close); e2 >= 0 {
						end, closeTok = e2, alt.close
						break
					}
				}
			}
		}
		if nested := earliestAnyOpen(rest[q:]); nested >= 0 && (end < 0 || nested < end) {
			content = rest[q:]
			continue
		}
		if end < 0 {
			content = rest[q:]
			continue
		}
		body := rest[bodyAt : bodyAt+end]
		content = rest[bodyAt+end+len(closeTok):]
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

// ---------------------------------------------------------------------------
// Streaming display suppression
//
// Parsing salvages inline calls at the END of a round, but the content deltas
// have already streamed by then: the UI shows raw call syntax while the round
// runs, and keeps it forever when the reader cancels or the stream errors
// mid-round (the panel only replaces the text on a clean done event). The
// filter below forwards prose as it arrives and holds back anything that is,
// or could still complete into, one of the markers InlineToolCalls parses.
// The token sets mirror the parsers EXACTLY — the filter can never eat prose
// the parser would have kept, and can never leave markup the parser would
// have salvaged.
// ---------------------------------------------------------------------------

// inlineBlockOpens begin a suppressed span (one invoke/tool_call block).
var inlineBlockOpens = []string{
	`<｜DSML｜ invoke name="`,
	`<|DSML| invoke name="`,
	inlineOpen, // ＜tool_call＞ (nemotron dialect)
}

// inlineSoloDrops are self-contained tokens that vanish without opening a
// span: the DSML calls wrapper around a whole round of invokes.
var inlineSoloDrops = []string{
	`<｜DSML｜ calls>`,
	`</｜DSML｜ calls>`,
	`<|DSML| calls>`,
	`</|DSML| calls>`,
}

// inlineBlockCloses end a suppressed span.
var inlineBlockCloses = []string{
	`</｜DSML｜ invoke>`,
	`</|DSML| invoke>`,
	inlineClose, // ＜/tool_call＞
}

// inlineHoldTokens is every token the filter may hold back a tail for.
var inlineHoldTokens = append(append([]string{}, inlineBlockOpens...), inlineSoloDrops...)

// earliestOf returns the byte index of the earliest occurrence of any needle
// and which one matched, or (-1, "") when none appears.
func earliestOf(s string, needles []string) (int, string) {
	best, match := -1, ""
	for _, n := range needles {
		if i := strings.Index(s, n); i >= 0 && (best < 0 || i < best) {
			best, match = i, n
		}
	}
	return best, match
}

// longestMarkerPrefixTail returns the length of the longest suffix of s that is
// a proper prefix of one of the needles — the held tail a later chunk may
// complete into a marker. 0 when nothing is pending.
func longestMarkerPrefixTail(s string, needles []string) int {
	best := 0
	for _, n := range needles {
		// The candidate length is capped by BOTH the needle (a proper prefix
		// only — a full needle would already have matched as a complete token)
		// and s (the suffix cannot be longer than the text). Missing the cap
		// made the loop skip short texts entirely and let a marker-in-progress
		// stream straight through.
		max := len(n) - 1
		if max > len(s) {
			max = len(s)
		}
		for k := max; k > best; k-- {
			if strings.HasPrefix(n, s[len(s)-k:]) {
				best = k
				break
			}
		}
	}
	return best
}

// inlineStreamFilter forwards content deltas to onDelta with inline tool-call
// markup suppressed. Push every raw chunk; call Flush when a round ends as
// prose so the held tail reaches the reader. A round that produced calls
// drops whatever is still held — it is markup, not words.
type inlineStreamFilter struct {
	onDelta func(string)
	pending string // received but not yet forwarded
	inBlock bool   // inside a suppressed block, waiting for its close
}

func newInlineStreamFilter(onDelta func(string)) *inlineStreamFilter {
	return &inlineStreamFilter{onDelta: onDelta}
}

func (f *inlineStreamFilter) emit(s string) {
	if s != "" {
		f.onDelta(s)
	}
}

// Push consumes one raw content chunk, forwarding the prose it can prove is
// prose. A complete block marker enters (or sits in) suppression; an
// incomplete one is held back until a later chunk resolves it.
func (f *inlineStreamFilter) Push(chunk string) {
	if f.onDelta == nil {
		return
	}
	f.pending += chunk
	for {
		if f.inBlock {
			idx, tok := earliestOf(f.pending, inlineBlockCloses)
			if idx < 0 {
				// Still inside the block: drop everything except a tail that
				// could be completing into the close marker.
				if keep := longestMarkerPrefixTail(f.pending, inlineBlockCloses); keep < len(f.pending) {
					f.pending = f.pending[len(f.pending)-keep:]
				}
				return
			}
			f.pending = f.pending[idx+len(tok):]
			f.inBlock = false
			continue
		}
		idx, tok := earliestOf(f.pending, inlineBlockOpens)
		soloIdx, solo := earliestOf(f.pending, inlineSoloDrops)
		if soloIdx >= 0 && (idx < 0 || soloIdx < idx) {
			f.emit(f.pending[:soloIdx])
			f.pending = f.pending[soloIdx+len(solo):]
			continue
		}
		if idx < 0 {
			keep := longestMarkerPrefixTail(f.pending, inlineHoldTokens)
			if keep < len(f.pending) {
				out := f.pending[:len(f.pending)-keep]
				f.pending = f.pending[len(f.pending)-keep:]
				f.emit(out)
			}
			return
		}
		f.emit(f.pending[:idx])
		f.pending = f.pending[idx+len(tok):]
		f.inBlock = true
	}
}

// Flush ends a round: prose still held goes out; an unclosed block is dropped,
// because half a marker on screen is the leak this filter exists to prevent.
func (f *inlineStreamFilter) Flush() {
	if f.onDelta == nil {
		return
	}
	if f.inBlock {
		f.pending = ""
		return
	}
	if f.pending != "" {
		f.emit(f.pending)
		f.pending = ""
	}
}
