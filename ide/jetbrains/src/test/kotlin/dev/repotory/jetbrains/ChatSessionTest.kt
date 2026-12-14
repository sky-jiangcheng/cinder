package dev.repotory.jetbrains

import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertFalse
import kotlin.test.assertNotNull
import kotlin.test.assertNull
import kotlin.test.assertTrue

/**
 * The conversation model (ADR-0036).
 *
 * The model owns three decisions that the UI cannot make for itself:
 *   - which tool a mode talks to;
 *   - what the project lock does in that mode (a server-side filter, or a
 *     presentation filter the panel has to admit to);
 *   - what a failure looks like (a failed turn, not an empty answer).
 *
 * The transport is faked here: no MCP process, no service, no editor.
 */
class ChatSessionTest {

    /** A transport that answers with canned tool texts and records the calls. */
    private class FakeTransport(
        private val tools: Map<String, String>,
        private val project: Pair<Long, String>? = null,
        private val rpcFails: Boolean = false,
        private val toolFails: Boolean = false,
        private val candidates: List<Pair<Long, String>> = emptyList(),
        private val config: Map<String, String> = emptyMap(),
        private val rpcResults: Map<String, Any?> = emptyMap(),
    ) : ChatTransport {
        val calls = mutableListOf<Pair<String, Map<String, Any?>>>()

        /** Every RPC call, in order: the method and its arguments. */
        val rpcCalls = mutableListOf<Pair<String, List<Any?>>>()

        /** Every request the session asked to cancel, in order. */
        val cancelledIds = mutableListOf<Long>()

        override fun callTool(name: String, args: Map<String, Any?>): String {
            calls.add(name to args)
            return answer(name, args)
        }

        override fun callToolTracked(
            name: String,
            args: Map<String, Any?>,
            onDelta: (String) -> Unit,
            onStart: (Long) -> Unit,
        ): Pair<Long, String> {
            calls.add(name to args)
            val text = answer(name, args)
            // Emit the answer as two deltas, so the streaming path is exercised
            // by every ask rather than only by a dedicated test.
            onStart(1L)
            val half = text.length / 2
            onDelta(text.substring(0, half))
            onDelta(text.substring(half))
            return 1L to text
        }

        override fun cancelRequest(id: Long) {
            cancelledIds.add(id)
        }

        /** The canned text for one tool, or the synthesised one. */
        private fun answer(name: String, args: Map<String, Any?>): String {
            if (toolFails) throw IllegalStateException("repotory-mcp is not running")
            tools[name]?.let { return it }
            // The config read/write pair (ADR-0063) is synthesised from the
            // same fixture the RPC bridge used to answer with.
            if (name == "repotory_config_get") {
                val entries = config.entries.joinToString(",") { (k, v) -> "\"$k\":\"$v\"" }
                return """{"config":{$entries},"scan_roots":[]}"""
            }
            if (name == "repotory_config_update") {
                val key = args["key"] as? String ?: ""
                val value = args["value"] as? String ?: ""
                return """{"key":"$key","value":"$value"}"""
            }
            // The workspace resolution (ADR-0062) is synthesised from the same
            // fixtures the RPC bridge used to answer with, so a test that
            // locks the panel needs no canned tool text.
            if (name == "repotory_workspace_resolve") {
                val parts = mutableListOf<String>()
                if (project != null) {
                    parts.add("\"Project\":{\"id\":${project.first},\"name\":\"${project.second}\"}")
                } else {
                    parts.add("\"Project\":null")
                }
                parts.add("\"Repository\":null")
                if (candidates.isNotEmpty()) {
                    parts.add(
                        "\"Candidates\":[" +
                            candidates.joinToString(",") { "{\"id\":${it.first},\"name\":\"${it.second}\"}" } + "]",
                    )
                }
                return "{" + parts.joinToString(",") + "}"
            }
            throw IllegalStateException("no such tool: $name")
        }

        override fun rpc(method: String, args: List<Any?>): Map<String, Any?>? {
            rpcCalls.add(method to args)
            if (rpcFails) throw IllegalStateException("connection refused")
            @Suppress("UNCHECKED_CAST")
            return rpcResults[method] as? Map<String, Any?>
        }

        override fun serverUrl(): String = "http://127.0.0.1:18765"

        override fun workspacePath(): String? = "/tmp/work"
    }

