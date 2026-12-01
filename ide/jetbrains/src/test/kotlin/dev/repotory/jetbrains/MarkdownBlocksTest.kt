// The markdown the panes render: tables and diagrams are the two shapes an
// answer actually uses that the first subset could not show.
package dev.repotory.jetbrains

import kotlin.test.Test
import kotlin.test.assertContains
import kotlin.test.assertFalse

class MarkdownBlocksTest {

    @Test
    fun `a GFM table becomes a real table, not a wall of pipes`() {
        val html = MarkdownLite.toHtml(
            """
            | Status | Meaning |
            | --- | --- |
            | 429 | quota |
            | 404 | path |
            """.trimIndent(),
        )
        assertContains(html, "<table")
        assertContains(html, "<th align=\"left\">Status</th>")
        assertContains(html, "<td>quota</td>")
        assertFalse("<p>| Status" in html)
    }

    @Test
    fun `a divider without a header row is not a table`() {
        val html = MarkdownLite.toHtml("just text\n\n| a | b |")
        assertFalse("<table" in html, "a stray line of pipes stays text: $html")
    }

    @Test
    fun `a mermaid fence is handed to the diagram engine`() {
        val html = MarkdownLite.toHtml("```mermaid\nflowchart TD\n  A-->B\n```")
        assertContains(html, "<div class=\"mermaid\">")
        assertContains(html, "flowchart TD")
        // The source stays inside the element: the Swing fallback shows it.
        assertFalse("<pre>" in html)
    }

    @Test
    fun `table cells are escaped like any other text`() {
        val html = MarkdownLite.toHtml("| a |\n| --- |\n| <img src=x onerror=alert(1)> |")
        assertFalse("<img src=x" in html)
        assertContains(html, "&lt;img src=x")
    }
}
