package dev.repotory.jetbrains

import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertFalse
import kotlin.test.assertTrue

/**
 * The chat console's HTML: every value that came from the server is escaped.
 *
 * The badge was the one that was easy to forget. For a page hit the badge is
 * the page's `kind` (concept | entity | synthesis | …), and `kind` is a field
 * a person fills in when the page is written — so a badge is as
 * author-controlled as a title and has to be escaped the same way. A page
 * kind of `<img src=x onerror=…>` used to reach the pane as markup.
 *
 * These are the assertion the fix asked for: not "this one string is
 * escaped" but "no server-supplied string reaches the HTML as markup".
 */
class ChatConsoleHtmlTest {

    /**
     * The feed is the whole conversation, not a window onto its end.
     *
     * Folding older turns into one row made the panel look empty after every
     * question: the thread the reader was following disappeared. Every turn
     * now renders, oldest first, and no fold row exists to hide them.
     */
    @Test
    fun `every turn is rendered — older turns are not folded away`() {
        val turns = (1..4).map { n ->
            ChatTurn(id = "t$n", mode = ChatMode.ASK, query = "question $n", state = TurnState.DONE, answer = "answer $n")
        }
        val html = ChatConsoleHtml.render(turns, emptySet(), emptySet(), emptySet(), emptySet())

        turns.forEach { turn ->
            assertTrue(html.contains(turn.query), "question of ${turn.id} is missing")
            assertTrue(html.contains(turn.answer), "answer of ${turn.id} is missing")
        }
        assertFalse(html.contains("earlier turn"), "history must not be folded into a summary row")
    }

    @Test
    fun `a page badge is escaped — a hostile kind never reaches the pane as markup`() {
        val hit = RepotoryHit(
            type = "wiki",
            id = 42L,
            projectId = 1L,
            title = "Retry policy",
            snippet = "",
            kind = "<img src=x onerror=alert(1)>",
        )
        val html = renderCard(hit)

        // The renderer upper-cases the badge, so unescaped markup would have
        // arrived upper-cased — that is the string that must NOT be there.
        assertFalse(html.contains("<IMG SRC=X ONERROR=ALERT(1)>"))
        assertTrue(html.contains("&lt;IMG SRC=X ONERROR=ALERT(1)&gt;"))
    }

    @Test
    fun `no server-supplied string in a card reaches the HTML as markup`() {
        val hit = RepotoryHit(
            type = "wiki",
            id = 7L,
            projectId = 1L,
            title = "<b>title</b>",
            snippet = "<script>alert(2)</script>",
            kind = "<i>kind</i>",
        )
        val html = renderCard(hit)

        assertFalse(html.contains("<b>title</b>"))
        assertFalse(html.contains("<script>"))
        assertFalse(html.contains("<I>KIND</I>"))
        assertTrue(html.contains("&lt;b&gt;title&lt;/b&gt;"))
        assertTrue(html.contains("&lt;I&gt;KIND&lt;/I&gt;"))
    }

    /**
     * A card's first action continues the conversation; it does not leave.
     *
     * The card used to carry "Open in Cinder", a link out of the panel for a
     * body that was already on screen. The only useful next move is a question
     * about what was just read, so that is the action — the link carries the
     * card's address, which askAboutCard() turns into a question and sends.
     */
    @Test
    fun `an opened card offers a follow-up instead of a jump out of the panel`() {
        val hit = RepotoryHit(
            type = "note",
            id = 42L,
            projectId = 1L,
            title = "FTS5 quirk",
            snippet = "content tables answer",
        )
        val html = renderCard(hit, expanded = true)

        assertTrue(html.contains("/card/t1/note/42/ask"), "the follow-up action is missing")
        assertTrue(html.contains("Ask about this"))
        assertFalse(html.contains("Open in Cinder"))
        assertFalse(html.contains("/open"), "nothing in a card may leave the panel")
    }

