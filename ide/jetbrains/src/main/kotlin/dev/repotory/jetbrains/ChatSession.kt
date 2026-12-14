// Cinder for JetBrains — the conversation model behind the chat console.
//
// ADR-0036: the panel is a CONVERSATION. A question goes in, a turn comes
// out, and the turns stay in the feed. This file owns that model — the data,
// the tool calls and the scope. The Swing side owns the FOLD STATE (which
// turns are collapsed), so a collapsed turn survives the next turn arriving.
//
// The thin-client discipline is unchanged and load-bearing here: the plugin
// decides WHICH tool to call and WHAT to show, never how to retrieve or rank.
// Every answer comes from the shared Go service layer:
//
//   ask   -> repotory_ask          (answer + sources, ADR-0033)
//   notes -> repotory_notes_search (hits; NO project filter — see below)
//   pages -> repotory_wiki_search  (approved pages, ADR-0032)
//
// The project lock (ADR-0036 decision 2) is a DEFAULT, not a restriction:
//
//   ask   -> the project id goes to the tool: the server really filters.
//   pages -> the project id goes to the tool: the server really filters.
//   notes -> the tool has NO project parameter, so the lock is a PRESENTATION
//           filter over the returned hits. The cost is real (a project can
//           come back with fewer than N hits) and the panel says so instead
//           of pretending the count is everything.
//
// The file is free of IntelliJ APIs on purpose: the transport is a port, so
// the whole model is testable without an IDE, a service or an MCP process.
package dev.repotory.jetbrains

/**
 * Everything the session needs from the outside world.
 *
 * A port, not a dependency on the IDE: the session is testable without an
 * editor, and the MCP/HTTP split stays in one place (the plugin side).
 */
interface ChatTransport {
    /** Call an MCP tool and return its text content. */
    fun callTool(name: String, args: Map<String, Any?>): String

    /**
     * Call a tool and receive its answer incrementally.
     *
     * Optional because only `repotory_ask` streams: a transport without it
     * still works, and `runAsk` falls back to the one-shot form. When present
     * it returns the request id, which [cancelRequest] addresses.
     */
    fun callToolTracked(
        name: String,
        args: Map<String, Any?>,
        onDelta: (String) -> Unit,
        onStart: (Long) -> Unit,
    ): Pair<Long, String>

    /** Cancel an in-flight request by its JSON-RPC id. */
    fun cancelRequest(id: Long)

    /** Call a headless-service RPC method (the bridge MCP does not carry). */
    fun rpc(method: String, args: List<Any?>): Map<String, Any?>?

    /** The headless service's base URL. */
    fun serverUrl(): String

    /** The folder the session is standing in, if any. */
    fun workspacePath(): String?
}

/**
 * The conversation model behind the IDE chat console.
 *
 * Every method that talks to the outside world BLOCKS, so the caller must run
 * it off the EDT. The [post] callback carries the outcome back to the UI.
 */
