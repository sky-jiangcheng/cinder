// The local conversation history: what the panel keeps between IDE sessions.
//
// It is a file, not a service call. A history list is per-user, small and
// read on demand — going through the MCP channel would mean an answer-shaped
// tool that never answers anything, and the panel must be able to open an old
// conversation while the AI endpoint is down.
//
// One JSON array, newest first, capped at [ChatHistoryStore.LIMIT]. A corrupt
// entry is skipped rather than losing the whole file: an unreadable line is
// one lost conversation, an unreadable file is all of them.
package dev.repotory.jetbrains

import com.google.gson.Gson
import com.google.gson.JsonParser
import com.intellij.openapi.application.PathManager
import java.nio.charset.StandardCharsets
import java.nio.file.Files
import java.nio.file.Path
import java.nio.file.Paths
import java.nio.file.StandardCopyOption
import java.util.UUID

/**
 * One conversation as it is stored and listed.
 *
 * The turns are the panel's own [ChatTurn]; card bodies are dropped on save
 * (they are fetched again when the card is opened, and a stale note body in a
 * list of history would be a lie). The id is the conversation's, not the
 * turn's — the turns keep theirs so the feed's links still address them.
 */
internal data class SavedConversation(
    val id: String = "",
    val title: String = "",
    val updatedAt: Long = 0L,
    val turns: List<ChatTurn> = emptyList(),
) {
    /** True when the search box should keep this row. */
    fun matches(needle: String): Boolean {
        val text = needle.trim()
        if (text.isEmpty()) return true
        if (title.contains(text, ignoreCase = true)) return true
        return turns.any { turn ->
            turn.query.contains(text, ignoreCase = true) ||
                turn.answer.contains(text, ignoreCase = true) ||
                turn.error.contains(text, ignoreCase = true)
        }
    }
}

/**
 * The conversation store.
 *
 * Every call reads or writes the file: the list is small, and a cache would
 * add a second source of truth for no gain. Writes go through a temp file so
 * an IDE killed mid-write cannot truncate the existing history.
 */
internal class ChatHistoryStore(private val file: Path) {

    companion object {
        /** Older conversations are dropped; this is a history, not an archive. */
        const val LIMIT = 50

        /**
         * Where the history lives: the IDE's system directory, so it survives
         * an uninstall of the plugin only if the user keeps that directory —
         * the same lifetime the IDE gives every other plugin's state.
         */
        fun defaultFile(): Path = Paths.get(PathManager.getSystemPath(), "cinder", "chat-history.json")
    }

    private val gson = Gson()

    /** Every saved conversation, newest first. */
    fun all(): List<SavedConversation> = read().sortedByDescending { it.updatedAt }

    /** Save one conversation, replacing the same id. */
    fun upsert(conversation: SavedConversation) {
        if (conversation.id.isBlank() || conversation.turns.isEmpty()) return
        val next = read().filterNot { it.id == conversation.id } + conversation
        write(next.sortedByDescending { it.updatedAt }.take(LIMIT))
    }

    /** Remove one conversation. */
    fun delete(id: String) {
        write(read().filterNot { it.id == id })
    }

    /** Remove every conversation. */
    fun clear() {
        write(emptyList())
    }

    private fun read(): List<SavedConversation> {
        if (!Files.exists(file)) return emptyList()
        val text = runCatching { Files.readString(file, StandardCharsets.UTF_8) }.getOrNull().orEmpty()
        if (text.isBlank()) return emptyList()
        val array = runCatching { JsonParser.parseString(text).asJsonArray }.getOrNull() ?: return emptyList()
        return array.mapNotNull { element ->
            runCatching { gson.fromJson(element, SavedConversation::class.java) }.getOrNull()
        }.filter { it.id.isNotBlank() && it.turns.isNotEmpty() }
    }

    private fun write(conversations: List<SavedConversation>) {
        runCatching {
            file.parent?.let { Files.createDirectories(it) }
            val tmp = file.resolveSibling(file.fileName.toString() + ".tmp")
            Files.writeString(tmp, gson.toJson(conversations), StandardCharsets.UTF_8)
            runCatching { Files.move(tmp, file, StandardCopyOption.REPLACE_EXISTING) }
                .onFailure { Files.copy(tmp, file, StandardCopyOption.REPLACE_EXISTING); Files.deleteIfExists(tmp) }
        }
    }
}

/** A fresh id; ordering comes from `updatedAt`, never from this string. */
internal fun newConversationId(): String = "c-" + UUID.randomUUID().toString().take(8)

/** The first question, flattened into a one-line title for the list. */
internal fun conversationTitle(question: String): String =
    question.replace(Regex("\\s+"), " ").trim().take(60)
        .ifBlank { "Untitled conversation" }
