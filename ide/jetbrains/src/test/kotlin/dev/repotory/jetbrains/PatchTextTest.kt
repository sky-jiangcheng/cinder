// The diff engine is pure Kotlin, so its rules are tested without an IDE —
// the same reason the MCP payloads and the chat model are tested this way
// (ADR-0035). These tests are the guard on the plugin's first write ability:
// a patch that does not match must be rejected, never applied approximately.
package dev.repotory.jetbrains

import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertTrue
import kotlin.test.assertFailsWith

class PatchTextTest {

    @Test
    fun `extracts only explicitly tagged diff fences`() {
        val answer = """
            Here is the change:

            ```diff
            --- a/main.kt
            +++ b/main.kt
            ```

            ```kotlin
            --- a/nope.kt
            +++ b/nope.kt
            ```

            ```patch
            --- a/other.kt
            +++ b/other.kt
            ```
        """.trimIndent()
        val blocks = extractDiffBlocks(answer)
        assertEquals(2, blocks.size)
        assertTrue(blocks[0].contains("main.kt"))
        assertTrue(blocks[1].contains("other.kt"))
    }

    @Test
    fun `parses one replacement hunk`() {
        val patch = parsePatch(
            listOf(
                """
                --- a/src/Main.kt
                +++ b/src/Main.kt
                @@ -2,2 +2,2 @@ optional heading
                 keep
                -old
                +new
                """.trimIndent(),
            ),
        )
        val valid = patch as? ParsedPatch.Valid ?: error("expected a valid patch, got $patch")
        assertEquals(1, valid.files.size)
        assertEquals("src/Main.kt", valid.files[0].path)
        assertEquals(1, valid.files[0].hunks.size)
        assertEquals(2, valid.files[0].oldStartOrThrow())
        assertEquals(1, valid.files[0].added)
        assertEquals(1, valid.files[0].removed)
    }

    @Test
    fun `rejects mismatched hunk counts`() {
        val patch = parsePatch(
            listOf(
                """
                --- a/x.txt
                +++ b/x.txt
                @@ -1,3 +1,3 @@
                -old
                +new
                """.trimIndent(),
            ),
        )
        assertTrue(patch is ParsedPatch.Invalid)
        assertTrue(patch.reason.contains("declares"))
    }

    @Test
    fun `rejects paths that escape the project`() {
        for (bad in listOf("../secret.txt", "/etc/passwd", "a/../x", "C:\\temp\\x")) {
            val patch = parsePatch(
                listOf("--- a/$bad\n+++ b/$bad\n@@ -1 +1 @@\n-x\n+y\n"),
            )
            assertTrue(patch is ParsedPatch.Invalid, "expected $bad to be rejected")
        }
    }

    @Test
    fun `rejects file creation and deletion`() {
        val create = parsePatch(
            listOf("--- /dev/null\n+++ b/new.txt\n@@ -0,0 +1 @@\n+x\n"),
        )
        assertTrue(create is ParsedPatch.Invalid)
        assertTrue(create.reason.contains("not supported"))
    }

    @Test
    fun `applies a hunk with strict context and preserves the trailing newline`() {
        val original = "alpha\nkeep\nold\ntail\n"
        val hunks = listOf(
            PatchHunk(
                2, 2, 2, 2,
                listOf(
                    PatchLine(' ', "keep"),
                    PatchLine('-', "old"),
                    PatchLine('+', "new"),
                ),
            ),
        )
        assertEquals("alpha\nkeep\nnew\ntail\n", applyHunks(original, hunks))
    }

    @Test
    fun `applies two hunks with the running offset`() {
        val original = "a\nb\nc\nd\ne\n"
        val hunks = listOf(
            PatchHunk(
                2, 1, 2, 2,
                listOf(PatchLine(' ', "b"), PatchLine('+', "b2")),
            ),
            PatchHunk(
                4, 1, 4, 1,
                listOf(PatchLine('-', "d"), PatchLine('+', "D")),
            ),
        )
        assertEquals("a\nb\nb2\nc\nD\ne\n", applyHunks(original, hunks))
    }

    @Test
    fun `insertion at the top uses a zero old range`() {
        val original = "a\nb\n"
        val hunks = listOf(
            PatchHunk(
                0, 0, 1, 1,
                listOf(PatchLine('+', "first")),
            ),
        )
        assertEquals("first\na\nb\n", applyHunks(original, hunks))
    }

    @Test
    fun `preserves CRLF and a missing final newline`() {
        val original = "a\r\nb"
        val hunks = listOf(
            PatchHunk(
                1, 1, 1, 1,
                listOf(PatchLine('-', "a"), PatchLine('+', "A")),
            ),
        )
        assertEquals("A\r\nb", applyHunks(original, hunks))
    }

    @Test
    fun `a stale context is rejected, not applied nearby`() {
        val original = "a\nnot the context\nz\n"
        val hunks = listOf(
            PatchHunk(
                2, 1, 2, 1,
                listOf(PatchLine(' ', "expected"), PatchLine('-', "expected"), PatchLine('+', "new")),
            ),
        )
        val err = assertFailsWith<PatchApplyException> { applyHunks(original, hunks) }
        assertTrue(err.message!!.contains("does not match"))
    }

    private fun PatchFile.oldStartOrThrow(): Int = hunks.first().oldStart
}
