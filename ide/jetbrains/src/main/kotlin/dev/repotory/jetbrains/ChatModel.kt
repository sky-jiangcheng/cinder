// Cinder for JetBrains — the chat console's data contract (ADR-0036).
//
// The panel is a CONVERSATION, not a result list: a turn is one question and
// its answer, the turns stay in the feed, the old ones fold away, and the
// detail of an item opens IN PLACE inside the turn that produced it — there
// is no second pane.
//
// This file is the whole shape, so a renamed field cannot drift into a
// silently ignored value: the session fills these, the Swing renderer reads
// them, and both sides import the same types.
//
// It is deliberately free of IntelliJ APIs. The conversation model has to be
// unit-testable without an IDE — the same reason the MCP protocol client and
// the payload parsers are (ADR-0035): a rule that only a running IDE can
// check is a rule nobody checks.
//
// The DATA lives in the session, the FOLD STATE lives in the UI: a collapsed
// turn must stay collapsed while other turns arrive, which is exactly the
// Cline panel's known pain point (its collapse switches reset every time the
// panel is reopened).
package dev.repotory.jetbrains

/**
 * Which knowledge face a turn talks to. Ask is the default (ADR-0036 decision 4).
 *
 * The tool and the placeholder travel with the mode: one place decides which
 * surface a question goes to, so the panel cannot show one mode's wording
 * over another mode's answer.
 */
enum class ChatMode(val label: String, val placeholder: String, val tool: String) {
    ASK("Ask", "Ask about this project…", "repotory_ask"),
    NOTES("Notes", "Search notes & todos…", "repotory_notes_search"),
    PAGES("Pages", "Search approved knowledge pages…", "repotory_wiki_search"),
}

/** How a turn ended. A failed turn is a state, never an empty answer. */
enum class TurnState { PENDING, DONE, ERROR }

/** The severity of an announcement (the bar at the top of the panel). */
enum class ChatLevel { INFO, WARN, ERROR }

/**
 * The panel's scope: which project it is locked to.
 *
 * `locked` is a DEFAULT, not a restriction — the chip opens and the panel goes
 * back to cross-project. [projectId] is 0 when the workspace resolves to no
 * project, and then there is nothing to lock to.
 */
data class ScopeState(
    /** The project the workspace resolves to; 0 when it resolves to none. */
    val projectId: Long = 0,
    /** The project's display name ("" when there is none). */
    val projectName: String = "",
    /** The repository folder inside the project, when the workspace is in one. */
    val repository: String = "",
    /** True when the panel filters to that project. */
    val locked: Boolean = false,
)

/**
 * One cited source of an `repotory_ask` answer.
 *
 * The MCP tool answers in TEXT (`[P1] page "Title" (id 42, project Foo)`), so
 * this is a parsed view of a text line, not a service type. It exists so the
 * reader can see what P1 is — a ref that means nothing is worse than no answer.
 */
data class EvidenceSource(
    /** The bracketed ref the answer cites: "P1" (a page) or "N3" (a note). */
    val ref: String,
    /** The id space the source lives in: "page" or "note". */
    val type: String,
    /** The source's title. */
    val title: String,
    /** The stable id within its own type. */
    val id: Long,
    /** The page slug (pages only). */
    val slug: String? = null,
    /** The owning project's name. */
    val project: String? = null,
)

/**
 * The parsed answer of `repotory_ask`.
 *
 * The tool answers in TEXT, so the source list has to be read back out of the
 * reply. `parsed` is the honest flag: when the source lines do not match the
 * contract, the whole text is shown VERBATIM instead of a half-list — a
 * swallowed source is worse than an unparsed one (ADR-0036).
 */
data class AskAnswer(
    /** The reply without the source list; empty when the parse failed. */
    val answer: String,
    /** The tool's raw text, always. */
    val raw: String,
    /** The parsed sources; empty when the parse failed. */
    val sources: List<EvidenceSource>,
    /** False when the source list could not be parsed — render `raw` verbatim. */
    val parsed: Boolean,
)

/**
 * The body of a card once it has been opened in place.
 *
 * Three shapes, because three kinds of thing can be behind a card: a note
 * has a row to read, an approved page has a body plus a graph, and a todo has
 * nothing but the matched excerpt.
 */
sealed interface CardBody {
    /** The whole note (repotory_notes_read). */
    data class NoteBody(val note: NoteDetail) : CardBody

    /** The whole approved page (repotory_wiki_read). */
    data class PageBody(val page: WikiPageDetail) : CardBody