    private fun collector(): Pair<MutableList<ChatEvent>, (ChatEvent) -> Unit> {
        val events = mutableListOf<ChatEvent>()
        return events to { event -> events.add(event) }
    }

    private fun lastTurn(events: List<ChatEvent>): ChatTurn {
        val turns = events.filterIsInstance<ChatEvent.Turn>()
        return turns.last().turn
    }

    private fun announcements(events: List<ChatEvent>): List<ChatEvent.Announce> =
        events.filterIsInstance<ChatEvent.Announce>()

    // ------------------------------------------------------------------- ask

    @Test
    fun `ask mode calls repotory_ask and carries the parsed sources`() {
        val transport = FakeTransport(
            mapOf("repotory_ask" to "Because the gateway retries.\n\nSources:\n[P1] note \"retry\" (id 3, project Foo)\n"),
        )
        val (events, post) = collector()
        val session = ChatSession(transport, post = post)
        session.run("why 503?", ChatMode.ASK)
        val turn = lastTurn(events)
        assertEquals(TurnState.DONE, turn.state)
        assertEquals("Because the gateway retries.", turn.answer)
        assertEquals(1, turn.sources.size)
        assertEquals("repotory_ask", transport.calls[0].first)
    }

    @Test
    fun `an unparseable source list shows the answer verbatim instead of losing it`() {
        val raw = "Answer.\n\nSources:\n[P1] note \"broken (id 3)\n"
        val transport = FakeTransport(mapOf("repotory_ask" to raw))
        val (events, post) = collector()
        val session = ChatSession(transport, post = post)
        session.run("q", ChatMode.ASK)
        val turn = lastTurn(events)
        assertEquals(TurnState.DONE, turn.state)
        assertTrue(turn.verbatim)
        assertEquals(raw, turn.answer)
        assertEquals(0, turn.sources.size)
    }

    @Test
    fun `the tool's text error becomes a failed turn, not an answer`() {
        val transport = FakeTransport(mapOf("repotory_ask" to "error: the AI endpoint refused the request"))
        val (events, post) = collector()
        val session = ChatSession(transport, post = post)
        session.run("q", ChatMode.ASK)
        val turn = lastTurn(events)
        assertEquals(TurnState.ERROR, turn.state)
        assertEquals("the AI endpoint refused the request", turn.error)
    }

    @Test
    fun `a thrown tool error becomes a failed turn`() {
        val transport = FakeTransport(emptyMap())
        val (events, post) = collector()
        val session = ChatSession(transport, post = post)
        session.run("q", ChatMode.ASK)
        val turn = lastTurn(events)
        assertEquals(TurnState.ERROR, turn.state)
        assertNotNull(turn.error)
    }

    @Test
    fun `an empty answer says so instead of showing nothing under the question`() {
        val transport = FakeTransport(mapOf("repotory_ask" to ""))
        val (events, post) = collector()
        val session = ChatSession(transport, post = post)
        session.run("q", ChatMode.ASK)
        val turn = lastTurn(events)
        assertEquals(TurnState.DONE, turn.state)
        assertEquals("The service returned an empty answer.", turn.answer)
    }

    @Test
    fun `the keyword fallback is announced as a warning, not read as an answer`() {
        val transport = FakeTransport(
            mapOf("repotory_ask" to "No AI endpoint is configured, so this is a keyword match list, NOT an answer:"),
        )
        val (events, post) = collector()
        val session = ChatSession(transport, post = post)
        session.run("q", ChatMode.ASK)
        val warned = announcements(events).last()
        assertEquals(ChatLevel.WARN, warned.level)
        assertTrue(warned.message.contains("No AI endpoint is configured"))
    }

    // ----------------------------------------------------------------- notes

