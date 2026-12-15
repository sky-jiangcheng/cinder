// Cinder for JetBrains — the chat console's HTML.
//
// The Swing half of the conversation feed (ADR-0036 decision 8: the two IDE
// surfaces must LOOK the same; only "how Swing draws HTML" may differ).
//
// Swing's JEditorPane speaks a small dialect of HTML 3.2 with partial CSS:
// no flexbox, no CSS variables, no external stylesheets. The rules below stay
// inside it — a <style> block on the kit plus inline styles, colours pulled
// from the IDE's own UIManager keys so the feed follows the theme.
//
// Every interactive thing is an <a> with a "repotory:" href. HTMLEditorKit's
// LinkController fires a HyperlinkEvent for a click on a link in a
// read-only pane, and the event carries the raw href as its description —
// which is how the feed dispatches a click on a fold row, a card or an
// action without any Swing geometry maths.
package dev.repotory.jetbrains

import com.intellij.ui.JBColor
import java.awt.Color

/** The console's HTML — the feed, the cards, the source lists. */
internal object ChatConsoleHtml {

    /** The href scheme every action in the feed uses. */
    const val LINK_SCHEME = "repotory:"

    /**
     * The document wrapper the Swing renderer needs.
     *
     * One constant, because two renderers use it: the full-page form here and
     * the fallback in ChatFeedView (which receives only the fragment).
     */
    const val BODY_OPEN = "<html><body style=\"margin:0px; padding:8px 10px 14px 10px;\">"
    const val BODY_CLOSE = "</body></html>"

    /**
     * The idle panel's question example.
     *
     * Here, not inline in the HTML: the row is a link that ASKS, so the
     * dispatcher needs the same sentence the reader clicked — one constant, or
     * the label and the question drift apart.
     */
    const val EXAMPLE_ASK = "Why was the retry budget raised?"

    /** Colours pulled from the IDE theme, as #rrggbb for the HTML renderer. */
    private val meta: String get() = metaColorHex()
    private val border: String get() = colorHex(JBColor.border())

    /**
     * The wash behind a question.
     *
     * Mixed from the theme's own two colours (6% of the way toward the
     * foreground), the same ratio the segmented track and the VS Code panel's
     * `textCodeBlock-background` wash use — so the block reads as part of the
     * theme in every scheme instead of as a pasted grey box.
     */
    private val tint: String
        get() = colorHex(tintColor())

    /**
     * The text colour ON the wash.
     *
     * The browser feed inherits the panel's foreground, which is light in a
     * dark theme — on a light wash that made the question unreadable (the
     * Swing pane never showed it, because it defaults to black). Picked from
     * the wash's own luminance, so both renderers and both themes agree.
     */
    private val tintText: String
        get() {
            val c = tintColor()
            val luminance = (0.299 * c.red + 0.587 * c.green + 0.114 * c.blue) / 255.0
            return if (luminance > 0.55) "#000000" else "#ffffff"
        }

    private fun tintColor(): Color {
        val bg = JBColor.background()
        val fg = JBColor.foreground()
        fun mix(base: Int, toward: Int): Int = (base + (toward - base) * 0.06).toInt()
        return Color(mix(bg.red, fg.red), mix(bg.green, fg.green), mix(bg.blue, fg.blue))
    }

    /**
     * The whole feed: every turn, oldest first.
     *
     * Nothing is hidden. A conversation whose older turns are folded away is
     * not a conversation — the reader cannot follow the thread, and the panel
     * looks empty after every question. Folding is per-turn and explicit
     * (the ▾ in a turn's head), never something the renderer decides.
     */
    fun render(
        turns: List<ChatTurn>,
        collapsedTurns: Set<String>,
        expandedSources: Set<String>,
        expandedCards: Set<String>,
        expandedThoughts: Set<String>,
        providerConfigured: Boolean = true,
        patchEditsEnabled: Boolean = false,
    ): String =
        BODY_OPEN +
            content(
                turns, collapsedTurns, expandedSources, expandedCards, expandedThoughts,
                providerConfigured, patchEditsEnabled,
            ) +
            BODY_CLOSE

