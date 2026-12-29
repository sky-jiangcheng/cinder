package aitools

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"repotory/internal/aiclient"
)

func TestCompactToolResultHeadTailAndRuneBoundaries(t *testing.T) {
	small := `{"ok":true}`
	if got := compactToolResult(small); got != small {
		t.Fatalf("small result changed: %q", got)
	}
	// Multi-byte characters make an off-by-one byte cut observable: the
	// compressed output must stay valid UTF-8 and keep both ends.
	big := strings.Repeat("中", MaxToolResultBytes/3+2048)
	out := compactToolResult(big)
	if !utf8.ValidString(out) {
		t.Fatal("compressed result is not valid UTF-8")
	}
	if !strings.Contains(out, "tool result compressed") {
		t.Fatalf("compressed result lacks the marker: %q", out[:200])
	}
	if !strings.HasPrefix(out, "中") || !strings.HasSuffix(out, "中") {
		t.Fatal("compressed result must keep a rune-safe head and tail")
	}
	if len(out) > MaxToolResultBytes+1024 {
		t.Fatalf("compressed result still %d bytes", len(out))
	}
}

func TestCompactToolContextTrimsOldestResults(t *testing.T) {
	full := strings.Repeat("y", 10<<10)
	messages := []aiclient.Message{{Role: "system", Content: "sys"}}
	for i := 0; i < 6; i++ {
		messages = append(messages, aiclient.Message{
			Role: "tool", Content: full, ToolCallID: fmt.Sprintf("c%d", i),
		})
	}
	compactToolContext(messages)
	if !strings.Contains(messages[1].Content, "older tool result compacted") {
		t.Fatal("oldest tool result should be compacted")
	}
	if messages[len(messages)-1].Content != full || messages[len(messages)-2].Content != full {
		t.Fatal("the two newest tool results must stay intact")
	}
	total := 0
	for _, m := range messages {
		if m.Role == "tool" {
			total += len(m.Content)
		}
	}
	if total > MaxToolContextBytes {
		t.Fatalf("tool context total %d still exceeds budget %d", total, MaxToolContextBytes)
	}
	// Nothing to do when under budget.
	small := []aiclient.Message{{Role: "tool", Content: "tiny"}}
	compactToolContext(small)
	if small[0].Content != "tiny" {
		t.Fatal("under-budget context must not be touched")
	}
}
