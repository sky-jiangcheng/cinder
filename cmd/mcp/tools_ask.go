package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"repotory/internal/service"
)

// registerAskTool wires repotory_ask: the question-answering tool.
//
// What it used to be, and why that was not an answer. The tool ran
// svc.SearchAll(query) and formatted the first five hits as text — an FTS
// grep with a friendly wrapper. An agent asking "why do we retry on 503?" got
// five note titles and had to do the answering itself, while the desktop
// panel (AskAIWithEvidence) produced an actual answer with citations. Two
// surfaces answering the same question differently is the drift this repo
// keeps writing ADRs about.
//
// What it is now: the SAME retrieval and the SAME prompt assembly as the
// desktop panel — svc.AskAIWithEvidence — so the answer and its sources are
// one implementation, not two. TODO Sprint 1.5's acceptance bar ("the desktop
// and MCP give an answer with sources for the same question") is a statement
// about code identity, not about a similar look.
//
// The fallback matters and is not a euphemism. An install with no AI endpoint
// configured gets keyword matches back — but it is TOLD they are keyword
// matches and not an answer. Silently returning grep output as if it were an
// answer would be the worst of both worlds: the agent would treat five note
// titles as a conclusion. And a configured-but-failing endpoint is an ERROR,
// not a fallback: "the endpoint is down" and "you have no endpoint" are
// different facts, and only the first one is worth retrying.
//
// The answer is streamed: the handler runs AskAIWithEvidenceStream and pushes
// each content delta to the client as a notification
// (notifications/repotory/ask-delta, param {"delta": ...}) so a client that
// understands it can render the reply as it forms. The notification channel is
// fire-and-forget — its error is deliberately ignored, because a blocked or
// closed notification pipe must never fail a tool call whose answer is still
// being computed. The FINAL tool result is unchanged: formatEvidenceAnswer(answer)
// with the full reply and sources, so a client that does not follow the deltas
// still gets the authoritative, complete answer.
//
// The notification carries the caller's correlation token: a client may send
// params._meta.requestId (MCP reserves _meta for caller metadata) and every
// delta echoes it back as "requestId". mcp-go does not expose a tool handler's
// JSON-RPC id — requests carry no id in their struct, and
// notifications/cancelled is matched inside the server by the transport — so
// _meta is the mechanism that makes the correlation exact. A client that sends
// none gets deltas without the field and routes them to its single in-flight
// ask; with two running it drops them rather than paint one on the wrong turn.
func registerAskTool(mcpServer *server.MCPServer, svc *service.Service) {
	mcpServer.AddTool(mcp.Tool{
		Name: "repotory_ask",
		Description: "Ask a question about the local knowledge base and get an ANSWER with its sources. " +
			"Retrieves relevant knowledge pages and notes, sends them to the configured AI endpoint, and returns the reply " +
			"plus a numbered source list (the bracketed refs in the answer point into it). " +
			"Pass project_id (or path) to scope the answer to one project; omit both for a cross-project answer. " +
			"Pass history (the earlier question/answer pairs of the same conversation) for a FOLLOW-UP: without it " +
			"a question like \"and that one?\" has nothing to refer to. " +
			"If no AI endpoint is configured, this returns keyword matches instead — clearly labelled, never as an answer.",
		InputSchema: mcp.ToolInputSchema{
			Type: "object",
			Properties: map[string]any{
				"query": map[string]any{
					"type":        "string",
					"description": "The question to answer",
				},
				"project_id": map[string]any{
					"type":        "number",
					"description": "Optional project ID to scope the answer to (see repotory_projects_list).",
				},
				"path": map[string]any{
					"type": "string",
					"description": "Optional absolute directory (IDE workspace folder / agent cwd). " +
						"Used to resolve the project server-side when project_id is not given.",
				},
				"history": map[string]any{
					"type": "array",
					"description": "Optional earlier exchanges of the same conversation, oldest first. " +
						"They are sent to the model as prior turns, which is what makes a follow-up answerable. " +
						"Only the text is used (earlier source lists are not re-retrieved) and only the most " +
						"recent few are kept, so pass the whole tail rather than trimming it yourself.",
					"items": map[string]any{
						"type": "object",
						"properties": map[string]any{
							"question": map[string]any{"type": "string", "description": "The question that was asked"},
							"answer":   map[string]any{"type": "string", "description": "The answer that was given"},
						},
						"required": []string{"question", "answer"},
					},
				},
			},
			Required: []string{"query"},
		},
	}, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		args := req.GetArguments()
		query, _ := args["query"].(string)
		if strings.TrimSpace(query) == "" {
			return makeInvalidResult("query is required"), nil
		}
		if len(query) > maxArgQueryLen {
			return makeInvalidResult(fmt.Sprintf("query too long: %d bytes (max %d)", len(query), maxArgQueryLen)), nil
		}
		projectID, msg := resolveProjectID(svc, args)
		if msg != "" {
			return makeInvalidResult(msg), nil
		}

		// The client may tag the call with its own correlation token in
		// params._meta.requestId — MCP reserves _meta for caller metadata, and
		// mcp-go does not expose a handler's JSON-RPC id. Echoing it on every
		// delta is what lets a client tell WHICH ask a delta belongs to when two
		// overlap. An older client sends none, and its sink falls back to the
		// single in-flight ask.
		requestID := askRequestID(req)

		// Stream the answer to the client while it forms. onToolCall /
		// onToolResult are no-ops: this tool reports the final answer and its
		// sources, not the model's tool chatter.
		answer, err := svc.AskAIWithEvidenceStream(ctx, projectID, query, service.DefaultEvidenceBudget, askHistoryFromArgs(args["history"]),
			func(delta string) {
				params := map[string]any{"delta": delta}
				if requestID != "" {
					params["requestId"] = requestID
				}
				_ = mcpServer.SendNotificationToClient(ctx, "notifications/repotory/ask-delta", params)
			},
			func(id, name string) {},
			func(id string, result any) {},
		)
		if err != nil {
			if errors.Is(err, service.ErrAIChatNotConfigured) {
				fallback, fbErr := keywordFallback(ctx, svc, query)
				if fbErr != nil {
					return makeErrorResult(fbErr), nil
				}
				return makeTextResult(fallback), nil
			}
			// A configured endpoint that fails is an error, not a fallback: the
			// caller must be able to tell "retry later" from "there is no answer".
			return makeErrorResult(err), nil
		}
		return makeTextResult(formatEvidenceAnswer(answer)), nil
	})
}