    /**
     * The feed WITHOUT the html/body wrapper, for the browser-based feed.
     *
     * The JCEF view loads its own shell once (background, font, the diagram
     * engine) and then swaps this fragment into it — re-loading a whole
     * document on every repaint would flash white and rebuild the engine.
     */
    fun content(
        turns: List<ChatTurn>,
        collapsedTurns: Set<String>,
        expandedSources: Set<String>,
        expandedCards: Set<String>,
        expandedThoughts: Set<String>,
        providerConfigured: Boolean = true,
        patchEditsEnabled: Boolean = false,
    ): String {
        val sb = StringBuilder()
        if (turns.isEmpty()) {
            sb.append(emptyStateHtml(providerConfigured))
        } else {
            for (turn in turns) {
                sb.append(
                    turnHtml(turn, collapsedTurns, expandedSources, expandedCards, expandedThoughts, patchEditsEnabled),
                )
            }
        }
        return sb.toString()
    }

    /** Shared text is escaped, never interpreted as HTML (including titles and source labels). */
    fun renderShared(state: SharedChatState): String = BODY_OPEN + contentShared(state) + BODY_CLOSE

    /** The shared view's body, for the browser-based feed; see [content]. */
    fun contentShared(state: SharedChatState): String = buildString {
        append("<h3>Warden shared conversations</h3>")
        append("<p>Knowledge-base Q&amp;A through the shared memory layer — not Warden's local provider. " +
            "History is shared; local Ask/Notes/Pages history stays in this panel.</p>")
        if (state.syncError.isNotBlank()) append(sharedText("Not synced", state.syncError))
        if (state.operationError.isNotBlank()) append(sharedText("Operation failed", state.operationError))
        val thread = state.selected
        if (thread == null) {
            append("<p>Select an existing conversation, or explicitly choose New conversation.</p>")
        } else {
            append(sharedText(thread.title, thread.path.ifBlank { "All projects" }))
            if (state.messages.isEmpty() && state.pending.isEmpty()) {
                append("<p>No messages loaded yet. Send a knowledge-base question when ready.</p>")
            }
            val pending = state.pending.associateBy { it.userId }
            val ids = state.messages.map { it.id }.toSet()
            for (group in sharedMessageGroups(state.messages)) {
                for (message in group) {
                    val origin = if (message.role == "assistant" && message.source == "jetbrains") {
                        "jetbrains · knowledge-base Q&A"
                    } else message.source
                    append(sharedText("${message.role} · $origin · ${message.createdAt}", message.content))
                    if (message.role == "assistant" && group.first().role != "user") {
                        append(sharedText("Unpaired reply", message.replyTo ?: "No replyTo supplied"))
                    }
                }
                pending[group.first().id]?.let { append(sharedPendingHtml(it, ids)) }
                append("<hr>")
            }
            state.pending.filter { it.userId !in ids }.forEach {
                append(sharedText("user · jetbrains · not yet synced", it.question))
                append(sharedPendingHtml(it, ids))
            }
        }
    }

    private fun sharedPendingHtml(job: SharedPending, storedIds: Set<String>): String = buildString {
        if (job.answer != null && job.userId + "-reply" !in storedIds) {
            append(sharedText("Knowledge-base answer · not yet synced", job.answer))
        }
        if (job.busy) append("<p><i>Saving / asking the knowledge base…</i></p>")
        if (job.error.isNotBlank()) {
            append(sharedText("Request failed · retained in this panel", job.error))
            // userId is generated locally, not a server-supplied href fragment.
            append("<p><a href=\"${LINK_SCHEME}//shared/retry/${esc(job.userId)}\">Retry failed request / sync</a></p>")
        }
    }

    private fun sharedText(label: String, text: String): String =
        "<p><b>${esc(label)}</b></p><div>${esc(text).replace("\n", "<br>")}</div>"

    // ------------------------------------------------------------- the pieces

