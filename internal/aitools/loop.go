package aitools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"repotory/internal/aiclient"
)

// Provider is the resolved chat endpoint the loop posts to. BaseURL is the
// CONFIGURED base ("https://api.deepseek.com" or ".../v1"), never a completions
// endpoint: the loop resolves it through aiclient.CandidateURLs.
type Provider struct {
	BaseURL string
	Model   string
	APIKey  string
}

// Caller is the slice of *Registry the loops actually use: run one tool call
// and get its result back. *Registry satisfies it directly (its Call signature
// is Call(ctx, name, args) (any, error)), so every existing call site keeps
// passing a *Registry unchanged; the service additionally wraps it in a
// recording layer that learns which tools actually succeeded - that is what the
// grounding gate (internal/service) reads. Keeping it an interface means both
// loops accept either with no further call-site change.
type Caller interface {
	Call(ctx context.Context, name, args string) (any, error)
}

// MaxRounds bounds the number of model-tool-model iterations. Five proved
// tight once inline-DSML models could actually execute their calls (2026-12-15:
// the parse fix turned tool chains from "raw markup as the answer" into real
// multi-round work, and quick models burned the cap regularly); eight kept the
// runaway-tool-call guard while leaving room for a 3-4 tool investigation.
// Skill tasks (read references, inspect sources, save notes, write the report)
// routinely need more steps, so the bound moved to twelve while tool-result
// compression keeps the context cost of the extra rounds flat (ADR-0098).
const MaxRounds = 12

// MaxToolResultBytes bounds one tool result handed back to the model. A
// 256 KiB reference read would otherwise eat a quarter of a large context in
// one call; oversized results are compressed to head+tail with an explicit
// marker telling the model how to re-request a narrower slice or keep details
// in the skill workspace.
const MaxToolResultBytes = 12 << 10

const (
	toolResultHeadBytes = 8 << 10
	toolResultTailBytes = 4 << 10
	// MaxToolContextBytes bounds the sum of tool-result bytes kept in one
	// message list. Past it, the oldest results (all but the newest two) are cut
	// to a short head, so extra rounds cannot grow the prompt without bound.
	MaxToolContextBytes      = 48 << 10
	compactedResultHeadBytes = 1 << 10
)

// cutRunesToBytes cuts s to at most max BYTES without splitting a multi-byte
// character. A byte budget is what a context window costs, but a cut inside a
// rune would hand the model invalid UTF-8.
func cutRunesToBytes(s string, max int) string {
	if len(s) <= max {
		return s
	}
	cut := max
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

// compactToolResult compresses an oversized tool result to head+tail with an
// explicit marker, so the model sees both ends and knows how to get the rest.
func compactToolResult(content string) string {
	if len(content) <= MaxToolResultBytes {
		return content
	}
	head := cutRunesToBytes(content, toolResultHeadBytes)
	tailStart := len(content) - toolResultTailBytes
	for tailStart < len(content) && !utf8.RuneStart(content[tailStart]) {
		tailStart++
	}
	tail := content[tailStart:]
	marker := fmt.Sprintf("\n[tool result compressed: %d bytes total. Kept the first %d bytes and last %d bytes; middle omitted. Re-request a narrower range, or save what you need into the skill workspace with skill_write_file.]\n",
		len(content), len(head), len(tail))
	return head + marker + tail
}

// compactToolContext trims older tool results once their total exceeds the
// per-conversation budget. The two newest results stay intact; older ones keep
// a short head plus a marker so the model can re-run the tool or read the
// workspace file when it needs the detail again.
func compactToolContext(messages []aiclient.Message) {
	total := 0
	idxs := make([]int, 0, len(messages))
	for i := range messages {
		if messages[i].Role == "tool" {
			total += len(messages[i].Content)
			idxs = append(idxs, i)
		}
	}
	if total <= MaxToolContextBytes || len(idxs) <= 2 {
		return
	}
	for _, i := range idxs[:len(idxs)-2] {
		if total <= MaxToolContextBytes {
			return
		}
		c := messages[i].Content
		if len(c) <= compactedResultHeadBytes {
			continue
		}
		head := cutRunesToBytes(c, compactedResultHeadBytes)
		trimmed := head + fmt.Sprintf("\n[older tool result compacted: %d bytes; re-run the tool or read the workspace file if needed]\n", len(c))
		total -= len(c) - len(trimmed)
		messages[i].Content = trimmed
	}
}

// finalRoundInstruction rides the forced text-only round as a user message.
// tool_choice "none" only constrains the provider's NATIVE tool_calls field;
// models that emit calls as inline markup in the content (DSML dialects)
// never see it — there is no tools protocol for the provider to constrain.
// A plain instruction in the context the model actually reads is the one
// lever that works on every dialect.
const finalRoundInstruction = "工具调用轮数已用尽。这是最后一轮：不要再发起任何工具调用（包括任何形式的调用标记），直接用你已掌握的信息以文字回答。"

// finalRoundFallback is returned INSTEAD OF an error when even the forced
// round produces nothing but calls. The UI renders an error as an interrupted
// answer with a retry button — and retrying replays the identical
// conversation, reproducing a systematic failure (the model's dialect ignores
// tool_choice) instead of fixing it. A readable explanation with advice is
// the honest end state.
const finalRoundFallback = "（工具调用已达轮数上限：模型在最后一轮仍尝试调用工具、未产出文字回答。请换个问法或简化问题后重试。）"

// truncate cuts an error body to max bytes on a rune boundary. Kept local
// instead of reusing aiclient's clip because the tool loop reports raw bodies
// without an ellipsis; error text is user-visible and golden-compared.
func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	cut := max
	for cut > 0 && s[cut]&0xC0 == 0x80 {
		cut--
	}
	return s[:cut]
}