    @Test
    fun `the follow-up question names the item, and a quoted title cannot break the phrase`() {
        val hit = RepotoryHit(
            type = "note",
            id = 42L,
            projectId = 1L,
            title = "the \"retry\" quirk",
            snippet = "",
        )
        assertEquals(
            "Tell me about note #42 \"the 'retry' quirk\": what it says, and why it matters.",
            followUpQuestion(hit),
        )
        assertEquals(
            "Tell me about page #7 \"Time-state graph\": what it says, and why it matters.",
            followUpQuestion(
                RepotoryHit(type = "wiki", id = 7L, projectId = 1L, title = "Time-state graph", snippet = ""),
            ),
        )
    }

    /**
     * The idle panel's question example asks the sentence it shows.
     *
     * The row is a link; the dispatcher answers it by calling askNow with
     * ChatConsoleHtml.EXAMPLE_ASK. If the label and the constant drifted apart
     * the reader would click one question and send another, so they are pinned
     * to the same string.
     */
    @Test
    fun `the idle question example shows the question it asks`() {
        val html = ChatConsoleHtml.render(
            emptyList(),
            collapsedTurns = emptySet(),
            expandedSources = emptySet(),
            expandedCards = emptySet(),
            expandedThoughts = emptySet(),
        )

        assertTrue(html.contains("//example/ask"), "the example row is missing")
        assertTrue(
            html.contains(ChatConsoleHtml.EXAMPLE_ASK),
            "the label must be the question the click sends",
        )
    }

    /**
     * The empty state names the panel's one prerequisite before the reader
     * asks — and only when the endpoint is actually missing.
     *
     * The panel can search the notes and pages without an endpoint, but only
     * the endpoint answers, so the hint must appear exactly when there is
     * nothing to answer with, and carry the one action that fixes it.
     */
    @Test
    fun `the empty state names the missing endpoint only when it is unconfigured`() {
        val unconfigured = ChatConsoleHtml.render(
            emptyList(),
            collapsedTurns = emptySet(),
            expandedSources = emptySet(),
            expandedCards = emptySet(),
            expandedThoughts = emptySet(),
            providerConfigured = false,
        )
        assertTrue(unconfigured.contains("//configure-provider"), "the setup hint must offer the fix")
        assertTrue(unconfigured.contains("Configure AI provider"), "the hint's action must be labelled")

        val configured = ChatConsoleHtml.render(
            emptyList(),
            collapsedTurns = emptySet(),
            expandedSources = emptySet(),
            expandedCards = emptySet(),
            expandedThoughts = emptySet(),
            providerConfigured = true,
        )
        assertFalse(configured.contains("//configure-provider"), "a configured panel must not nag")
        // The examples stay: the hint is an addition, not a replacement.
        assertTrue(configured.contains("//example/ask"), "the examples must still render")
    }

    // -------------------------------------------------- in-flight ask control

    private fun renderAsk(turn: ChatTurn, patchEditsEnabled: Boolean = false): String = ChatConsoleHtml.render(
        listOf(turn),
        collapsedTurns = emptySet(),
        expandedSources = emptySet(),
        expandedCards = emptySet(),
        expandedThoughts = emptySet(),
        patchEditsEnabled = patchEditsEnabled,
    )

    @Test
    fun `a diff is inert until code edits are enabled`() {
        val answer = "Try this:\n```diff\n--- a/a.txt\n+++ b/a.txt\n@@ -1 +1 @@\n-old\n+new\n```\n"
        val turn = ChatTurn(
            id = "p1", mode = ChatMode.ASK, query = "q", state = TurnState.DONE, answer = answer,
        )
        val off = renderAsk(turn)
        assertTrue(off.contains("//configure-code-edits"), "a detected patch must say how to enable edits")
        assertFalse(off.contains("//turn/p1/apply-patch"), "the default must not offer a write")

        val on = renderAsk(turn, patchEditsEnabled = true)
        assertTrue(on.contains("//turn/p1/apply-patch"), "an opted-in panel offers the apply action")
        assertTrue(on.contains("Patch · 1 file · +1 / -1"), "the action carries a reviewable summary")
        assertFalse(on.contains("//configure-code-edits"), "an enabled panel must not nag")
    }