    /**
     * The idle panel before the first question.
     *
     * Copy only talks about ACTIONS (ADR-0044 decision 4): one line of what
     * the panel does, then three tappable examples. The old four-paragraph
     * pitch described the product instead of telling the reader what to do.
     */
    private fun emptyStateHtml(providerConfigured: Boolean): String = """
        <p style="font-size:13pt; font-weight:bold; margin-top:10px; margin-bottom:6px;">Ask what your project knows.</p>
        <p style="color:$meta; margin-top:0px;">Cinder answers from the notes your coding agents left behind, with the sources listed.</p>
        ${if (!providerConfigured) setupHintHtml() else ""}
        <table width="100%" cellpadding="0" cellspacing="0" style="margin-top:10px;">
        <tr><td style="padding:4px 0;"><a href="${LINK_SCHEME}//example/ask">→ ${EXAMPLE_ASK}</a></td></tr>
        <tr><td style="padding:4px 0;"><a href="${LINK_SCHEME}//example/notes">→ Search the notes &amp; todos</a></td></tr>
        <tr><td style="padding:4px 0;"><a href="${LINK_SCHEME}//example/pages">→ Browse the approved knowledge pages</a></td></tr>
        </table>
    """.trimIndent()

    /**
     * The empty state's prerequisite hint: name the one thing the panel needs
     * before the reader asks.
     *
     * The panel can search the notes and pages without an endpoint, but only
     * the endpoint ANSWERS. Stating that before the first question turns the
     * most common failure (a 404 on the first ask) into a one-click setup
     * step instead of an error the reader has to diagnose.
     */
    private fun setupHintHtml(): String =
        "<table width=\"100%\" cellpadding=\"0\" cellspacing=\"0\" " +
            "style=\"margin-top:10px; border:1px dashed $border;\">" +
            "<tr><td style=\"padding:6px 9px; font-size:9pt;\">" +
            "<b>Set the AI endpoint to get answers</b> — the panel can still search your " +
            "notes and pages without it. " +
            "<a href=\"${LINK_SCHEME}//configure-provider\">Configure AI provider →</a>" +
            "</td></tr></table>"

    /** The folded history: one row for every turn older than the visible ones. */
    /**
     * One turn: the question, and everything it produced.
     *
     * The question sits on a wash of its own (the VS Code panel's `.turn-head`)
     * so it cannot merge into the answer under it — one column of text where
     * the question and the reply look alike is the thing that made a long
     * thread unreadable. The mode label is coloured per face: it is the only
     * thing that says which part of the knowledge base answered.
     */
    private fun turnHtml(
        turn: ChatTurn,
        collapsedTurns: Set<String>,
        expandedSources: Set<String>,
        expandedCards: Set<String>,
        expandedThoughts: Set<String>,
        patchEditsEnabled: Boolean,
    ): String {
        val collapsed = turn.id in collapsedTurns
        val label = turn.mode.label.uppercase()
        val color = modeColor(turn.mode)
        // A collapsed turn is only its head, so the gap the body would have
        // carried has to move onto the head itself.
        val headGap = if (collapsed) 14 else 2
        val sb = StringBuilder()
        sb.append(
            """
            <table width="100%" cellpadding="4" cellspacing="0" style="margin-bottom:${headGap}px;">
            <tr>
              <td valign="top" bgcolor="$tint" style="width:40px;"><span style="font-size:8pt; font-weight:bold; color:$color;">$label</span></td>
              <td valign="top" bgcolor="$tint" style="font-weight:bold; color:$tintText;">${esc(turn.query)}</td>
              <td valign="top" bgcolor="$tint" align="right" style="width:14px;"><a href="${LINK_SCHEME}//turn/${turn.id}/toggle">${if (collapsed) "▸" else "▾"}</a></td>
            </tr>
            </table>
            """.trimIndent(),
        )
        if (!collapsed) {
            sb.append("<div style=\"margin-left:5px; margin-bottom:12px;\">")
            sb.append(turnBodyHtml(turn, expandedSources, expandedCards, expandedThoughts, patchEditsEnabled))
            sb.append("</div>")
        }
        return sb.toString()
    }