    @Test
    fun `notes mode filters by the locked project and says how many were dropped`() {
        val hits = """
            [{"type":"note","id":1,"project_id":7,"title":"mine","snippet":"s"},
             {"type":"note","id":2,"project_id":9,"title":"other","snippet":"s"},
             {"type":"note","id":3,"project_id":7,"title":"mine too","snippet":"s"}]
        """.trimIndent()
        val transport = FakeTransport(mapOf("repotory_notes_search" to hits), 7L to "Cinder")
        val (events, post) = collector()
        val session = ChatSession(transport, post = post)
        session.refreshScope()
        session.run("q", ChatMode.NOTES)
        val turn = lastTurn(events)
        assertEquals(TurnState.DONE, turn.state)
        assertEquals(2, turn.cards.size)
        assertNotNull(turn.scopeNote)
        assertTrue(turn.scopeNote!!.contains("2 of 3"))
        assertTrue(turn.scopeNote!!.contains("Cinder"))
        assertTrue(
            turn.scopeNote!!.contains("The notes tool has no project filter, so the panel filtered the list."),
        )
    }

    @Test
    fun `notes mode without a lock keeps every hit and says nothing about scope`() {
        val hits = """[{"type":"note","id":1,"project_id":9,"title":"other","snippet":"s"}]"""
        val transport = FakeTransport(mapOf("repotory_notes_search" to hits))
        val (events, post) = collector()
        val session = ChatSession(transport, post = post)
        session.run("q", ChatMode.NOTES)
        val turn = lastTurn(events)
        assertEquals(1, turn.cards.size)
        assertEquals("", turn.scopeNote)
    }

    @Test
    fun `notes mode sends the workspace path so the tool can re-rank`() {
        val transport = FakeTransport(mapOf("repotory_notes_search" to "[]"))
        val (events, post) = collector()
        val session = ChatSession(transport, post = post)
        session.run("q", ChatMode.NOTES)
        val call = transport.calls.first { it.first == "repotory_notes_search" }
        assertEquals("/tmp/work", call.second["path"])
    }

    // ----------------------------------------------------------------- pages

    @Test
    fun `pages mode passes the project id to the tool - the filter is server-side`() {
        val transport = FakeTransport(
            mapOf("repotory_wiki_search" to """[{"id":1,"slug":"s","title":"P","kind":"concept","project_id":7}]"""),
            7L to "Cinder",
        )
        val (events, post) = collector()
        val session = ChatSession(transport, post = post)
        session.refreshScope()
        session.run("q", ChatMode.PAGES)
        val call = transport.calls.first { it.first == "repotory_wiki_search" }
        assertEquals(7L, call.second["project_id"])
        val turn = lastTurn(events)
        assertEquals(1, turn.cards.size)
        assertTrue(turn.scopeNote.contains("Scoped to Cinder"))
        assertTrue(turn.scopeNote.contains("that project's pages and the global ones."))
    }

    // ------------------------------------------------------------- the scope

    @Test
    fun `ask mode passes the project id to the tool too`() {
        val transport = FakeTransport(mapOf("repotory_ask" to "no evidence"), 7L to "Cinder")
        val (events, post) = collector()
        val session = ChatSession(transport, post = post)
        session.refreshScope()
        session.run("q", ChatMode.ASK)
        val call = transport.calls.first { it.first == "repotory_ask" }
        assertEquals(7L, call.second["project_id"])
    }

    @Test
    fun `unlocking drops the project id from the calls`() {
        val transport = FakeTransport(mapOf("repotory_ask" to "no evidence"), 7L to "Cinder")
        val (events, post) = collector()
        val session = ChatSession(transport, post = post)
        session.refreshScope()
        session.toggleScope()
        assertFalse(session.currentScope().locked)
        session.run("q", ChatMode.ASK)
        val call = transport.calls.first { it.first == "repotory_ask" }
        assertNull(call.second["project_id"])
    }

    @Test
    fun `a workspace that resolves to no project leaves the panel unlocked`() {
        val transport = FakeTransport(mapOf("repotory_ask" to "no evidence"))
        val (events, post) = collector()
        val session = ChatSession(transport, post = post)
        session.refreshScope()
        val scope = session.currentScope()
        assertEquals(0L, scope.projectId)
        assertFalse(scope.locked)
    }

    @Test
    fun `an unreachable MCP channel says so instead of pretending the panel is scoped`() {
        val transport = FakeTransport(mapOf("repotory_ask" to "no evidence"), toolFails = true)
        val (events, post) = collector()
        val session = ChatSession(transport, post = post)
        session.refreshScope()
        assertFalse(session.currentScope().locked)
        val warned = announcements(events).last()
        assertEquals(ChatLevel.WARN, warned.level)
        assertEquals(
            "The Cinder MCP channel is not reachable — the project lock needs it, " +
                "so the panel searches across all projects.",
            warned.message,
        )
    }