    /**
     * Plain text: the matched excerpt, or the failure that kept the body from
     * arriving. [isError] marks the failure — a card must not sit on
     * "Loading…" forever, and an unreadable item has to say WHY.
     */
    data class TextBody(val text: String, val isError: Boolean = false) : CardBody
}

/** One search hit as a card in the feed, with its body once it is opened. */
data class ChatCard(val hit: RepotoryHit, val body: CardBody? = null)

/**
 * The question "Ask about this" asks about a card.
 *
 * The card is a pointer, not a destination: its body already opens in place,
 * so what a reader wants next is an answer ABOUT it — in this feed — not a
 * trip to another window.
 *
 * The id and the title are in the question because `repotory_ask` retrieves
 * by text — naming the item is what keeps the answer about THIS one.
 */
fun followUpQuestion(hit: RepotoryHit): String {
    val kind = when (hit.type) {
        "wiki" -> "page"
        "todo" -> "todo"
        else -> "note"
    }
    // The title sits inside quotes, so its own quotes become apostrophes: a
    // nested pair would end the phrase early and read as a typo.
    val title = hit.title.trim().replace('"', '\'')
        .let { if (it.length <= 80) it else it.take(79) + "…" }
        .ifBlank { "(untitled)" }
    return "Tell me about $kind #${hit.id} \"$title\": what it says, and why it matters."
}

/** One question and everything it produced. */
data class ChatTurn(
    /** Session-assigned id; the UI uses it to address this turn. */
    val id: String,
    val mode: ChatMode,
    val query: String,
    val state: TurnState = TurnState.PENDING,
    /** The answer (ask mode). */
    val answer: String = "",
    /**
     * True when the answer must be shown VERBATIM: the source list could not
     * be parsed, and showing the raw text is the honest fallback (ADR-0036:
     * a broken parse must never swallow the sources).
     */
    val verbatim: Boolean = false,
    /** The parsed sources (ask mode). */
    val sources: List<EvidenceSource> = emptyList(),
    /** The hit cards (notes / pages mode). */
    val cards: List<ChatCard> = emptyList(),
    /**
     * One line about what the project lock filtered away — the honest cost of a
     * presentation-layer filter (ADR-0036 decision 2).
     */
    val scopeNote: String = "",
    /** The failure text, when the turn failed. */
    val error: String = "",
    /**
     * True when the reader stopped this turn.
     *
     * A cancelled ask is not a failure: the model was still working when the
     * reader chose to stop it, and labelling that as an error would blame the
     * endpoint for a decision the reader made. It settles as a turn that was
     * stopped, with whatever had streamed in.
     */
    val cancelled: Boolean = false,
)

/**
 * The external AI provider as the panel's settings sheet shows it.
 *
 * The plugin does NOT own these values — it reads and writes the server's
 * `ai_chat_*` configuration (ADR-0044 decision 5). [hasKey] is the honest
 * shape of a secret the server masks: the sheet can say "a key is set"
 * without ever seeing it.
 */
data class AISettings(
    /** The OpenAI-compatible base URL. */
    val baseUrl: String,
    /** The model id to ask. */
    val model: String,
    /** True when a key is stored on the server (its value is masked there). */
    val hasKey: Boolean,
)

/**
 * The outcome of one provider operation (ADR-0044 decision 5).
 *
 * One type for all four calls — load, save, list models, test — because they
 * all answer the same way: a verdict line, and at most some data. The sheet
 * shows [message] where the user is looking, so the panel's announcement bar
 * stays about the CONVERSATION and does not repeat the same sentence twice.
 */
data class ProviderOutcome(
    /** True when the call did what it was asked. */
    val ok: Boolean,
    /** The one line the sheet shows. */
    val message: String,
    /** The settings the server holds (load only). */
    val settings: AISettings? = null,
    /** The models the endpoint advertises (list models only). */
    val models: List<String> = emptyList(),
)

// Shared conversations are a separate section, not a fourth retrieval mode.
// Local Ask/Notes/Pages turns and opened note cards remain untouched.
data class SharedThread(
    val id: String,
    val title: String,
    val path: String,
    val createdAt: String,
    val updatedAt: String,
)

data class SharedMessage(
    val id: String,
    val role: String,
    val content: String,
    val source: String,
    val replyTo: String?,
    val createdAt: String,
)

/** An unsent/failed operation stays local and can be retried with the SAME ids. */
data class SharedPending(
    val threadId: String,
    val userId: String,
    val question: String,
    val path: String,
    val answer: String? = null,
    val error: String = "",
    val busy: Boolean = true,
)