    /** The body of one turn: the answer, or the cards. */
    private fun turnBodyHtml(
        turn: ChatTurn,
        expandedSources: Set<String>,
        expandedCards: Set<String>,
        expandedThoughts: Set<String>,
        patchEditsEnabled: Boolean,
    ): String {
        if (turn.state == TurnState.PENDING) {
            // A streamed answer is shown as it forms: the ask tool emits the
            // reply as deltas while the model is still answering, and waiting
            // for the whole response means a multi-second call shows nothing
            // until it is done. The streamed text is escaped, not
            // markdown-parsed — the settled turn renders the parsed answer.
            val streamed = if (turn.answer.isNotBlank()) {
                "<div style=\"font-size:9pt;\">" + esc(turn.answer).replace("\n", "<br>") + "</div>"
            } else {
                "<p><i>Working…</i></p>"
            }
            return streamed + turnActionsHtml(turn, patchEditsEnabled)
        }
        if (turn.state == TurnState.ERROR) {
            return errorBoxHtml(turn.error.ifBlank { "The request failed." }) + turnActionsHtml(turn, patchEditsEnabled)
        }
        if (turn.mode == ChatMode.ASK) {
            val split = splitThinking(turn.answer)
            val answer = when {
                // The source list could not be parsed: show the tool's text as
                // it came, so nothing is swallowed.
                turn.verbatim -> if (split.body.isBlank()) "" else "<pre>" + esc(split.body) + "</pre>"
                split.body.isBlank() -> ""
                else -> MarkdownLite.toHtml(split.body)
            }
            // A stopped ask is not a failure: say what happened instead of
            // letting the answer look like a truncated one.
            val stopped = if (turn.cancelled) {
                "<p style=\"font-size:8pt; color:$meta;\">Stopped by the reader — the answer above is what had arrived.</p>"
            } else {
                ""
            }
            return thoughtsHtml(turn, split.thoughts, expandedThoughts) + answer +
                sourcesHtml(turn, expandedSources) + stopped + turnActionsHtml(turn, patchEditsEnabled)
        }
        val sb = StringBuilder()
        for (card in turn.cards) {
            sb.append(cardHtml(turn, card, expandedCards))
        }
        if (turn.scopeNote.isNotBlank()) {
            sb.append("<p style=\"font-size:8pt; color:$meta;\">${esc(turn.scopeNote)}</p>")
        }
        return sb.toString()
    }

    /**
     * The controls under an ask turn.
     *
     * Stop while it is still answering; retry a failed one or re-ask a
     * finished one; copy the answer. These are decisions about the reader's own
     * question, so they sit with the turn rather than in the header — a global
     * "Stop" would have nothing to point at once the question has settled.
     */
    private fun turnActionsHtml(turn: ChatTurn, patchEditsEnabled: Boolean): String {
        if (turn.mode != ChatMode.ASK) return ""
        val sb = StringBuilder()
        sb.append("<p style=\"font-size:9pt; margin-top:6px;\">")
        when {
            turn.state == TurnState.PENDING ->
                sb.append("<a href=\"${LINK_SCHEME}//turn/${turn.id}/stop\">Stop</a>")
            turn.state == TurnState.ERROR ->
                sb.append("<a href=\"${LINK_SCHEME}//turn/${turn.id}/retry\">Retry</a>")
            else -> {
                // Built as a list so the separator only appears BETWEEN the
                // actions: a blank answer must not leave a leading " · ".
                val actions = mutableListOf<String>()
                if (turn.answer.isNotBlank()) {
                    actions += "<a href=\"${LINK_SCHEME}//turn/${turn.id}/copy\">Copy</a>"
                }
                actions += "<a href=\"${LINK_SCHEME}//turn/${turn.id}/reask\">Re-ask</a>"
                sb.append(actions.joinToString(" · "))
                // A diff is a proposal, not a change: it gets its own row so the
                // write action cannot be mistaken for a copy or re-ask. When
                // code edits are off (the default), the row says what to turn
                // on instead of hiding the patch the model just wrote.
                val label = patchLabel(turn.answer)
                if (label != null) {
                    sb.append(
                        if (patchEditsEnabled) {
                            "<br><span style=\"color:$meta;\">$label</span> · " +
                                "<a href=\"${LINK_SCHEME}//turn/${turn.id}/apply-patch\">Apply to editor</a>"
                        } else {
                            "<br><span style=\"color:$meta;\">Patch detected — code edits are off.</span> " +
                                "<a href=\"${LINK_SCHEME}//configure-code-edits\">Enable in settings</a>"
                        },
                    )
                }
            }
        }
        sb.append("</p>")
        if (isUnanswered(turn)) {
            sb.append(clarifyOptionsHtml(turn))
        }
        return sb.toString()
    }

