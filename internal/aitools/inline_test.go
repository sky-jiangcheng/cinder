package aitools

import (
	"strings"
	"testing"
)

// The stream filter must let prose through byte-for-byte while never letting
// inline tool-call markup reach the reader — not even the chunk boundary
// shapes a real SSE stream produces. Every shape here mirrors what
// InlineToolCalls parses; if the parsers learn a new dialect, these token
// sets move with them.

func TestInlineStreamFilterForwardsPlainProse(t *testing.T) {
	var got strings.Builder
	f := newInlineStreamFilter(func(s string) { got.WriteString(s) })
	f.Push("让我查一下。")
	f.Flush()
	if got.String() != "让我查一下。" {
		t.Fatalf("prose = %q, want unchanged", got.String())
	}
}

func TestInlineStreamFilterSuppressesDSMLAcrossChunks(t *testing.T) {
	var got strings.Builder
	f := newInlineStreamFilter(func(s string) { got.WriteString(s) })
	// The live 2026-12-15 shape: a calls wrapper around two invokes, split at
	// boundaries that leave partial markers in the pending buffer.
	parts := []string{
		"<｜DSML｜ calls> <｜DSML｜ invoke name=\"grep_code\"> <｜DSML｜ parameter name=\"pattern\"",
		" string=\"true\">open</｜DSML｜ parameter> </｜DSML｜ invoke> <｜DSML｜ invoke name=\"list",
		"_projects\"> </｜DSML｜ invoke> </｜DSML｜ calls>",
	}
	for _, p := range parts {
		f.Push(p)
	}
	f.Flush()
	if strings.Contains(got.String(), "DSML") || strings.Contains(got.String(), "invoke") ||
		strings.Contains(got.String(), "parameter") {
		t.Fatalf("markup reached the deltas: %q", got.String())
	}
}

func TestInlineStreamFilterKeepsProseAroundMarkup(t *testing.T) {
	var got strings.Builder
	f := newInlineStreamFilter(func(s string) { got.WriteString(s) })
	f.Push("让我查一下。")
	f.Push("<｜DSML｜ invoke name=\"list_projects\">")
	f.Push("</｜DSML｜ invoke>")
	f.Push("查完了，结论如下。")
	f.Flush()
	if want := "让我查一下。查完了，结论如下。"; got.String() != want {
		t.Fatalf("got %q, want %q", got.String(), want)
	}
}

func TestInlineStreamFilterResolvesPartialMarkersAcrossChunks(t *testing.T) {
	var got strings.Builder
	f := newInlineStreamFilter(func(s string) { got.WriteString(s) })
	// The open token itself is split mid-way; the tail must be held, not shown.
	f.Push("abc <｜DSML｜ inv")
	f.Push("oke name=\"x\">body</｜DSML｜ invoke> done")
	// The wrapper token is split mid-way too.
	f.Push(" <｜DSML｜ ca")
	f.Push("lls> 尾部")
	f.Flush()
	if strings.Contains(got.String(), "DSML") {
		t.Fatalf("partial markup leaked: %q", got.String())
	}
	for _, want := range []string{"abc", "done", "尾部"} {
		if !strings.Contains(got.String(), want) {
			t.Errorf("prose %q lost: %q", want, got.String())
		}
	}
}

func TestInlineStreamFilterSuppressesNemotronForm(t *testing.T) {
	var got strings.Builder
	f := newInlineStreamFilter(func(s string) { got.WriteString(s) })
	// Built from the parser's own constants: the fullwidth brackets are
	// indistinguishable from lookalikes on screen, and a test string that
	// drifts by one character would pass while suppressing nothing.
	f.Push("先查 " + inlineOpen + "<function=list_projects></function>")
	f.Push(inlineClose + " 好了")
	f.Flush()
	if strings.Contains(got.String(), "tool_call") || strings.Contains(got.String(), "function") {
		t.Fatalf("nemotron markup leaked: %q", got.String())
	}
	if !strings.Contains(got.String(), "先查") || !strings.Contains(got.String(), "好了") {
		t.Fatalf("prose lost: %q", got.String())
	}
}

// A round that ends without a close must not hand the reader half a marker on
// Flush: the unclosed block is dropped, the prose before it survives.
func TestInlineStreamFilterFlushDropsUnclosedBlock(t *testing.T) {
	var got strings.Builder
	f := newInlineStreamFilter(func(s string) { got.WriteString(s) })
	f.Push("可见的前言 <｜DSML｜ invoke name=\"x\"> args without any close")
	f.Flush()
	if got.String() != "可见的前言 " {
		t.Fatalf("got %q, want the prose prefix only", got.String())
	}
}

// Cancellation (Stop) between the markup and the answer leaves the filter's
// state unused — but the same suppression guarantees the UI accumulated only
// prose up to that point, which is what the panel shows when isStreaming
// clears.
func TestInlineStreamFilterSoloWrapperAlone(t *testing.T) {
	var got strings.Builder
	f := newInlineStreamFilter(func(s string) { got.WriteString(s) })
	f.Push("<|DSML| calls>")
	f.Push("</|DSML| calls>")
	f.Flush()
	if got.String() != "" {
		t.Fatalf("ASCII wrapper leaked: %q", got.String())
	}
}