    @Test
    fun `the project lock resolves through the MCP tool, not the HTTP bridge`() {
        val transport = FakeTransport(mapOf("repotory_ask" to "no evidence"), project = 7L to "Cinder")
        val (events, post) = collector()
        val session = ChatSession(transport, post = post)
        session.refreshScope()
        // ADR-0062: the resolution is the MCP twin of the binding, so the
        // project lock no longer needs a running local service.
        val call = transport.calls.first { it.first == "repotory_workspace_resolve" }
        assertEquals("/tmp/work", call.second["path"])
        assertEquals(7L, session.currentScope().projectId)
        assertTrue(session.currentScope().locked)
    }

    // ------------------------------------------------------------- the turns

    @Test
    fun `turns accumulate - the panel is a history, not a result slot`() {
        val transport = FakeTransport(mapOf("repotory_ask" to "one"))
        val (events, post) = collector()
        val session = ChatSession(transport, post = post)
        session.run("first", ChatMode.ASK)
        session.run("second", ChatMode.ASK)
        val turns = events.filterIsInstance<ChatEvent.Turn>()
        assertTrue(turns.size >= 4)
        val ids = turns.map { it.turn.id }.toSet()
        assertEquals(2, ids.size)
        assertEquals(2, session.turns().size)
    }

    @Test
    fun `a routed re-ask appends the tool-family nudge to the question`() {
        val transport = FakeTransport(mapOf("repotory_ask" to "an answer"))
        val (_, post) = collector()
        val session = ChatSession(transport, post = post)
        session.run("original question", ChatMode.ASK)
        session.reaskRouted("turn-1", ClarifyKind.CODE)
        val asks = transport.calls.filter { it.first == "repotory_ask" }
        // The first call is the original; the second is the routed re-ask.
        assertEquals(2, asks.size)
        val reasked = asks[1].second["query"] as? String ?: ""
        assertTrue(reasked.startsWith("original question"), "the original question is kept")
        assertTrue(reasked.contains("grep_code"), "the read-source route names its tools")
        assertTrue(reasked.contains("read_source_file"), "the read-source route names its tools")
    }

    @Test
    fun `a routed re-ask to the stats family names the statistics tools`() {
        val transport = FakeTransport(mapOf("repotory_ask" to "an answer"))
        val (_, post) = collector()
        val session = ChatSession(transport, post = post)
        session.run("original question", ChatMode.ASK)
        session.reaskRouted("turn-1", ClarifyKind.STATS)
        val asks = transport.calls.filter { it.first == "repotory_ask" }
        val reasked = asks[1].second["query"] as? String ?: ""
        assertTrue(reasked.contains("query_daily_stats"), "the stats route names its tool")
        assertTrue(reasked.contains("list_projects"), "the stats route names its tool")
    }

    @Test
    fun `a supplement re-ask is not a re-ask - it adds no new turn`() {
        val transport = FakeTransport(mapOf("repotory_ask" to "an answer"))
        val (_, post) = collector()
        val session = ChatSession(transport, post = post)
        session.run("original question", ChatMode.ASK)
        val before = session.turns().size
        session.reaskRouted("turn-1", ClarifyKind.SUPPLEMENT)
        // SUPPLEMENT hands control to the reader; the session refuses it, so the
        // turn count is unchanged (the panel's supplement path is a local edit).
        assertEquals(before, session.turns().size)
    }

    @Test
    fun `a card opens in place and carries the body it read`() {
        val hits = """[{"type":"note","id":42,"project_id":7,"title":"FTS5 quirk","snippet":"s"}]"""
        val transport = FakeTransport(
            mapOf(
                "repotory_notes_search" to hits,
                "repotory_notes_read" to """{"id":42,"project_id":7,"title":"FTS5 quirk","content":"the body"}""",
            ),
        )
        val (events, post) = collector()
        val session = ChatSession(transport, post = post)
        session.run("q", ChatMode.NOTES)
        session.expandCard("turn-1", "note", 42L)
        val card = lastTurn(events).cards.first()
        val body = card.body
        assertNotNull(body)
        assertTrue(body is CardBody.NoteBody)
        assertEquals("the body", (body as CardBody.NoteBody).note.body)
    }