    /**
     * The "How to continue" options under an ASK turn that produced no usable
     * answer (a failure, a keyword fallback, or an empty reply).
     *
     * Three ways forward, in the order they should be tried: route the
     * re-ask to the tool family that fits (read the source, or read the code
     * statistics), and - when neither route is the reader's intent - hand the
     * composer back so they add the context the model was missing and continue
     * in the next round. The options are a static set, so they render from the
     * turn's state alone; nothing is stored.
     */
    private fun clarifyOptionsHtml(turn: ChatTurn): String {
        val lead = "How to continue:"
        val codeLink = "<a href=\"${LINK_SCHEME}//turn/${turn.id}/clarify/code\">Read the source code</a>"
        val statsLink = "<a href=\"${LINK_SCHEME}//turn/${turn.id}/clarify/stats\">Answer from code statistics</a>"
        val suppLink = "<a href=\"${LINK_SCHEME}//turn/${turn.id}/clarify/supplement\">Add context &amp; continue</a>"
        val items = listOf(codeLink, statsLink, suppLink)
        return "<p style=\"font-size:9pt; margin-top:8px; color:$meta;\">" +
            "<b>${esc(lead)}</b> " +
            items.joinToString(" · ") +
            "</p>"
    }

    /**
     * The source list of an answer, folded by default.
     *
     * The answer is the body; the evidence is its footnote (ADR-0036
     * decision 3), so the list stays closed until the reader asks for it.
     */
    /**
     * The model's inline reasoning, folded behind one row.
     *
     * The model often thinks before it answers, and a gateway that does not
     * separate reasoning_content leaves those notes in content. They are the
     * model's working, not the answer, so they stay behind a row that says
     * what they are — the same shape CodeBuddy and other IDE agents show.
     *
     * Swing's HTML kit has no <details>, so the fold is the link-and-rerender
     * shape the Sources list already uses: the row carries the state, and the
     * content is emitted only while the turn is open.
     */
    private fun thoughtsHtml(
        turn: ChatTurn,
        thoughts: List<String>,
        expandedThoughts: Set<String>,
    ): String {
        if (thoughts.isEmpty()) return ""
        val open = turn.id in expandedThoughts
        val sb = StringBuilder()
        sb.append(
            "<p style=\"margin:0 0 4px 0; font-size:9pt;\">" +
                "<a href=\"${LINK_SCHEME}//turn/${turn.id}/think\">Thinking ${if (open) "\u25be" else "\u25b8"}</a>" +
                "</p>",
        )
        if (!open) return sb.toString()
        for (thought in thoughts) {
            sb.append(
                "<div style=\"margin:0 0 8px 6px; padding-left:8px; border-left:2px solid $meta; color:$meta;\">" +
                    MarkdownLite.toHtml(thought) +
                    "</div>",
            )
        }
        return sb.toString()
    }