data class SharedChatState(
    val threads: List<SharedThread> = emptyList(),
    val selectedId: String? = null,
    val messages: List<SharedMessage> = emptyList(),
    val pending: List<SharedPending> = emptyList(),
    val syncError: String = "",
    val operationError: String = "",
    val synced: Boolean = false,
) {
    val selected: SharedThread? get() = threads.firstOrNull { it.id == selectedId }
}

/**
 * Pair by replyTo, never by adjacency; orphan replies remain visible.
 *
 * The INPUT order is the server's read order (ReadChatThread: seq ASC) and it
 * is preserved as-is — an earlier version re-sorted by createdAt "for
 * stability", but created_at is written by whichever process wrote the message
 * (three clients, three clocks), so lexical order across machines is not
 * chronological and a clock-skewed panel rendered the conversation with the
 * turns inverted (probed against the ADR-0059 fixture's pairing.order rule).
 * The server's seq is the only order two processes reading the same file agree
 * on; within one message a reply follows its user because the group starts at
 * the user and appends the keyed replies.
 */
internal fun sharedMessageGroups(messages: List<SharedMessage>): List<List<SharedMessage>> {
    val users = messages.filter { it.role == "user" }.map { it.id }.toSet()
    // Multiple replies to one question: the LAST one wins (ADR-0061 / TODO
    // 11.3). This used to group them and render every reply, which meant a
    // third-party writer producing two answers turned one question into two
    // visible turns here and one turn (the last) in VS Code — the two panels
    // read the same history as a different conversation. One question has one
    // answer; a stale duplicate is not additional information, it is a race
    // whose loser the user did not ask to see.
    //
    // Read order is the server's seq ASC, so "last" is the last one written to
    // the thread — the same rule the TS side applies with a Map.
    val replies = mutableMapOf<String, SharedMessage>()
    for (message in messages) {
        val target = message.replyTo
        if (message.role == "assistant" && target != null && target in users) {
            replies[target] = message
        }
    }
    return messages.filterNot { it.role == "assistant" && it.replyTo in users }
        .map { listOf(it) + listOfNotNull(replies[it.id]) }
}

/**
 * How many earlier turns ride along with the next question.
 *
 * Eight is a prompt-budget decision, not a UI one: each turn carries a whole
 * answer the model has to read before it can answer the new question. The
 * service enforces the same ceiling — it clips whatever arrives — so this only
 * decides what leaves the panel, and it matches the VS Code panel's number.
 */
internal const val ASK_HISTORY_TURNS = 8

/**
 * The tail of a local conversation as `repotory_ask` continues from it.
 *
 * Only answered ASK turns: a notes/pages turn is a search result, not something
 * the model said, and an unanswered turn has no second half — sending it would
 * put two user messages in a row, which some providers reject. The TAIL is what
 * a follow-up refers to, so the oldest turns are the ones dropped.
 */
internal fun askHistory(turns: List<ChatTurn>): List<Map<String, String>> =
    turns.filter {
        it.mode == ChatMode.ASK && it.state == TurnState.DONE && it.answer.isNotBlank() &&
            // A labelled refusal is not something the model said: resending it
            // as an assistant answer would teach the next request that a match
            // list was a conclusion (the same reason it never enters a shared
            // thread).
            !isAskFallback(it.answer)
    }
        .takeLast(ASK_HISTORY_TURNS)
        .map { mapOf("question" to it.query, "answer" to it.answer) }

/** The ask answered with its labelled keyword fallback: a refusal, not an answer. */
internal fun isAskFallback(text: String): Boolean =
    text.startsWith(ASK_NO_ENDPOINT_PREFIX) || text.startsWith(ASK_ZERO_HIT_PREFIX)

/**
 * The ways an ASK turn that produced no usable answer can move forward.
 *
 * The panel shows these as tappable options under a failed or refused turn:
 * the first two ROUTE the re-ask to the tool family that fits the question
 * (source-code reading vs code statistics), the third hands control back to
 * the reader so they add the context the model was missing and continue in
 * the next round. They are a static set - every unanswered ASK turn offers
 * the same three - so none of them is stored on the turn; the renderer
 * decides which to show from the turn's state alone.
 */
enum class ClarifyKind { CODE, STATS, SUPPLEMENT }

/**
 * The routing nudge appended to a re-asked question, per [ClarifyKind].
 *
 * It names the tool family that fits the question, so the model - which sees
 * every registered tool in the environment header - has a concrete handle to
 * route on instead of defaulting to knowledge-base search. Empty for
 * SUPPLEMENT: that option hands control to the reader, not a re-ask.
 */