    @Test
    fun `a card is addressed by its type too - notes and todos share numbers`() {
        // Notes and todos have INDEPENDENT id sequences, so the same number can
        // name two different cards in one turn. Opening one must not open the
        // other.
        val hits = """
            [{"type":"note","id":42,"project_id":7,"title":"a note","snippet":"s"},
             {"type":"todo","id":42,"project_id":7,"title":"a todo","snippet":"t"}]
        """.trimIndent()
        val transport = FakeTransport(
            tools = mapOf(
                "repotory_notes_search" to hits,
                "repotory_notes_read" to """{"id":42,"project_id":7,"title":"a note","content":"the body"}""",
            ),
        )
        val (events, post) = collector()
        val session = ChatSession(transport, post = post)
        session.run("q", ChatMode.NOTES)
        session.expandCard("turn-1", "todo", 42L)
        val cards = lastTurn(events).cards
        assertEquals(2, cards.size)
        // The TODO was opened — the note beside it, with the same number, was not.
        assertTrue(cards[1].body is CardBody.TextBody)
        assertNull(cards[0].body)
    }

    // -------------------------------------------------- project recognition

    @Test
    fun `an unresolved workspace offers the projects it could belong to`() {
        // The chip used to be DISABLED here, which left the reader with
        // nothing to do (ADR-0044 decision 6). The candidates ARE the next
        // step, and they come from the server's own resolution.
        val transport = FakeTransport(
            tools = emptyMap(),
            candidates = listOf(3L to "CBiPay", 4L to "Lushan"),
        )
        val (events, post) = collector()
        val session = ChatSession(transport, post = post)
        session.refreshScope()
        assertEquals(listOf("CBiPay", "Lushan"), session.candidates().map { it.name })
        val posted = events.filterIsInstance<ChatEvent.Candidates>().last()
        assertEquals(2, posted.projects.size)
        assertEquals(3L, posted.projects.first().id)
    }

    @Test
    fun `a resolved workspace clears the candidates - there is nothing to pick`() {
        val transport = FakeTransport(tools = emptyMap(), project = 7L to "Cinder")
        val (events, post) = collector()
        val session = ChatSession(transport, post = post)
        session.refreshScope()
        assertTrue(session.candidates().isEmpty())
    }

    @Test
    fun `picking a project files the workspace under it`() {
        val transport = FakeTransport(
            tools = emptyMap(),
            project = 7L to "Cinder",
        )
        val (events, post) = collector()
        val session = ChatSession(transport, post = post)
        session.refreshScope()
        session.bindProject(7L)
        val bind = transport.rpcCalls.first { it.first == "BindWorkspaceToProject" }
        assertEquals("/tmp/work", bind.second[0])
        assertEquals(7L, bind.second[1])
    }

    // ------------------------------------------------ the external AI provider

    @Test
    fun `the provider settings come from the server, not from the plugin`() {
        val transport = FakeTransport(
            tools = emptyMap(),
            config = mapOf(
                "ai_chat_base_url" to "http://127.0.0.1:1234/v1",
                "ai_chat_model" to "qwen3",
                "ai_chat_api_key" to "********",
            ),
        )
        val (events, post) = collector()
        val session = ChatSession(transport, post = post)
        val outcome = session.loadProvider()
        assertTrue(outcome.ok)
        val settings = outcome.settings
        assertNotNull(settings)
        assertEquals("http://127.0.0.1:1234/v1", settings!!.baseUrl)
        assertEquals("qwen3", settings.model)
        // The server masks the secret; the sheet only needs to know it is there.
        assertTrue(settings.hasKey)
        // ADR-0063: the read goes over the MCP config tool, not the RPC bridge.
        assertTrue(transport.calls.any { it.first == "repotory_config_get" })
    }