    private fun sourcesHtml(turn: ChatTurn, expandedSources: Set<String>): String {
        if (turn.sources.isEmpty()) return ""
        val open = turn.id in expandedSources
        val sb = StringBuilder()
        sb.append(
            "<p style=\"margin-top:6px; font-size:9pt;\">" +
                "<a href=\"${LINK_SCHEME}//turn/${turn.id}/sources\">Sources (${turn.sources.size}) ${if (open) "▾" else "▸"}</a>" +
                "</p>",
        )
        if (!open) return sb.toString()
        sb.append("<table width=\"100%\" cellpadding=\"0\" cellspacing=\"0\" style=\"margin-left:6px;\">")
        for (source in turn.sources) {
            val metaParts = mutableListOf("id ${source.id}")
            source.slug?.let { metaParts.add("slug $it") }
            source.project?.let { metaParts.add("project $it") }
            sb.append(
                "<tr><td style=\"font-size:9pt; padding-bottom:3px;\">" +
                    "<b>[${esc(source.ref)}]</b> <b>${esc(source.type)}</b> ${esc(source.title)} " +
                    "<span style=\"color:$meta;\">(${esc(metaParts.joinToString(", "))})</span>" +
                    "</td></tr>",
            )
        }
        sb.append("</table>")
        return sb.toString()
    }

    /**
     * One card: the hit, its body once it is open, and its actions.
     *
     * EVERY value that came from the server goes through [esc] before it
     * reaches the HTML. The badge is the one that was easy to forget: for a
     * page hit it is the page's `kind` (concept | entity | synthesis | …),
     * and `kind` is a field a user fills in when the page is written — so a
     * badge is as author-controlled as a title, and it must be escaped the
     * same way.
     */
    private fun cardHtml(turn: ChatTurn, card: ChatCard, expandedCards: Set<String>): String {
        val hit = card.hit
        val key = "${turn.id}/${hit.type}/${hit.id}"
        val open = key in expandedCards
        val badge = badgeLabel(hit).uppercase()
        val badgeColor = badgeColor(hit)
        val sb = StringBuilder()
        sb.append(
            """
            <table width="100%" cellpadding="4" cellspacing="0" style="border:1px solid $border; margin-bottom:6px;">
            <tr><td>
              <table width="100%" cellpadding="0" cellspacing="0"><tr>
                <td valign="top" style="padding-right:6px;"><span style="font-size:8pt; color:$badgeColor;">${esc(badge)}</span></td>
                <td valign="top" style="font-weight:bold;"><a href="${LINK_SCHEME}//card/${turn.id}/${hit.type}/${hit.id}/toggle">${esc(hit.title.ifBlank { "(untitled)" })}</a></td>
                <td valign="top" align="right" style="font-size:8pt; color:$meta;">#${hit.id}</td>
              </tr></table>
            """.trimIndent(),
        )
        if (hit.snippet.isNotBlank()) {
            sb.append("<div style=\"font-size:9pt; color:$meta;\">${esc(snippetPlain(hit.snippet))}</div>")
        }
        if (open) {
            sb.append("<div style=\"margin-top:5px;\">")
            sb.append(cardBodyHtml(card))
            sb.append("</div>")
            sb.append(cardActionsHtml(turn, hit))
        }
        sb.append("</td></tr></table>")
        return sb.toString()
    }

    /** The body of an opened card: the note, the page, the excerpt or the failure. */
    private fun cardBodyHtml(card: ChatCard): String = when (val body = card.body) {
        null -> "<p><i>Loading…</i></p>"
        is CardBody.NoteBody -> {
            val note = body.note
            val meta = buildString {
                append("note · #").append(note.id)
                if (note.updatedAt.isNotBlank()) append(" · updated ").append(note.updatedAt.take(10))
                if (note.tags.isNotBlank()) append(" · ").append(esc(note.tags))
            }
            "<p style=\"font-weight:bold;\">${esc(note.title.ifBlank { "(untitled)" })}</p>" +
                "<p style=\"font-size:8pt; color:$meta;\">$meta</p>" +
                MarkdownLite.toHtml(note.body)
        }
        is CardBody.PageBody -> {
            val page = body.page
            val meta = buildString {
                append(esc(page.kind.ifBlank { "page" }))
                append(" · #").append(page.id)
                if (page.slug.isNotBlank()) append(" · /").append(esc(page.slug))
                append(" · ").append(if (page.projectId > 0) "project ${page.projectId}" else "global")
                if (page.updatedAt.isNotBlank()) append(" · updated ").append(page.updatedAt.take(10))
                if (page.source.isNotBlank()) append(" · ").append(esc(page.source))
            }
            "<p style=\"font-weight:bold;\">${esc(page.title.ifBlank { "(untitled)" })}</p>" +
                "<p style=\"font-size:8pt; color:$meta;\">$meta</p>" +
                MarkdownLite.toHtml(page.content)
        }
        is CardBody.TextBody -> if (body.isError) {
            errorBoxHtml(body.text.ifBlank { "This item could not be read." })
        } else {
            "<p style=\"font-size:9pt; color:$meta;\">excerpt</p>" +
                "<p>${esc(body.text)}</p>"
        }
    }