internal fun clarifyInstruction(kind: ClarifyKind): String = when (kind) {
    ClarifyKind.CODE ->
        "Answer by inspecting the ACTUAL source code, not the knowledge base: " +
            "use list_repo_files to find the file, grep_code to locate the symbol, " +
            "read_source_file to read the body. Anchor repo_path to this project's repositories. " +
            "If the source gives no reason, say so rather than guess."
    ClarifyKind.STATS ->
        "Answer from the code-change statistics, not the knowledge base: read the " +
            "Live measurements block when it is present, otherwise call query_daily_stats " +
            "(resolve the project with list_projects first). Report the real numbers."
    ClarifyKind.SUPPLEMENT -> ""
}

/**
 * True when an ASK turn has no usable answer: it failed (ERROR), or it
 * settled as a labelled keyword fallback, an empty reply, or the service's
 * "returned nothing" marker. A pending or cancelled turn is NOT here - it is
 * still working, or was stopped on purpose - and a real answer needs no
 * options.
 */
internal fun isUnanswered(turn: ChatTurn): Boolean = when {
    turn.mode != ChatMode.ASK -> false
    turn.state == TurnState.PENDING -> false
    turn.state == TurnState.ERROR -> true
    turn.cancelled -> false
    turn.answer.isBlank() -> true
    isAskFallback(turn.answer) -> true
    turn.answer == EMPTY_ANSWER -> true
    else -> false
}

/**
 * The tail of a shared thread as ask history.
 *
 * A shared conversation is a conversation on every machine that opens it: the
 * follow-up asked here has to see what the OTHER panel answered, so the turns
 * come from the server's read rather than from this panel's memory. The stored
 * answer is the raw tool text (sources included) — the service strips the
 * source list and the stale refs before the model sees it.
 */
internal fun sharedAskHistory(messages: List<SharedMessage>): List<Map<String, String>> =
    sharedMessageGroups(messages)
        .filter {
            it.size == 2 && it.first().role == "user" && it[1].role == "assistant" &&
                !isAskFallback(it[1].content)
        }
        .takeLast(ASK_HISTORY_TURNS)
        .map { mapOf("question" to it[0].content, "answer" to it[1].content) }

/** What the session tells the UI. */
sealed interface ChatEvent {
    /** A turn was created or changed. */
    data class Turn(val turn: ChatTurn) : ChatEvent

    /**
     * One piece of a streaming answer.
     *
     * The ask tool emits the reply as `notifications/repotory/ask-delta`
     * notifications while the call runs; each is forwarded here so the panel
     * paints the reply as it forms. The final [Turn] still carries the
     * complete, source-annotated answer.
     */
    data class AskDelta(val turnId: String, val delta: String) : ChatEvent

    /** Something the reader should know about, shown in the announcement bar. */
    data class Announce(val level: ChatLevel, val message: String) : ChatEvent

    /** The scope changed (the chip shows it). */
    data class Scope(val scope: ScopeState) : ChatEvent

    /** The mode changed (the mode buttons show it). */
    data class Mode(val mode: ChatMode) : ChatEvent

    /**
     * The projects the workspace could belong to.
     *
     * Sent when the workspace resolves to no project: the chip used to be
     * disabled there, which left the user with nothing to do (ADR-0044
     * decision 6).
     */
    data class Candidates(val projects: List<ProjectOption>) : ChatEvent

    /**
     * The conversation was replaced: opened from history, or started fresh.
     *
     * The panel's per-turn state (collapsed turns, opened cards) belongs to the
     * conversation that is gone, so it is dropped rather than carried over.
     */
    object Reset : ChatEvent

    /**
     * Whether an AI endpoint is configured.
     *
     * The empty state names the one prerequisite the panel has — it can search
     * the notes and pages without an endpoint, but only the endpoint answers —
     * so the panel has to know the answer before the reader asks and fails.
     */
    data class ProviderConfigured(val configured: Boolean) : ChatEvent
}

// --------------------------------------------------------------- ask answers

/**
 * One source line of an `repotory_ask` answer.
 *
 * The tool writes it with Go's %q for the title, so the title may carry
 * backslash escapes ("a \"quoted\" title") and the id space is "page" or
 * "note" (service.EvidenceItem.Type). The shape is:
 *
 *     [P1] page "Some title" (id 42, slug some-slug, project Cinder)
 *     [N3] note "Another title" (id 7, project Cinder)
 *
 * The slug and the project name are optional; the id is not.
 */
private val ASK_SOURCE_LINE =
    Regex("""^\[([A-Za-z]?\d+)\]\s+(\S+)\s+"((?:[^"\\]|\\.)*)"\s*\((.*)\)\s*$""")