    @Test
    fun `an empty api key leaves the stored key alone`() {
        // The sheet never sees the key (the server masks it), so writing an
        // empty value would silently DELETE it.
        val transport = FakeTransport(tools = emptyMap())
        val (events, post) = collector()
        val session = ChatSession(transport, post = post)
        val outcome = session.saveProvider("http://host/v1", "m", "")
        assertTrue(outcome.ok)
        val written = transport.calls.filter { it.first == "repotory_config_update" }.map { it.second["key"] }
        assertTrue(written.contains("ai_chat_base_url"))
        assertTrue(written.contains("ai_chat_model"))
        assertFalse(written.contains("ai_chat_api_key"))
    }

    @Test
    fun `a typed api key is written`() {
        val transport = FakeTransport(tools = emptyMap())
        val (events, post) = collector()
        val session = ChatSession(transport, post = post)
        session.saveProvider("http://host/v1", "m", "sk-123")
        val written = transport.calls.filter { it.first == "repotory_config_update" }.map { it.second }
        assertTrue(written.any { it["key"] == "ai_chat_api_key" && it["value"] == "sk-123" })
    }

    @Test
    fun `a rejected config write fails the save instead of pretending it landed`() {
        val transport = FakeTransport(
            tools = mapOf("repotory_config_update" to "error: unknown config key: nope"),
        )
        val (events, post) = collector()
        val session = ChatSession(transport, post = post)
        val outcome = session.saveProvider("http://host/v1", "m", "")
        assertFalse(outcome.ok)
        assertTrue(outcome.message.contains("unknown config key"))
    }

    @Test
    fun `the model list comes from the endpoint`() {
        val transport = FakeTransport(
            tools = emptyMap(),
            rpcResults = mapOf("ListAIModels" to mapOf("models" to listOf("a", "b"))),
        )
        val (events, post) = collector()
        val session = ChatSession(transport, post = post)
        val outcome = session.listProviderModels("http://host/v1", "sk")
        assertTrue(outcome.ok)
        assertEquals(listOf("a", "b"), outcome.models)
    }

    @Test
    fun `a failing endpoint reports the failure instead of pretending it worked`() {
        val transport = FakeTransport(tools = emptyMap(), rpcFails = true)
        val (events, post) = collector()
        val session = ChatSession(transport, post = post)
        val outcome = session.testProvider("http://host/v1", "m", "sk")
        assertFalse(outcome.ok)
        assertTrue(outcome.message.contains("connection refused"))
    }

    // ---------------------------------------------- the conversation continues

    /** The history argument of the nth repotory_ask call. */
    @Suppress("UNCHECKED_CAST")
    private fun historyArg(transport: FakeTransport, n: Int): List<Map<String, String>>? =
        transport.calls.filter { it.first == "repotory_ask" }[n].second["history"]
            as? List<Map<String, String>>

    @Test
    fun `the second question carries the first exchange`() {
        val transport = FakeTransport(mapOf("repotory_ask" to "an answer\n\nSources:\n"))
        val (_, post) = collector()
        val session = ChatSession(transport, post = post)

        session.run("why 503?", ChatMode.ASK)
        assertNull(historyArg(transport, 0), "a first question has nothing to continue")

        session.run("and staging?", ChatMode.ASK)
        assertEquals(listOf(mapOf("question" to "why 503?", "answer" to "an answer")), historyArg(transport, 1))
        // Two asked questions now sit behind the composer: the next one carries
        // both, which is what the placeholder promises.
        assertEquals(2, session.contextTurns())
    }

    @Test
    fun `notes turns and failures are not model context`() {
        val transport = FakeTransport(
            mapOf(
                "repotory_notes_search" to """[{"type":"note","id":1,"project_id":7,"title":"t","snippet":"s"}]""",
                "repotory_ask" to "answer\n\nSources:\n",
            ),
        )
        val (_, post) = collector()
        val session = ChatSession(transport, post = post)
        session.run("find the note", ChatMode.NOTES)
        session.run("why 503?", ChatMode.ASK)
        assertNull(historyArg(transport, 0), "a search result is not something the model said")
        // The search turned nothing into context; only the ask turn did.
        assertEquals(1, session.contextTurns())
    }

    @Test
    fun `a new conversation starts without context`() {
        val transport = FakeTransport(mapOf("repotory_ask" to "answer\n\nSources:\n"))
        val (_, post) = collector()
        val session = ChatSession(transport, post = post)
        session.run("why 503?", ChatMode.ASK)
        session.newConversation()
        session.run("unrelated", ChatMode.ASK)
        assertNull(historyArg(transport, 1))
        assertEquals(1, session.contextTurns(), "only the question asked after the reset is in context")
    }