    /**
     * The actions of an opened card — the same set the VS Code console ships.
     *
     * No "Open in Cinder": the body is already on screen, so the only thing
     * that button ever added was a way OUT of the feed. A reader who wants
     * more about the card wants it answered, not relocated — "Ask about this"
     * puts that question in the composer and sends it.
     */
    private fun cardActionsHtml(turn: ChatTurn, hit: RepotoryHit): String {
        val sb = StringBuilder()
        sb.append("<p style=\"font-size:9pt; margin-top:6px;\">")
        sb.append("<a href=\"${LINK_SCHEME}//card/${turn.id}/${hit.type}/${hit.id}/ask\">Ask about this</a>")
        if (hit.type == "note") {
            sb.append(" · <a href=\"${LINK_SCHEME}//card/${turn.id}/${hit.type}/${hit.id}/edit\">Edit</a>")
            sb.append(" · <a href=\"${LINK_SCHEME}//card/${turn.id}/${hit.type}/${hit.id}/create\">New note here</a>")
            sb.append(" · <a href=\"${LINK_SCHEME}//card/${turn.id}/${hit.type}/${hit.id}/organize\">AI Tidy</a>")
        }
        sb.append("</p>")
        return sb.toString()
    }

    /** A failure, boxed so it cannot be mistaken for an answer. */
    private fun errorBoxHtml(message: String): String =
        "<table width=\"100%\" cellpadding=\"5\" cellspacing=\"0\" style=\"border:1px solid ${errorColor()};\">" +
            "<tr><td style=\"font-size:9pt;\">${esc(message)}</td></tr></table>"

    /** The colour of a kind badge, paired light/dark so it follows the theme. */
    private fun badgeColor(hit: RepotoryHit): String = when (hit.type) {
        "todo" -> colorHex(JBColor(Color(0x8B, 0x6F, 0x3A), Color(0xD9, 0xB7, 0x73)))
        "wiki" -> colorHex(JBColor(Color(0x6F, 0x42, 0xC1), Color(0xD2, 0xA8, 0xFF)))
        else -> colorHex(JBColor(Color(0x1D, 0x4E, 0xD8), Color(0x60, 0xA5, 0xFA)))
    }

    /**
     * The colour of a mode label — the same three the VS Code panel uses for
     * `.mode.ask` / `.mode.notes` / `.mode.pages`, so a Notes turn is amber on
     * both IDEs and the reader learns the mapping once.
     */
    private fun modeColor(mode: ChatMode): String = when (mode) {
        ChatMode.ASK -> colorHex(JBColor(Color(0x1D, 0x4E, 0xD8), Color(0x60, 0xA5, 0xFA)))
        ChatMode.NOTES -> colorHex(JBColor(Color(0x8B, 0x6F, 0x3A), Color(0xD9, 0xB7, 0x73)))
        ChatMode.PAGES -> colorHex(JBColor(Color(0x6F, 0x42, 0xC1), Color(0xD2, 0xA8, 0xFF)))
    }

    /** The failure colour, paired light/dark. */
    private fun errorColor(): String =
        colorHex(JBColor(Color(0xC0, 0x3A, 0x2B), Color(0xE8, 0x6C, 0x5A)))

    /** A colour as #rrggbb, for the HTML renderer. */
    private fun colorHex(color: Color): String =
        String.format("#%02x%02x%02x", color.red, color.green, color.blue)
}
