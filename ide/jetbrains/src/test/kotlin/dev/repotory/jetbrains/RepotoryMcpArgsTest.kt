package dev.repotory.jetbrains

import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertTrue

/**
 * Tool arguments as JSON.
 *
 * The ask history is the first structured argument the panel sends, and the old
 * converter turned everything that was not a string/number/boolean into
 * `toString()` — for a List that is `[{question=x, answer=y}]`, which is not
 * JSON. The tool dropped it and answered without the history, so the failure
 * looked exactly like a model that ignored context.
 */
class RepotoryMcpArgsTest {

    @Test
    fun `a list of maps becomes a JSON array of objects`() {
        val args = toJsonArgs(
            mapOf(
                "query" to "and staging?",
                "history" to listOf(
                    mapOf("question" to "why 503?", "answer" to "it retries"),
                    mapOf("question" to "and prod?", "answer" to "same"),
                ),
            ),
        )
        assertEquals("and staging?", args.get("query").asString)
        val history = args.getAsJsonArray("history")
        assertEquals(2, history.size())
        val first = history[0].asJsonObject
        assertEquals("why 503?", first.get("question").asString)
        assertEquals("it retries", first.get("answer").asString)
    }

    @Test
    fun `scalars keep their type and nulls are dropped`() {
        val args = toJsonArgs(mapOf("project_id" to 7L, "locked" to true, "unset" to null))
        assertEquals(7L, args.get("project_id").asLong)
        assertTrue(args.get("locked").asBoolean)
        assertTrue(!args.has("unset"), "a null argument is omitted, not sent as the string \"null\"")
    }

    @Test
    fun `a nested list of lists stays nested`() {
        val args = toJsonArgs(mapOf("ids" to listOf(listOf(1, 2), listOf(3))))
        val outer = args.getAsJsonArray("ids")
        assertEquals(2, outer[0].asJsonArray.size())
        assertEquals(3, outer[1].asJsonArray[0].asInt)
    }
}