    @Test
    fun `a labelled keyword fallback is not retold as a model answer`() {
        val fallback = "No AI endpoint is configured, so this is a keyword match list, NOT an answer:\n\nnote: retry policy\n"
        val transport = FakeTransport(mapOf("repotory_ask" to fallback))
        val (events, post) = collector()
        val session = ChatSession(transport, post = post)
        session.run("retry budget", ChatMode.ASK)
        // The panel still shows it (warning + matches), but the next request
        // must not be told the model said this.
        assertTrue(lastTurn(events).answer.contains("NOT an answer"))
        assertEquals(0, session.contextTurns())
    }

    // ------------------------------------------------------------- streaming

    /** A transport whose ask blocks until the session cancels it. */
    private class BlockingAskTransport : ChatTransport {
        val cancelledIds = mutableListOf<Long>()
        val started = java.util.concurrent.CountDownLatch(1)
        val cancelSignal = java.util.concurrent.CountDownLatch(1)

        override fun callTool(name: String, args: Map<String, Any?>): String = ""

        override fun callToolTracked(
            name: String,
            args: Map<String, Any?>,
            onDelta: (String) -> Unit,
            onStart: (Long) -> Unit,
        ): Pair<Long, String> {
            onStart(7L)
            onDelta("partial")
            started.countDown()
            // Block until the session cancels the request.
            cancelSignal.await(2, java.util.concurrent.TimeUnit.SECONDS)
            throw IllegalStateException("the request was cancelled")
        }

        override fun cancelRequest(id: Long) {
            cancelledIds.add(id)
            cancelSignal.countDown()
        }

        override fun rpc(method: String, args: List<Any?>): Map<String, Any?>? = null
        override fun serverUrl(): String = "http://127.0.0.1:0"
        override fun workspacePath(): String? = null
    }

    @Test
    fun `the ask answer streams as deltas and settles with the full answer`() {
        val transport = FakeTransport(mapOf("repotory_ask" to "hello world\n\nSources:\n"))
        val (events, post) = collector()
        val session = ChatSession(transport, post = post)
        session.run("q", ChatMode.ASK)

        val deltas = events.filterIsInstance<ChatEvent.AskDelta>()
        assertTrue(deltas.isNotEmpty(), "each delta is forwarded to the panel")
        assertEquals("hello world\n\nSources:\n", deltas.joinToString("") { it.delta })
        val turn = lastTurn(events)
        assertEquals(TurnState.DONE, turn.state)
        assertEquals("hello world", turn.answer)
    }

    @Test
    fun `a cancelled ask settles as stopped, not as an error`() {
        val transport = BlockingAskTransport()
        val (events, post) = collector()
        val session = ChatSession(transport, post = post)
        val worker = Thread { session.run("q", ChatMode.ASK) }
        worker.start()
        assertTrue(transport.started.await(2, java.util.concurrent.TimeUnit.SECONDS))
        session.cancelTurn("turn-1")
        worker.join(3000)
        assertFalse(worker.isAlive, "the blocking call must settle once cancelled")

        assertEquals(listOf(7L), transport.cancelledIds, "the exact in-flight request is cancelled")
        val turn = lastTurn(events)
        assertTrue(turn.cancelled, "a stop is not a failure")
        assertEquals(TurnState.DONE, turn.state)
        assertEquals("partial", turn.answer, "what streamed in is kept")
        assertEquals("", turn.error)
    }

    @Test
    fun `re-ask adds the same question as a new turn`() {
        val transport = FakeTransport(mapOf("repotory_ask" to "answer\n\nSources:\n"))
        val (events, post) = collector()
        val session = ChatSession(transport, post = post)
        session.run("q", ChatMode.ASK)
        session.reaskTurn("turn-1")

        val turns = session.turns()
        assertEquals(2, turns.size, "the re-ask joins as its own turn")
        assertEquals("q", turns[1].query)
        assertEquals(TurnState.DONE, turns[1].state)
        assertEquals(2, transport.calls.size)
    }
}