// Ask runs a single model call with tool definitions, executes any tool calls
// the model requests, feeds the results back, and repeats up to MaxRounds
// times. It returns the final assistant reply and the finish reason.
func Ask(ctx context.Context, p Provider, messages []aiclient.Message, tools []aiclient.ToolDefinition, reg Caller, timeout time.Duration) (string, string, error) {
	candidates := aiclient.CandidateURLs(p.BaseURL, "/chat/completions")
	url := candidates[0]
	round := 0
	// toolChoice is pinned to "none" on the forced final text-only round. Omitting
	// `tools` alone is not enough: the messages still carry the tool-call/tool
	// result turns of the earlier rounds, and a model can keep emitting
	// tool_calls from that pattern - which is exactly the case the round cap was
	// added for. "none" tells the provider the turn must be words. The schemas
	// stay in the request so that tool_choice is a well-formed field.
	var toolChoice *string
	// forceText marks the round whose answer must be words: the request is pinned
	// to tool_choice "none", and if the model still emits a call the loop
	// salvages any text it produced instead of failing the ask.
	var forceText bool
	// forceInstructionSent defers the stop-calling instruction to the top of
	// the forced round: appended THERE, it lands after the tool results of the
	// cap-triggering round. Appending it in the cap branch would slot it
	// between the assistant(tool_calls) turn and the tool result — a pairing
	// gap strict providers reject.
	var forceInstructionSent bool
	// The forced round is the only one that carries tool_choice. A strict
	// endpoint may reject that field at the request-shape level, and this round
	// used to go out the other way — with no tools at all — which such an
	// endpoint accepted. Retry once in that older shape rather than failing an
	// ask that has already spent five rounds of tool work.
	var legacyForced bool
	for {
		round++
		if forceText && !forceInstructionSent {
			messages = append(messages, aiclient.Message{Role: "user", Content: finalRoundInstruction})
			forceInstructionSent = true
		}
		sendTools, sendChoice := tools, toolChoice
		if legacyForced {
			sendTools, sendChoice = nil, nil
		}
		body, err := json.Marshal(aiclient.Request{Model: p.Model, Messages: messages, Tools: sendTools, ToolChoice: sendChoice})
		if err != nil {
			return "", "", err
		}
		// Derive the HTTP deadline from the CALLER's ctx, not Background: the
		// loop used to shadow ctx with a Background-derived one, and the tool
		// handlers below then received it AFTER cancel() - every ctx-aware
		// tool (search included) failed with "context canceled".
		callCtx, cancel := context.WithTimeout(ctx, timeout)
		status, rawBody, err := aiclient.PostJSON(callCtx, url, p.APIKey, body)
		cancel()
		if err != nil {
			return "", "", err
		}
		if next, ok := aiclient.NextCandidate(candidates, url, status, string(rawBody)); ok {
			url = next
			// A URL probe is not a tool round: the model has not seen this
			// attempt, so it must not eat into the tool budget.
			round--
			continue
		}
		if status == http.StatusBadRequest && forceText && !legacyForced {
			// A 400 on the forced round is the endpoint refusing the request's
			// shape, not an answer to the model: retry it without tool_choice.
			legacyForced = true
			round--
			continue
		}
		if status != http.StatusOK {
			return "", "", fmt.Errorf("AI endpoint returned %d: %s", status, aiclient.BodySummary(string(rawBody)))
		}
		var cr aiclient.Response
		if err := json.Unmarshal(rawBody, &cr); err != nil {
			return "", "", err
		}
		// Not Response.ProviderError(): that helper truncates with clip (ellipsis),
		// while the loop has always shown the raw head of the body.
		if cr.Error != nil {
			kind := strings.TrimSpace(cr.Error.Metadata.ErrorType)
			msg := strings.TrimSpace(cr.Error.Message)
			switch {
			case msg != "" && kind != "":
				return "", "", fmt.Errorf("AI endpoint error (%s): %s", kind, truncate(msg, 300))
			case msg != "":
				return "", "", fmt.Errorf("AI endpoint error: %s", truncate(msg, 300))
			case kind != "":
				return "", "", fmt.Errorf("AI endpoint error (%s)", kind)
			default:
				return "", "", fmt.Errorf("AI endpoint returned an error")
			}
		}
		if len(cr.Choices) == 0 {
			return "", "", fmt.Errorf("no choices returned")
		}
		msg := cr.Choices[0].Message
		assistantContent := msg.Content
		calls := msg.ToolCalls
		// Some models emit tool calls as inline markup in content instead of
		// the tool_calls field. Recognising them here is the difference between
		// the loop running the query and the user reading raw call syntax as
		// the answer.
		if len(calls) == 0 {
			calls = InlineToolCalls(assistantContent)
		}
		// The echo carries the tool_calls the model emitted: a tool message is
		// only defined as the response to a PRECEDING assistant message with
		// tool_calls, and strict providers reject the pairing when the
		// assistant half is missing.
		messages = append(messages, aiclient.Message{Role: "assistant", Content: assistantContent, ToolCalls: calls})
		if len(calls) == 0 {
			return assistantContent, cr.Choices[0].FinishReason, nil
		}
		if tools == nil || forceText {
			// The caller offered no tools at all, or this is the forced final
			// text round: a call the model emits now is uncallable. Inline markup
			// is prose it wrote, not a call it can make, and a native tool_calls
			// turn can still carry the answer in its content. Return the text it
			// produced - with any inline markup stripped - rather than discarding
			// a usable answer and failing the ask. Only a turn that is empty once
			// the markup is gone is a provider that ignores the missing tools.
			text := ContentWithoutInlineCalls(assistantContent)
			if strings.TrimSpace(text) == "" {
				return finalRoundFallback, "stop", nil
			}
			// Report the loop's own outcome, not the provider's. This turn ended
			// with readable prose, so passing "tool_calls" through would be read
			// downstream as a truncated answer and shown to the reader as "cut
			// off by the output limit" with a continue button.
			return text, "stop", nil
		}
		if round >= MaxRounds {
			// Round cap. Returning the current turn would surface an empty
			// reply - the model spoke in tool_calls, not words. One last call,
			// with tool_choice pinned to "none", forces an answer in text. The
			// schemas stay in the request so the field is well-formed; the
			// model is told not to use them — twice: via tool_choice for the
			// native protocol, and via the instruction message for the inline
			// dialects tool_choice cannot reach.
			forceText = true
			none := "none"
			toolChoice = &none
			// The stop-calling instruction rides the NEXT request (appended at
			// the loop top, after this round's tool results): twice-told —
			// tool_choice for the native protocol, the message for the inline
			// dialects tool_choice cannot reach.
		}
		for i := range calls {
			if calls[i].ID == "" {
				// A provider that never sent an id gets a stable synthetic one;
				// the pairing only has to agree within this conversation.
				calls[i].ID = fmt.Sprintf("call_%d", i)
			}
			result, err := reg.Call(ctx, calls[i].Function.Name, calls[i].Function.Arguments)
			var content string
			if err != nil {
				content = fmt.Sprintf("{\"error\": \"%s\"}", err.Error())
			} else {
				b, _ := json.Marshal(result)
				content = string(b)
			}
			content = compactToolResult(content)
			messages = append(messages, aiclient.Message{
				Role:       "tool",
				Content:    content,
				ToolCallID: calls[i].ID,
			})
			compactToolContext(messages)
		}
	}
}

