package dev.repotory.jetbrains

import java.nio.file.Files
import java.nio.file.Path
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertFalse
import kotlin.test.assertTrue

/**
 * The local history: what is kept, what the search sees, and what survives a
 * round trip through the file.
 *
 * The store is a file on purpose, so the tests use a real temp file rather
 * than a fake: an in-memory fake would not catch a serialisation that cannot
 * be read back.
 */
class ChatHistoryTest {

    private fun tempStore(): ChatHistoryStore =
        ChatHistoryStore(Files.createTempDirectory("cinder-history").resolve("history.json"))

    private fun conversation(id: String, at: Long, vararg questions: String) = SavedConversation(
        id = id,
        title = conversationTitle(questions.first()),
        updatedAt = at,
        turns = questions.mapIndexed { i, q ->
            ChatTurn(id = "turn-${i + 1}", mode = ChatMode.ASK, query = q, state = TurnState.DONE, answer = "answer to $q")
        },
    )

    @Test
    fun `a conversation survives the file — turns included`() {
        val store = tempStore()
        store.upsert(
            conversation("c1", 1_000L, "重试策略在哪？", "429 怎么处理？").let { saved ->
                saved.copy(
                    turns = saved.turns.mapIndexed { i, turn ->
                        if (i == 0) turn.copy(sources = listOf(EvidenceSource(ref = "P1", type = "page", title = "Retry", id = 3L))) else turn
                    },
                )
            },
        )

        val loaded = store.all().single()
        assertEquals("c1", loaded.id)
        assertEquals("重试策略在哪？", loaded.title)
        assertEquals(2, loaded.turns.size)
        assertEquals("answer to 重试策略在哪？", loaded.turns[0].answer)
        assertEquals("P1", loaded.turns[0].sources.single().ref)
    }

    @Test
    fun `only the newest LIMIT conversations are kept`() {
        val store = tempStore()
        (1..ChatHistoryStore.LIMIT + 3).forEach { n ->
            store.upsert(conversation("c$n", n.toLong(), "question $n"))
        }
        val all = store.all()
        assertEquals(ChatHistoryStore.LIMIT, all.size)
        assertEquals("c${ChatHistoryStore.LIMIT + 3}", all.first().id)
    }

    @Test
    fun `delete removes one, clear removes all`() {
        val store = tempStore()
        store.upsert(conversation("c1", 1L, "first"))
        store.upsert(conversation("c2", 2L, "second"))

        store.delete("c1")
        assertEquals(listOf("c2"), store.all().map { it.id })

        store.clear()
        assertTrue(store.all().isEmpty())
    }

    @Test
    fun `search looks at the title, the questions and the answers`() {
        val saved = conversation("c1", 1L, "How does the retry backoff work?")
            .let { it.copy(turns = it.turns.map { turn -> turn.copy(answer = "It doubles from one second.") }) }

        assertTrue(saved.matches("retry"), "a title/question hit must match")
        assertTrue(saved.matches("DOUBLES"), "an answer hit must match, case-insensitively")
        assertFalse(saved.matches("kubernetes"), "an unrelated word must not match")
        assertTrue(saved.matches("  "), "a blank needle keeps the row")
    }

    // ------------------------------------------------------------- the session

    private class AskTransport(private val reply: String) : ChatTransport {
        override fun callTool(name: String, args: Map<String, Any?>): String =
            if (name == "repotory_ask") reply else """{"Project":null}"""

        override fun callToolTracked(
            name: String,
            args: Map<String, Any?>,
            onDelta: (String) -> Unit,
            onStart: (Long) -> Unit,
        ): Pair<Long, String> {
            val text = callTool(name, args)
            onStart(1L)
            onDelta(text)
            return 1L to text
        }

        override fun cancelRequest(id: Long) {}

        override fun rpc(method: String, args: List<Any?>): Map<String, Any?>? = null
        override fun serverUrl(): String = "http://127.0.0.1:0"
        override fun workspacePath(): String? = null
    }

    @Test
    fun `asking saves the conversation, and a new session can reopen it`() {
        val store = tempStore()
        val first = ChatSession(AskTransport("An answer."), store, { })
        first.run("介绍一下当前项目", ChatMode.ASK)

        val saved = store.all().single()
        assertEquals("介绍一下当前项目", saved.title)
        assertEquals(1, saved.turns.size)

        val second = ChatSession(AskTransport("Another answer."), store, { })
        second.openConversation(saved)
        assertEquals(1, second.turns().size)
        assertEquals(saved.id, second.currentConversationId())

        // The restored conversation continues its own id sequence.
        second.run("追问", ChatMode.ASK)
        assertEquals(2, second.turns().size)
        assertEquals("turn-2", second.turns()[1].id)
    }

    @Test
    fun `a conversation stored mid-flight opens as failed, not as working`() {
        val store = tempStore()
        val session = ChatSession(AskTransport("x"), store, { })
        session.openConversation(
            SavedConversation(
                id = "c9",
                title = "interrupted",
                updatedAt = 1L,
                turns = listOf(ChatTurn(id = "turn-1", mode = ChatMode.ASK, query = "q", state = TurnState.PENDING)),
            ),
        )

        val turn = session.turns().single()
        assertEquals(TurnState.ERROR, turn.state)
        assertTrue(turn.error.isNotBlank())
    }

    @Test
    fun `new conversation clears the feed and keeps the old one on disk`() {
        val store = tempStore()
        val session = ChatSession(AskTransport("An answer."), store, { })
        session.run("first", ChatMode.ASK)

        session.newConversation()
        assertTrue(session.turns().isEmpty())
        assertEquals(1, store.all().size, "the finished conversation must be kept")
    }

    /** A fresh store path must not be created merely by reading it. */
    @Test
    fun `reading a store that was never written returns nothing and creates no file`() {
        val file: Path = Files.createTempDirectory("cinder-history").resolve("never-written.json")
        assertTrue(ChatHistoryStore(file).all().isEmpty())
        assertFalse(Files.exists(file))
    }
}