internal class ChatSession(
    private val transport: ChatTransport,
    /**
     * Where finished conversations are kept between IDE sessions.
     *
     * Null in tests and in any caller that only wants the in-memory feed —
     * history is an addition, never a precondition for asking.
     */
    private val history: ChatHistoryStore? = null,
    private val post: (ChatEvent) -> Unit,
) {
    private val turns = mutableListOf<ChatTurn>()
    private var counter = 0
    private var mode: ChatMode = ChatMode.ASK
    private var scope: ScopeState = ScopeState()

    /** The conversation the feed is showing; its id is what history saves. */
    private var conversationId: String = newConversationId()

    /**
     * The projects the workspace could belong to (ADR-0044 decision 6).
     *
     * The last resolution filled it; the chip's picker reads it.
     */
    private var candidates: List<ProjectOption> = emptyList()

    /**
     * Ask requests still in flight, by turn id.
     *
     * The id is the JSON-RPC request id the transport handed back, so "stop this
     * question" addresses the exact call the reader started — never a later one
     * that happens to be running. Cleared when the call settles.
     *
     * Concurrent on purpose: the write happens on the thread that runs the ask,
     * while the reader's Stop arrives on another (the panel runs both off the
     * EDT). A plain LinkedHashMap would be read and written from two threads
     * with no happens-before edge between them, and a lost Stop is invisible —
     * the panel just keeps spinning.
     */
    private val inFlight = java.util.concurrent.ConcurrentHashMap<String, Long>()

    /**
     * Turns the reader has stopped.
     *
     * A cancelled call settles as "stopped", not as an error: the model was
     * still working when the reader chose to stop it, and blaming the endpoint
     * for that would be wrong. Cleared when the turn settles. Concurrent for the
     * same reason as [inFlight].
     */
    private val cancelled = java.util.concurrent.ConcurrentHashMap.newKeySet<String>()

    // ------------------------------------------------------------- the state

    /** Every turn so far, oldest first. The feed renders all of them. */
    fun turns(): List<ChatTurn> = turns.toList()

    /** The id of the conversation on screen — the history list marks this row. */
    fun currentConversationId(): String = conversationId

    /**
     * Start a fresh conversation.
     *
     * The one on screen is saved first: "new" means "the next one", never
     * "throw away the last one".
     */
    fun newConversation() {
        persist()
        turns.clear()
        counter = 0
        conversationId = newConversationId()
        post(ChatEvent.Reset)
    }

    /**
     * Show a saved conversation.
     *
     * The current one is saved first (see [newConversation]). A turn that was
     * still pending when it was stored is shown as failed rather than as
     * "Working…" forever: the question did get asked, the answer never came.
     */
    fun openConversation(conversation: SavedConversation) {
        persist()
        turns.clear()
        turns.addAll(conversation.turns.map { restored(it) })
        counter = turns.mapNotNull { it.id.removePrefix("turn-").toIntOrNull() }.maxOrNull() ?: 0
        conversationId = conversation.id
        post(ChatEvent.Reset)
        turns.forEach { post(ChatEvent.Turn(it)) }
    }

    /** The current scope, for the chip and the status line. */
    fun currentScope(): ScopeState = scope

    /** The current mode, for the mode buttons and the input placeholder. */
    fun currentMode(): ChatMode = mode

    /**
     * How many earlier turns the next question continues.
     *
     * The composer says so (a follow-up asked into an empty panel is answered
     * with nothing to attach "it" to), and the count is the same rule the
     * request uses — one definition, so the wording and the payload cannot
     * disagree.
     */
    fun contextTurns(): Int = askHistory(turns).size

    /** Switch the mode the composer sends to. */
    fun setMode(next: ChatMode) {
        mode = next
        post(ChatEvent.Mode(next))
    }

    /** The panel came on screen: hand it the state it needs to render. */
    fun init() {
        post(ChatEvent.Mode(mode))
        post(ChatEvent.Scope(scope))
        turns.forEach { post(ChatEvent.Turn(it)) }
        refreshScope()
        // The empty state names the one prerequisite the panel has — it can
        // search the notes and pages without an endpoint, but only the
        // endpoint ANSWERS — so it needs the answer before the reader asks
        // and fails. The read is quiet: loadProvider() reports failures to
        // whoever calls it, and the panel only needs the boolean.
        val outcome = loadProvider()
        post(ChatEvent.ProviderConfigured(outcome.settings?.let { it.baseUrl.isNotBlank() || it.model.isNotBlank() } == true))
    }

    // ------------------------------------------------------------- the scope

    /**
     * Resolve the workspace into a project and lock the panel to it.
     *
     * The matching rules live server-side on purpose: the MCP tools resolve
     * the same path, and a second implementation would let the panel and an
     * agent's repotory_context disagree about which knowledge a session gets.
     *
     * The resolution itself is the read-only `repotory_workspace_resolve`
     * tool (ADR-0062) — the MCP twin of the ResolveWorkspacePath binding,
     * which calls the same server-side matcher. The project lock therefore
     * needs the MCP channel, not a running local service: with no MCP
     * channel there is no project id to lock to, and the panel says so and
     * searches across projects rather than pretending it is scoped.
     */
    fun refreshScope() {
        val dir = transport.workspacePath()
        if (dir.isNullOrBlank()) {
            setScope(ScopeState())
            return
        }
        try {
            val raw = transport.callTool(TOOL_WORKSPACE_RESOLVE, mapOf("path" to dir))
            val res = McpPayloads.parseWorkspaceResolution(TOOL_WORKSPACE_RESOLVE, raw)
            if (res.hasProject) {
                val repository = res.repositoryPath.split('/', '\\').lastOrNull() ?: ""
                candidates = emptyList()
                setScope(ScopeState(res.projectId, res.projectName, repository, locked = true))
                return
            }
            setScope(ScopeState())
            announce(
                ChatLevel.WARN,
                "This folder is not in the knowledge base yet — pick a project, or search across all of them.",
            )
            // The candidates ARE the next step (ADR-0044 decision 6): the chip
            // used to be disabled here, which left the reader with nothing to do.
            // They are stored AND posted: the chip's picker reads the stored
            // list, the panel repaints on the event.
            candidates = res.candidates
            post(ChatEvent.Candidates(candidates))
        } catch (e: Exception) {
            setScope(ScopeState())
            announce(
                ChatLevel.WARN,
                "The Cinder MCP channel is not reachable — the project lock needs it, so the panel searches across all projects.",
            )
        }
    }

    /**
     * Unlock (or re-lock) the project.
     *
     * The lock is a default, not a restriction: opening the chip puts the panel
     * back to cross-project, and the chip says which of the two it is.
     */
    fun toggleScope() {
        if (scope.projectId <= 0) {
            announce(
                ChatLevel.WARN,
                "This workspace does not resolve to a Cinder project yet — " +
                    "pick one from the project chip to lock the panel to it.",
            )
            return
        }
        val locked = !scope.locked
        setScope(scope.copy(locked = locked))
        announce(
            ChatLevel.INFO,
            if (locked) {
                "Locked to ${scope.projectName}."
            } else {
                "Searching across all projects — ${scope.projectName} is not filtered in."
            },
        )
    }

    // ------------------------------------------------- project recognition

    /**
     * The projects the workspace could belong to, as the last resolution saw
     * them. The chip's picker reads this.
     */
    fun candidates(): List<ProjectOption> = candidates

    /**
     * File the workspace folder under a project (ADR-0044 decision 6).
     *
     * The binding is a write, so it lives on the HTTP bridge and has no MCP
     * twin — which project a workspace belongs to is a human decision.
     */
    fun bindProject(projectId: Long) {
        val dir = transport.workspacePath()
        if (dir.isNullOrBlank()) {
            announce(ChatLevel.ERROR, "Open a folder first — there is no workspace to file.")
            return
        }
        try {
            transport.rpc("BindWorkspaceToProject", listOf(dir, projectId))
            refreshScope()
            announce(ChatLevel.INFO, "This folder now belongs to that project.")
        } catch (e: Exception) {
            announce(
                ChatLevel.ERROR,
                "Could not file this folder: " + (e.message?.takeIf { it.isNotBlank() } ?: e.javaClass.simpleName),
            )
        }
    }

    // ------------------------------------------------ the external AI provider

    /**
     * The provider settings the SERVER holds (ADR-0044 decision 5).
     *
     * The plugin reads the server's configuration instead of keeping its own
     * copy: two copies would drift, and the key belongs to the server anyway
     * (the desktop stores it in the `config` table too).
     *
     * Over MCP since ADR-0063: the config read/write pair is catalogue-covered,
     * so this works without a running local service — an IDE-only user
     * previously had no entry point to configure an endpoint at all.
     */
    fun loadProvider(): ProviderOutcome {
        return try {
            val config = McpPayloads.parseConfig(
                TOOL_CONFIG_GET,
                transport.callTool(TOOL_CONFIG_GET, emptyMap()),
            )
            val settings = AISettings(
                baseUrl = config["ai_chat_base_url"].orEmpty(),
                model = config["ai_chat_model"].orEmpty(),
                // The server masks a stored secret; the sheet only needs to
                // know that one is there.
                hasKey = !config["ai_chat_api_key"].isNullOrBlank(),
            )
            ProviderOutcome(
                ok = true,
                message = if (settings.hasKey) {
                    "Loaded from the local service — a key is stored, leave the field empty to keep it."
                } else {
                    "Loaded from the local service — no key stored yet."
                },
                settings = settings,
            )
        } catch (e: Exception) {
            ProviderOutcome(
                ok = false,
                message = "Could not read the provider settings: " + reason(e),
            )
        }
    }

    /**
     * Write the provider settings back to the server.
     *
     * An empty key means "leave the stored key alone" — the sheet never sees
     * the key itself (the server masks it), so writing an empty value would
     * silently delete it.
     */
    fun saveProvider(baseUrl: String, model: String, apiKey: String): ProviderOutcome {
        return try {
            updateConfig("ai_chat_base_url", baseUrl.trim())
            updateConfig("ai_chat_model", model.trim())
            if (apiKey.isNotBlank()) {
                updateConfig("ai_chat_api_key", apiKey.trim())
            }
            ProviderOutcome(
                ok = true,
                message = if (apiKey.isNotBlank()) {
                    "Provider saved — Cinder will use it for the next question."
                } else {
                    "Provider saved — the stored key was left untouched."
                },
            )
        } catch (e: Exception) {
            ProviderOutcome(
                ok = false,
                message = "Could not save the provider: " + reason(e),
            )
        }
    }

    /** Ask the endpoint which models it offers. */
    fun listProviderModels(baseUrl: String, apiKey: String): ProviderOutcome {
        return try {
            val result = transport.rpc("ListAIModels", listOf(baseUrl.trim(), apiKey.trim()))
            val models = (result?.get("models") as? List<*>)
                ?.mapNotNull { it as? String }
                .orEmpty()
            ProviderOutcome(
                ok = models.isNotEmpty(),
                message = if (models.isEmpty()) {
                    "The endpoint answered but advertised no models — type the model id by hand."
                } else {
                    "${models.size} model(s) offered by the endpoint."
                },
                models = models,
            )
        } catch (e: Exception) {
            ProviderOutcome(ok = false, message = "Could not list the models: " + reason(e))
        }
    }

    /** Send one minimal completion to prove the endpoint and the model work. */
    fun testProvider(baseUrl: String, model: String, apiKey: String): ProviderOutcome {
        return try {
            val result = transport.rpc("TestAIChat", listOf(baseUrl.trim(), model.trim(), apiKey.trim()))
            val reply = (result?.get("reply") as? String)?.trim().orEmpty()
            ProviderOutcome(
                ok = true,
                message = if (reply.isNotEmpty()) {
                    "The endpoint replied: " + reply.take(120)
                } else {
                    "The endpoint accepted the request."
                },
            )
        } catch (e: Exception) {
            ProviderOutcome(ok = false, message = "The endpoint did not answer: " + reason(e))
        }
    }

    private fun updateConfig(key: String, value: String) {
        // The MCP client returns a tool's text verbatim, including the
        // "error: …" text of a failed call (IsError results do not throw
        // here) — check the discriminator before treating the call as done.
        val text = transport.callTool(TOOL_CONFIG_UPDATE, mapOf("key" to key, "value" to value))
        if (text.trimStart().startsWith("error: ")) {
            throw McpException(text.trimStart().removePrefix("error: ").trim())
        }
    }

    /** The failure text of an exception, never blank. */
    private fun reason(e: Exception): String =
        e.message?.takeIf { it.isNotBlank() } ?: e.javaClass.simpleName

    // -------------------------------------------------------------- the turns

    /**
     * Ask one question and append the turn to the feed.
     *
     * The turn is appended, never replaces: the panel is a history, not a
     * result slot (ADR-0036 decision 1).
     */
    fun run(query: String, mode: ChatMode = this.mode) {
        val text = query.trim()
        if (text.isEmpty()) return
        val turn = ChatTurn(id = "turn-${++counter}", mode = mode, query = text, state = TurnState.PENDING)
        turns.add(turn)
        post(ChatEvent.Turn(turn))
        try {
            when (mode) {
                ChatMode.ASK -> runAsk(turn)
                ChatMode.NOTES -> runNotes(turn)
                ChatMode.PAGES -> runPages(turn)
            }
        } catch (e: Exception) {
            if (cancelled.remove(turn.id)) {
                // The reader stopped it: settle as stopped, keeping whatever had
                // streamed in. Not an error — the model was still working when
                // the reader chose to stop it, and blaming the endpoint would
                // be the wrong lesson.
                val partial = turns.find { it.id == turn.id }?.answer.orEmpty()
                update(turn.id) {
                    it.copy(
                        state = TurnState.DONE,
                        cancelled = true,
                        answer = if (partial.isNotEmpty()) partial else "Stopped before an answer arrived.",
                    )
                }
            } else {
                // The failure belongs to THIS turn: the error box renders under
                // the question, where the reader is already looking. The
                // announcement bar stays about panel-level state, so the same
                // sentence is never shown twice (the rule ProviderOutcome already
                // follows).
                val message = aiFailureHint(e.message?.takeIf { it.isNotBlank() } ?: e.javaClass.simpleName)
                update(turn.id) { it.copy(state = TurnState.ERROR, error = message) }
            }
        }
        // A stop that arrived after the answer did is still a stop the reader
        // asked for, but the turn settled normally — drop the flag so it cannot
        // outlive the request it described.
        cancelled.remove(turn.id)
        persist()
    }

    // ------------------------------------------------ in-flight ask control

    /**
     * Stop a turn that is still being answered.
     *
     * The transport cancels the JSON-RPC request; the turn settles as
     * "cancelled" with whatever had streamed in. Stopping is a reader decision,
     * not a failure, so the panel never blames the endpoint for it.
     */
    fun cancelTurn(turnId: String) {
        val id = inFlight[turnId] ?: return
        cancelled.add(turnId)
        transport.cancelRequest(id)
        // The request settles with an error when the server honours the
        // cancellation; run()'s catch sees the cancelled flag and settles the
        // turn as stopped instead of failed.
    }

    /**
     * Ask the same question again, as a new turn.
     *
     * Used by both "Retry" (a failed turn) and "Re-ask" (a turn that answered):
     * the feed is a history, so the previous attempt stays and the new question
     * joins it as its own turn — the reader keeps the thread and the new answer
     * is read in the same sequence.
     */
    fun reaskTurn(turnId: String) {
        val previous = turns.firstOrNull { it.id == turnId } ?: return
        run(previous.query, previous.mode)
    }

    /**
     * Re-ask [turnId]'s question routed to the tool family [kind] fits.
     *
     * The routing instruction is appended in-band in parentheses: the model sees
     * every registered tool in its environment header, and a concrete handle
     * ("use grep_code / read_source_file" or "read the Live measurements / call
     * query_daily_stats") is what makes it route to the family that fits instead
     * of defaulting to knowledge-base search. This is the next round: the
     * previous unanswered attempt stays in the feed, and the routed re-ask joins
     * it as its own turn. SUPPLEMENT is the reader's move — it hands the composer
     * back to the human — so it is not a re-ask and is rejected here.
     */
    fun reaskRouted(turnId: String, kind: ClarifyKind) {
        val previous = turns.firstOrNull { it.id == turnId } ?: return
        val instruction = clarifyInstruction(kind)
        if (instruction.isBlank()) return
        run(previous.query + "\n\n(" + instruction + ")", previous.mode)
    }

    /**
     * Ask mode: `repotory_ask` answers with a reply and a source list (ADR-0033).
     *
     * Two failure shapes have to be told apart. The tool reports a configured
     * endpoint that failed as a TEXT error, not as a protocol error — it comes
     * back as a normal result whose body starts with "error: ". Treating that as
     * an answer would put a failure in the feed in the shape of knowledge.
     */
    private fun runAsk(turn: ChatTurn) {
        val args = mutableMapOf<String, Any?>("query" to turn.query)
        if (scope.locked && scope.projectId > 0) args["project_id"] = scope.projectId
        // The earlier exchanges of THIS conversation, so a follow-up ("and that
        // one?") has something to point at: retrieval only finds what the words
        // match, and the words of a follow-up match nothing.
        val history = askHistory(turns)
        if (history.isNotEmpty()) args["history"] = history

        // Stream the answer as it forms. The ask tool emits the reply as deltas
        // while the model is still answering; painting them as they arrive
        // replaces a spinner that sits there for the whole (often multi-second)
        // call. The accumulated text lives in the model, so a cancellation that
        // arrives mid-stream still has the partial answer to settle with; the
        // final response is the authoritative answer (sources included).
        val text = transport.callToolTracked(
            ChatMode.ASK.tool,
            args,
            { delta ->
                val index = turns.indexOfFirst { it.id == turn.id }
                if (index >= 0) turns[index] = turns[index].copy(answer = turns[index].answer + delta)
                post(ChatEvent.AskDelta(turn.id, delta))
            },
            { id -> inFlight[turn.id] = id },
        ).second
        settleAsk(turn, text)
    }

    /**
     * Turn a completed `repotory_ask` response into the turn's final state.
     *
     * Two failure shapes have to be told apart. The tool reports a configured
     * endpoint that failed as a TEXT error, not as a protocol error — it comes
     * back as a normal result whose body starts with "error: ". Treating that as
     * an answer would put a failure in the feed in the shape of knowledge.
     */
    private fun settleAsk(turn: ChatTurn, text: String) {
        checkAskResponse(text)
        if (text.startsWith(ASK_NO_ENDPOINT_PREFIX)) {
            announce(
                ChatLevel.WARN,
                "No AI endpoint is configured — Cinder answered with keyword matches, not an answer.",
            )
        }

        val parsed = parseAskAnswer(text)
        // A source list that does not parse is shown VERBATIM: the raw text still
        // carries the sources, and a half-parsed list would hide which ones.
        val answer = when {
            !parsed.parsed -> parsed.raw
            // An empty answer is a fact, not a blank panel: say so rather than
            // showing nothing under the question.
            parsed.answer.isBlank() -> EMPTY_ANSWER
            else -> parsed.answer
        }
        update(turn.id) {
            it.copy(
                state = TurnState.DONE,
                answer = answer,
                verbatim = !parsed.parsed,
                sources = if (parsed.parsed) parsed.sources else emptyList(),
            )
        }
    }

    /**
     * Notes mode: `repotory_notes_search`.
     *
     * The tool has NO project parameter — `path` only re-ranks. So the project
     * lock is applied HERE, over the returned hits. The panel says how many of
     * them belong to the locked project, because "3 hits" would otherwise read
     * as "3 hits in this project" and be wrong.
     */
    private fun runNotes(turn: ChatTurn) {
        val args = mutableMapOf<String, Any?>("query" to turn.query)
        transport.workspacePath()?.takeIf { it.isNotBlank() }?.let { args["path"] = it }
        val text = transport.callTool(ChatMode.NOTES.tool, args)
        val cards = McpPayloads.parseHits(ChatMode.NOTES.tool, text).map { ChatCard(it) }
        var scopeNote = ""
        val kept = if (scope.locked && scope.projectId > 0) {
            val filtered = cards.filter { it.hit.projectId == scope.projectId }
            if (filtered.size != cards.size) {
                scopeNote = "Locked to ${scope.projectName}: ${filtered.size} of ${cards.size} matches shown. " +
                    "The notes tool has no project filter, so the panel filtered the list."
            }
            filtered
        } else {
            cards
        }
        update(turn.id) { it.copy(state = TurnState.DONE, cards = kept, scopeNote = scopeNote) }
    }

    /**
     * Pages mode: `repotory_wiki_search`.
     *
     * Here the project scope IS a server-side filter: a project scope means
     * "that project's pages PLUS the global ones" (ADR-0031), which is why the
     * scope note mentions the global pages.
     */
    private fun runPages(turn: ChatTurn) {
        val args = mutableMapOf<String, Any?>("query" to turn.query)
        val locked = scope.locked && scope.projectId > 0
        if (locked) args["project_id"] = scope.projectId
        val text = transport.callTool(ChatMode.PAGES.tool, args)
        val cards = McpPayloads.parseWikiHits(ChatMode.PAGES.tool, text).map { ChatCard(it) }
        val scopeNote = if (locked) {
            "Scoped to ${scope.projectName} — that project's pages and the global ones."
        } else {
            ""
        }
        update(turn.id) { it.copy(state = TurnState.DONE, cards = cards, scopeNote = scopeNote) }
    }

    // -------------------------------------------------------------- the cards

    /**
     * Add one card to a turn.
     *
     * A note created from a card joins the SAME turn as a card of its own, so
     * the reader sees what was just written next to what it was written from.
     */
    fun addCard(turnId: String, hit: RepotoryHit) {
        update(turnId) { it.copy(cards = it.cards + ChatCard(hit)) }
    }

    /**
     * Read the full body of a card, in place, inside its turn.
     *
     * [force] re-reads a body that is already there — the editor needs it
     * after a save, so the card shows what was actually written.
     *
     * The card is addressed by its id AND its type: notes and todos have
     * INDEPENDENT id sequences, so the same number can name two different
     * cards in one turn, and "the card with id 42" is not a card.
     */
    fun expandCard(turnId: String, cardType: String, cardId: Long, force: Boolean = false) {
        val turn = turns.firstOrNull { it.id == turnId } ?: return
        val index = turn.cards.indexOfFirst { it.hit.type == cardType && it.hit.id == cardId }
        if (index < 0) return
        val card = turn.cards[index]
        if (card.body != null && !force) return
        val body = try {
            readCardBody(card.hit)
        } catch (e: Exception) {
            // The card must not sit on "Loading…" forever: it carries the failure
            // instead, so the reader sees WHY the body is missing — in the card
            // the reader just opened, not again in the bar above.
            CardBody.TextBody(e.message?.takeIf { it.isNotBlank() } ?: "This item could not be read.", isError = true)
        }
        update(turnId) { t ->
            val cards = t.cards.toMutableList()
            cards[index] = card.copy(body = body)
            t.copy(cards = cards)
        }
    }

    /**
     * The full body of one hit.
     *
     * Notes have a row to read (repotory_notes_read → the whole note); todos
     * do not — the matched excerpt is the most the search contract returns, so
     * the card says "excerpt" rather than pretending it is the full item. An
     * approved knowledge page is read with the page tool (ADR-0032): the two id
     * spaces are separate, so the wrong tool would answer about the wrong thing.
     */
    private fun readCardBody(hit: RepotoryHit): CardBody = when (hit.type) {
        "wiki" -> try {
            val text = transport.callTool(TOOL_WIKI_READ, mapOf("id" to hit.id))
            CardBody.PageBody(McpPayloads.parseWikiPage(TOOL_WIKI_READ, text))
        } catch (e: Exception) {
            CardBody.TextBody(hit.snippet)
        }
        "note" -> try {
            val text = transport.callTool(TOOL_NOTES_READ, mapOf("id" to hit.id))
            CardBody.NoteBody(McpPayloads.parseNote(TOOL_NOTES_READ, text))
        } catch (e: Exception) {
            CardBody.TextBody(hit.snippet)
        }
        else -> CardBody.TextBody(hit.snippet)
    }

    // ------------------------------------------------------------- the plumbing

    private fun setScope(next: ScopeState) {
        scope = next
        post(ChatEvent.Scope(next))
    }

    private fun update(turnId: String, transform: (ChatTurn) -> ChatTurn) {
        val index = turns.indexOfFirst { it.id == turnId }
        if (index < 0) return
        val updated = transform(turns[index])
        turns[index] = updated
        post(ChatEvent.Turn(updated))
    }

    private fun announce(level: ChatLevel, message: String) {
        post(ChatEvent.Announce(level, message))
    }

    /**
     * A stored turn, made safe to show.
     *
     * A turn saved while it was waiting has no answer to come back to; showing
     * "Working…" for a request from yesterday would claim work that is not
     * happening.
     */
    private fun restored(turn: ChatTurn): ChatTurn =
        if (turn.state == TurnState.PENDING) {
            turn.copy(state = TurnState.ERROR, error = turn.error.ifBlank { SAVED_PENDING })
        } else {
            turn
        }

    /**
     * Write the conversation to the history store.
     *
     * Card bodies are dropped: they are fetched again when a card is opened,
     * and a note body frozen at save time would go stale without saying so.
     * A turn still in flight is not stored — it has no answer to come back to.
     */
    private fun persist() {
        val store = history ?: return
        val finished = turns.filterNot { it.state == TurnState.PENDING }
        if (finished.isEmpty()) return
        val saved = SavedConversation(
            id = conversationId,
            title = conversationTitle(finished.first().query),
            updatedAt = System.currentTimeMillis(),
            turns = finished.map { turn -> turn.copy(cards = turn.cards.map { it.copy(body = null) }) },
        )
        runCatching { store.upsert(saved) }
    }
}