// toolCallAcc accumulates one tool_call across SSE chunks.
type toolCallAcc struct {
	ID   string
	Name string
	Args strings.Builder
}

// AskStream runs a streaming model call with tool definitions, executing any
// tool calls the model requests and feeding results back, repeating up to
// MaxRounds times. Content deltas flow to onDelta as they arrive; each tool
// call flows to onToolCall with its raw argument JSON (what the UI's process
// rows summarise), and its settled result — the exact content string the model
// receives, error JSON included — flows to onToolResult. Returns the final
// assistant reply and finish reason.
func AskStream(
	ctx context.Context,
	p Provider,
	messages []aiclient.Message,
	tools []aiclient.ToolDefinition,
	reg Caller,
	onDelta func(string),
	onToolCall func(id, name, args string),
	onToolResult func(id, content string),
	timeout time.Duration,
) (string, aiclient.FinishReasons, error) {
	candidates := aiclient.CandidateURLs(p.BaseURL, "/chat/completions")
	url := candidates[0]
	round := 0
	// Same rule as the batch loop: pin tool_choice to "none" on the forced
	// final text-only round; forceText marks that round so a call the model
	// emits anyway is salvaged rather than executed or failed.
	var toolChoice *string
	var forceText bool
	// Same reject-path fallback as the batch loop: the forced round is the only
	// request that carries tool_choice, and an endpoint that refuses the field
	// must not cost the reader the whole ask.
	var legacyForced bool
	// One transport-level retry for a round that died before producing a
	// single byte (gateway resets on connect — observed repeatedly against a
	// flaky provider, 2026-12-15). Bounded to 1: a connection that keeps
	// dying needs the reader's retry, not a spin.
	var transportRetries int
	// forceInstructionSent is the streaming twin of the batch loop's deferred
	// instruction: appended at the loop top so it lands AFTER the tool results
	// of the cap-triggering round, never between assistant(tool_calls) and its
	// tool result — a pairing gap strict providers reject.
	var forceInstructionSent bool
	for {
		round++
		if forceText && !forceInstructionSent {
			messages = append(messages, aiclient.Message{Role: "user", Content: finalRoundInstruction})
			forceInstructionSent = true
		}
		sendTools, sendChoice := tools, toolChoice
		if legacyForced {
			sendTools, sendChoice = nil, nil
		}
		// StreamRequest, not Request: the flag is what makes the endpoint
		// answer in SSE. Without it OpenAI-compatible providers return a
		// single JSON body that parseSSE skips line by line, yielding an
		// empty reply with no error — the UI then spins forever.
		body, err := json.Marshal(aiclient.StreamRequest{Model: p.Model, Messages: messages, Tools: sendTools, ToolChoice: sendChoice, Stream: true})
		if err != nil {
			return "", "", err
		}
		// Same rule as the batch loop: the HTTP deadline derives from the
		// caller's ctx so tool handlers get a live one.
		callCtx, cancel := context.WithTimeout(ctx, timeout)

		var acc strings.Builder
		var calls []toolCallAcc
		// Deltas go out through the filter: inline tool-call markup is held
		// back instead of streaming to the UI, where raw call syntax used to
		// flash mid-round and stay forever when the reader stopped or the
		// stream errored mid-round. Parsing still reads acc, which keeps the
		// full raw text.
		df := newInlineStreamFilter(onDelta)

		status, finishReason, err := aiclient.PostJSONToolStream(callCtx, url, p.APIKey, body, func(content string) {
			acc.WriteString(content)
			df.Push(content)
		}, func(tc aiclient.ToolCallDelta) {
			for len(calls) <= tc.Index {
				calls = append(calls, toolCallAcc{})
			}
			tca := &calls[tc.Index]
			if tc.ID != "" {
				tca.ID = tc.ID
			}
			if tc.Function.Name != "" {
				tca.Name = tc.Function.Name
			}
			if tc.Function.Arguments != "" {
				tca.Args.WriteString(tc.Function.Arguments)
			}
		})
		cancel()
		if err != nil {
			if next, ok := aiclient.NextCandidate(candidates, url, status, err.Error()); ok {
				url = next
				// A URL probe is not a tool round: the model has not seen this
				// attempt, so it must not eat into the tool budget.
				round--
				continue
			}
			if status == http.StatusBadRequest && forceText && !legacyForced {
				// Same as the batch loop: the endpoint refused the request's
				// shape on the forced round, so retry it without tool_choice.
				legacyForced = true
				round--
				continue
			}
			// status==0 means the transport never delivered a response — the
			// connection died on connect. Nothing of this round reached the
			// UI (no deltas) and no tool ran inside it, so one silent retry
			// is safe; the message list already holds every earlier round's
			// results. A mid-stream reset (status 200, partial acc) is NOT
			// retried — the visible text would double; that failure goes to
			// the reader as an error with the partial text kept. A cancelled
			// or spent context is never retried.
			if status == 0 && acc.Len() == 0 && ctx.Err() == nil && transportRetries < 1 && !errors.Is(err, aiclient.ErrFirstTokenTimeout) {
				transportRetries++
				round--
				continue
			}
			return "", "", err
		}
		// Inline tool calls fold into the same accumulator shape the native
		// protocol uses, so execution below is one path for both forms.
		if len(calls) == 0 {
			for _, tc := range InlineToolCalls(acc.String()) {
				c := toolCallAcc{ID: tc.ID, Name: tc.Function.Name}
				c.Args.WriteString(tc.Function.Arguments)
				calls = append(calls, c)
			}
		}
		if len(calls) == 0 {
			// This round is prose: whatever the filter still holds is a tail
			// that merely looked like the start of a marker — let it through.
			df.Flush()
			return acc.String(), finishReason, nil
		}
		if tools == nil || forceText {
			// The caller offered no tools at all, or this is the forced final
			// text round: a call emitted now is uncallable. The text is already
			// streamed; return it (inline markup stripped) instead of failing a
			// turn the user has already seen. Only a turn that is empty once the
			// markup is gone is a provider that ignores the tools.
			df.Flush()
			text := ContentWithoutInlineCalls(acc.String())
			if strings.TrimSpace(text) == "" {
				// The fallback must reach the UI the way real content does —
				// as a delta — because the reader's message body is built
				// from what has streamed. Returning it without emitting would
				// leave the pane empty above the done event.
				if onDelta != nil {
					onDelta(finalRoundFallback)
				}
				return finalRoundFallback, "stop", nil
			}
			// Same rule as the batch loop: the salvaged turn is complete prose,
			// so "tool_calls" must not reach the truncation mapping.
			return text, "stop", nil
		}
		if round >= MaxRounds {
			// Round cap. Returning the current turn would surface an empty
			// reply - the model spoke in tool_calls, not words. One last call,
			// with tool_choice pinned to "none", forces an answer in text. The
			// schemas stay in the request so the field is well-formed.
			forceText = true
			none := "none"
			toolChoice = &none
			// The streaming twin: the stop-calling instruction rides the NEXT
			// request (appended at the loop top, after this round's results).
		}
		for i := range calls {
			if calls[i].ID == "" {
				calls[i].ID = fmt.Sprintf("call_%d", i)
			}
		}
		echo := make([]aiclient.ToolCall, len(calls))
		for i, tc := range calls {
			echo[i] = aiclient.ToolCall{ID: tc.ID, Type: "function"}
			echo[i].Function.Name = tc.Name
			echo[i].Function.Arguments = tc.Args.String()
		}
		messages = append(messages, aiclient.Message{Role: "assistant", Content: acc.String(), ToolCalls: echo})

		for _, tc := range calls {
			if onToolCall != nil {
				onToolCall(tc.ID, tc.Name, tc.Args.String())
			}
			result, err := reg.Call(ctx, tc.Name, tc.Args.String())
			var content string
			if err != nil {
				content = fmt.Sprintf("{\"error\": \"%s\"}", err.Error())
			} else {
				b, _ := json.Marshal(result)
				content = string(b)
			}
			content = compactToolResult(content)
			if onToolResult != nil {
				// The content string, not the raw result object: on a failed
				// Call the object is nil, and the failure the model saw (the
				// error JSON) would never reach the UI's process row.
				onToolResult(tc.ID, content)
			}
			messages = append(messages, aiclient.Message{
				Role:       "tool",
				Content:    content,
				ToolCallID: tc.ID,
			})
			compactToolContext(messages)
		}
	}
}