    @Test
    fun `a streaming answer is painted as it arrives, with a stop control`() {
        val turn = ChatTurn(
            id = "t1",
            mode = ChatMode.ASK,
            query = "q",
            state = TurnState.PENDING,
            answer = "the gateway retries",
        )
        val html = renderAsk(turn)
        assertTrue(html.contains("the gateway retries"), "the streamed text must be visible")
        assertTrue(html.contains("/turn/t1/stop"), "a pending ask offers Stop")
        assertFalse(html.contains("Working"), "a streamed answer replaces the spinner")
    }

    @Test
    fun `a pending ask with no text yet shows the spinner and Stop`() {
        val turn = ChatTurn(id = "t1", mode = ChatMode.ASK, query = "q", state = TurnState.PENDING)
        val html = renderAsk(turn)
        assertTrue(html.contains("Working"))
        assertTrue(html.contains("/turn/t1/stop"))
    }

    @Test
    fun `a finished ask offers copy and re-ask`() {
        val turn = ChatTurn(
            id = "t1",
            mode = ChatMode.ASK,
            query = "q",
            state = TurnState.DONE,
            answer = "an answer",
        )
        val html = renderAsk(turn)
        assertTrue(html.contains("/turn/t1/copy"))
        assertTrue(html.contains("/turn/t1/reask"))
        assertFalse(html.contains("/turn/t1/stop"), "a settled ask cannot be stopped")
    }

    @Test
    fun `a failed ask offers retry`() {
        val turn = ChatTurn(id = "t1", mode = ChatMode.ASK, query = "q", state = TurnState.ERROR, error = "boom")
        val html = renderAsk(turn)
        assertTrue(html.contains("/turn/t1/retry"))
        assertFalse(html.contains("/turn/t1/copy"), "there is no answer to copy")
    }

    @Test
    fun `a failed ask offers the continue options alongside retry`() {
        val turn = ChatTurn(id = "t1", mode = ChatMode.ASK, query = "q", state = TurnState.ERROR, error = "boom")
        val html = renderAsk(turn)
        assertTrue(html.contains("How to continue:"), "an unanswered turn offers the options")
        assertTrue(html.contains("/turn/t1/clarify/code"), "the read-source option is offered")
        assertTrue(html.contains("/turn/t1/clarify/stats"), "the code-stats option is offered")
        assertTrue(html.contains("/turn/t1/clarify/supplement"), "the add-context option is offered")
    }

    @Test
    fun `a cancelled ask says it was stopped and keeps what arrived`() {
        val turn = ChatTurn(
            id = "t1",
            mode = ChatMode.ASK,
            query = "q",
            state = TurnState.DONE,
            answer = "partial answer",
            cancelled = true,
        )
        val html = renderAsk(turn)
        assertTrue(html.contains("partial answer"))
        assertTrue(html.contains("Stopped by the reader"))
        assertTrue(html.contains("/turn/t1/copy"))
        assertTrue(html.contains("/turn/t1/reask"))
    }

    /** One card inside one turn — the smallest thing that renders a badge. */
    private fun renderCard(hit: RepotoryHit, expanded: Boolean = false): String {
        val turn = ChatTurn(
            id = "t1",
            mode = ChatMode.PAGES,
            query = "q",
            state = TurnState.DONE,
            cards = listOf(ChatCard(hit)),
        )
        return ChatConsoleHtml.render(
            listOf(turn),
            collapsedTurns = emptySet(),
            expandedSources = emptySet(),
            expandedCards = if (expanded) setOf("t1/${hit.type}/${hit.id}") else emptySet(),
            expandedThoughts = emptySet(),
        )
    }
}