/** Text-level tool errors must never become successful local or shared answers. */
internal fun checkAskResponse(text: String) {
    val trimmed = text.trimStart()
    if (trimmed.startsWith("error:", ignoreCase = true)) {
        throw IllegalStateException(trimmed.substringAfter(':').trim().ifEmpty { "The AI endpoint failed." })
    }
    if (trimmed == "query is required" || trimmed.startsWith("query too long:")) {
        throw IllegalStateException(trimmed)
    }
}

/** The prefix the ask tool uses when no AI endpoint is configured at all. */
internal const val ASK_NO_ENDPOINT_PREFIX = "No AI endpoint is configured"

/** What an interrupted answer says when its conversation is opened later. */
internal const val SAVED_PENDING = "This answer never arrived — the request was still running when the conversation was saved."

/** What the panel says when the service answered with nothing at all. */
internal const val EMPTY_ANSWER = "The service returned an empty answer."

/** The zero-hit branch of the ask keyword fallback: no "No AI endpoint" prefix. */
internal const val ASK_ZERO_HIT_PREFIX = "No results found for: "

/** The ask answered with the labelled keyword fallback: a refusal, not an answer. */
internal class SharedAskFallback(val text: String) : IllegalStateException(text)

/** The workspace-resolution tool (ADR-0062): the MCP twin of the binding. */
private const val TOOL_WORKSPACE_RESOLVE = "repotory_workspace_resolve"

/** The config read/write pair (ADR-0063): the provider settings live here. */
private const val TOOL_CONFIG_GET = "repotory_config_get"
private const val TOOL_CONFIG_UPDATE = "repotory_config_update"

private const val TOOL_NOTES_READ = "repotory_notes_read"
private const val TOOL_WIKI_READ = "repotory_wiki_read"