// askHistoryFromArgs reads the optional `history` argument.
//
// askRequestID reads the caller's correlation token off a tools/call request.
//
// MCP reserves params._meta for caller metadata, and mcp-go does not expose a
// tool handler's JSON-RPC id (requests carry no id in their struct), so this is
// the only channel by which a client can say "these deltas are mine". The token
// is echoed verbatim on every ask-delta notification. Empty means an older
// client, whose sink falls back to its single in-flight ask.
func askRequestID(req mcp.CallToolRequest) string {
	if req.Params.Meta == nil {
		return ""
	}
	id, _ := req.Params.Meta.AdditionalFields["requestId"].(string)
	return id
}

// Defensive, not creative: a client may send the array it built or the same
// array stringified (agents do this), and either way the entries are maps that
// may be missing a key. Anything that is not a question-and-answer pair is
// DROPPED rather than rejected: the question is answerable without its history,
// and failing the call over a malformed context field would take the answer
// away for a reason the reader can neither see nor fix.
func askHistoryFromArgs(raw any) []service.AskTurn {
	if raw == nil {
		return nil
	}
	// A stringified array is the shape an agent produces when it serializes its
	// own state into a tool argument.
	if text, ok := raw.(string); ok {
		var decoded []any
		if err := json.Unmarshal([]byte(text), &decoded); err != nil {
			return nil
		}
		raw = decoded
	}
	list, ok := raw.([]any)
	if !ok {
		return nil
	}
	turns := make([]service.AskTurn, 0, len(list))
	for _, entry := range list {
		item, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		question, _ := item["question"].(string)
		answer, _ := item["answer"].(string)
		turns = append(turns, service.AskTurn{Question: question, Answer: answer})
	}
	return turns
}

// keywordFallback is what an install without an AI endpoint gets: the FTS
// matches, labelled as matches.
//
// The label is the point. The old tool returned this text unqualified and an
// agent read it as an answer; the wording has to say what it is.
func keywordFallback(ctx context.Context, svc *service.Service, query string) (string, error) {
	hits, err := svc.SearchAll(ctx, query)
	if err != nil {
		return "", err
	}
	if len(hits) == 0 {
		return "No results found for: " + query, nil
	}
	return "No AI endpoint is configured, so this is a keyword match list, NOT an answer:\n\n" +
		strings.Join(service.FormatSearchAnswer(hits, 5), "\n---\n"), nil
}

// formatEvidenceAnswer renders the answer and the sources it was built from.
//
// The sources are the reason this tool exists as an answer tool rather than a
// search tool: the bracketed refs in the reply ("[P1]") mean nothing unless
// the reader can see what P1 is.
func formatEvidenceAnswer(ans *service.EvidenceAnswer) string {
	var b strings.Builder
	b.WriteString(strings.TrimSpace(ans.Reply))
	if ans.Truncated {
		b.WriteString("\n\n_(the model's reply was cut off by the server's length limit)_")
	}
	ev := ans.Evidence
	if ev == nil || len(ev.Items) == 0 {
		b.WriteString("\n\n_(no local knowledge matched this question; the reply above is the model's own)_")
		return b.String()
	}
	b.WriteString("\n\nSources:\n")
	for _, it := range ev.Items {
		fmt.Fprintf(&b, "[%s] %s %q (id %d", it.Ref, it.Type, it.Title, it.ID)
		if it.Slug != "" {
			fmt.Fprintf(&b, ", slug %s", it.Slug)
		}
		if it.ProjectName != "" {
			fmt.Fprintf(&b, ", project %s", it.ProjectName)
		}
		b.WriteString(")\n")
	}
	if ev.Truncated {
		fmt.Fprintf(&b, "(%d further match(es) omitted by the context budget)\n", ev.Dropped)
	}
	return b.String()
}