/** The parenthesised tail: `id 42[, slug s][, project P]`. */
private val ASK_SOURCE_META = Regex("""^id (\d+)(?:, slug ([^,]*))?(?:, project (.*))?$""")

/**
 * The trailing note the tool appends when the context budget dropped
 * matches. It is an annotation, not a source — and it must not be mistaken
 * for a malformed one.
 */
private val ASK_OMITTED_LINE = Regex("""^\(\d+ further match\(es\) omitted[^)]*\)$""")

/** The marker the tool puts between the reply and the source list. */
private const val ASK_SOURCES_MARKER = "\n\nSources:\n"

/**
 * Parse the `repotory_ask` answer into the reply and its sources.
 *
 * The tool answers in TEXT (ADR-0033): a reply, then a source list. The
 * marker is searched from the END, because a reply may legitimately contain
 * the word "Sources:" — the real list is always the last one.
 *
 * A source line that does not match the contract means the contract changed
 * (or the model wrote into the list). The whole text is then returned
 * UNPARSED, so the caller shows it verbatim: half a source list is worse
 * than no parsing, because the reader cannot tell what was dropped.
 */
fun parseAskAnswer(text: String): AskAnswer {
    val raw = text ?: ""
    val at = raw.lastIndexOf(ASK_SOURCES_MARKER)
    if (at < 0) {
        // No source list at all: a keyword fallback, or a reply with no evidence.
        // That is a complete answer, not a parse failure.
        return AskAnswer(raw.trim(), raw, emptyList(), true)
    }
    val answer = raw.substring(0, at).trim()
    val sources = mutableListOf<EvidenceSource>()
    for (line in raw.substring(at + ASK_SOURCES_MARKER.length).split("\n")) {
        val trimmed = line.trim()
        if (trimmed.isEmpty()) continue
        if (ASK_OMITTED_LINE.matches(trimmed)) continue
        val match = ASK_SOURCE_LINE.matchEntire(trimmed)
        if (match == null) return AskAnswer("", raw, emptyList(), false)
        val meta = ASK_SOURCE_META.matchEntire(match.groupValues[4].trim())
        if (meta == null) return AskAnswer("", raw, emptyList(), false)
        sources.add(
            EvidenceSource(
                ref = match.groupValues[1],
                type = match.groupValues[2],
                title = unquoteGo(match.groupValues[3]),
                id = meta.groupValues[1].toLongOrNull() ?: 0L,
                slug = meta.groupValues[2].takeIf { it.isNotEmpty() },
                project = meta.groupValues[3].takeIf { it.isNotEmpty() },
            ),
        )
    }
    return AskAnswer(answer, raw, sources, true)
}

/**
 * Undo Go's %q quoting of a source title.
 *
 * The service writes titles with %q, so a title with a quote, a backslash or
 * a newline arrives escaped. Anything this does not recognise is kept
 * verbatim (backslash included) rather than dropped.
 */
fun unquoteGo(text: String): String {
    if (!text.contains("\\")) return text
    val out = StringBuilder()
    var i = 0
    while (i < text.length) {
        val ch = text[i]
        if (ch != '\\') {
            out.append(ch)
            i++
            continue
        }
        val next = if (i + 1 < text.length) text.substring(i + 1, i + 2) else null
        i++
        when (next) {
            "n" -> { out.append('\n'); i++ }
            "t" -> { out.append('\t'); i++ }
            "r" -> { out.append('\r'); i++ }
            "a" -> { out.append('\u0007'); i++ }
            "b" -> { out.append('\b'); i++ }
            "f" -> { out.append('\u000C'); i++ }
            "v" -> { out.append('\u000B'); i++ }
            "\\" -> { out.append('\\'); i++ }
            "\"" -> { out.append('"'); i++ }
            "x" -> {
                val hex = if (i + 3 <= text.length) text.substring(i + 1, i + 3) else ""
                if (hex.length == 2 && hex.all { it in "0123456789abcdefABCDEF" }) {
                    out.append(hex.toInt(16).toChar())
                    i += 3
                } else {
                    out.append("\\x")
                    i++
                }
            }
            "u" -> {
                val hex = if (i + 5 <= text.length) text.substring(i + 1, i + 5) else ""
                if (hex.length == 4 && hex.all { it in "0123456789abcdefABCDEF" }) {
                    out.append(hex.toInt(16).toChar())
                    i += 5
                } else {
                    out.append("\\u")
                    i++
                }
            }
            null -> out.append('\\')
            else -> { out.append('\\'); out.append(next); i++ }
        }
    }
    return out.toString()
}
