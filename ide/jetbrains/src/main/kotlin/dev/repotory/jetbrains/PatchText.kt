// The pure half of "apply a patch from the answer".
//
// A patch is a unified diff the model wrote into a fenced ```diff block. This
// file owns every rule about WHAT a valid patch is and HOW it changes file
// text. It deliberately has no IntelliJ API in it: the same discipline as the
// chat model and the MCP payloads (ADR-0035) — a rule that needs a running IDE
// to check is a rule nobody checks. PatchApplier.kt is the thin shell that
// loads a Document, writes it in one command, and opens the editor.
//
// Safety is strict on purpose. Writing to the user's source is the first
// write capability this plugin has ever had (ADR-0080): a malformed patch is
// rejected whole, an ambiguous hunk is rejected whole, and a patch never
// partial-applies. Nothing is saved to disk — the editor buffer is the result
// and the user's Save (or Undo) is the only commit.
package dev.repotory.jetbrains

/** One line of a hunk. [kind] is ' ', '+', '-' or '\\' (the no-newline marker). */
internal data class PatchLine(val kind: Char, val text: String)

/** One `@@ -a,b +c,d @@` section. Counts are the header's, not the body's. */
internal data class PatchHunk(
    val oldStart: Int,
    val oldCount: Int,
    val newStart: Int,
    val newCount: Int,
    val lines: List<PatchLine>,
)

/** One file's edits, with paths already normalised to project-relative form. */
internal data class PatchFile(
    val path: String,
    val hunks: List<PatchHunk>,
) {
    val added: Int get() = hunks.sumOf { h -> h.lines.count { it.kind == '+' } }
    val removed: Int get() = hunks.sumOf { h -> h.lines.count { it.kind == '-' } }
}

/** Parse outcome: either a complete patch or one reason it cannot be applied. */
internal sealed interface ParsedPatch {
    data class Valid(val files: List<PatchFile>) : ParsedPatch
    data class Invalid(val reason: String) : ParsedPatch
}

/** Raised when a hunk does not match the file at its stated position. */
internal class PatchApplyException(message: String) : Exception(message)

/** A one-line label for the feed; null means the answer has no usable patch. */
internal fun patchLabel(answer: String): String? {
    val parsed = parsePatch(extractDiffBlocks(answer))
    val files = (parsed as? ParsedPatch.Valid)?.files ?: return null
    val added = files.sumOf { it.added }
    val removed = files.sumOf { it.removed }
    val noun = if (files.size == 1) "file" else "files"
    return "Patch · ${files.size} $noun · +$added / -$removed"
}

// Limits. A model can emit a huge fenced block; none of these may be reached
// by accident in a normal answer, and each one bounds a different resource.
private const val MAX_BLOCKS = 8
private const val MAX_FILES = 32
private const val MAX_HUNKS_PER_FILE = 200
private const val MAX_LINES_PER_HUNK = 2000
private const val MAX_LINE_LENGTH = 4096
private const val MAX_BLOCK_BYTES = 512 * 1024

/**
 * Fenced diff blocks of a settled answer.
 *
 * Both ```diff and ```patch are accepted — models use both. A fence with no
 * language is NOT taken: a ``` block is usually an example, and treating it
 * as a patch would offer to write a file from prose.
 */
internal fun extractDiffBlocks(answer: String): List<String> {
    val blocks = mutableListOf<String>()
    val fence = Regex("""(?m)^[ \t]*```(diff|patch)[ \t]*\r?\n([\s\S]*?)^[ \t]*```[ \t]*$""")
    for (m in fence.findAll(answer)) {
        if (blocks.size >= MAX_BLOCKS) break
        blocks.add(m.groupValues[2])
    }
    return blocks
}

/**
 * Parse every diff block into files, or return the FIRST reason none of them
 * may be applied. Parsing is all-or-nothing for the same reason applying is:
 * a patch with one bad hunk must not quietly write the good ones.
 */
internal fun parsePatch(blocks: List<String>): ParsedPatch {
    if (blocks.isEmpty()) return ParsedPatch.Invalid("The answer has no diff block to apply.")
    val files = mutableListOf<PatchFile>()
    for (block in blocks) {
        if (block.toByteArray().size > MAX_BLOCK_BYTES) {
            return ParsedPatch.Invalid("A diff block is too large (limit ${MAX_BLOCK_BYTES / 1024} KB).")
        }
        when (val one = parseOneBlock(block)) {
            is ParsedPatch.Invalid -> return one
            is ParsedPatch.Valid -> files.addAll(one.files)
        }
        if (files.size > MAX_FILES) {
            return ParsedPatch.Invalid("Too many files in the patch (limit $MAX_FILES).")
        }
    }
    if (files.isEmpty()) return ParsedPatch.Invalid("The diff block names no file to change.")
    return ParsedPatch.Valid(files)
}

private fun parseOneBlock(block: String): ParsedPatch {
    // A fenced block often ends with a newline; it is not a patch line.
    val lines = block.trim('\n', '\r').split('\n').map { it.removeSuffix("\r") }
    val files = mutableListOf<PatchFile>()
    var currentPath: String? = null
    var oldPath: String? = null
    var activeHunks: MutableList<PatchHunk>? = null
    var hunk: MutableList<PatchLine>? = null
    var header: HunkHeader? = null

    fun closeHunk(): String? {
        val h = hunk ?: return null
        val hdr = header ?: return "A hunk body appears without an @@ header."
        val target = activeHunks ?: return "A hunk body appears without a file header."
        if (h.size > MAX_LINES_PER_HUNK) return "A hunk has too many lines (limit $MAX_LINES_PER_HUNK)."
        val oldLines = h.count { it.kind == ' ' || it.kind == '-' }
        val newLines = h.count { it.kind == ' ' || it.kind == '+' }
        if (oldLines != hdr.oldCount || newLines != hdr.newCount) {
            return "Hunk @@ -${hdr.oldStart},${hdr.oldCount} +${hdr.newStart},${hdr.newCount} @@ " +
                "declares ${hdr.oldCount}/${hdr.newCount} lines but contains $oldLines/$newLines."
        }
        target.add(PatchHunk(hdr.oldStart, hdr.oldCount, hdr.newStart, hdr.newCount, h.toList()))
        hunk = null
        header = null
        return null
    }

    for ((index, raw) in lines.withIndex()) {
        val lineNo = index + 1
        if (raw.length > MAX_LINE_LENGTH) {
            return ParsedPatch.Invalid("Line $lineNo is too long (limit $MAX_LINE_LENGTH).")
        }
        when {
            raw.startsWith("@@ ") -> {
                closeHunk()?.let { return ParsedPatch.Invalid(it) }
                if (currentPath == null) return ParsedPatch.Invalid("Line $lineNo: @@ before any file header.")
                if ((activeHunks?.size ?: 0) >= MAX_HUNKS_PER_FILE) {
                    return ParsedPatch.Invalid("Too many hunks in one file (limit $MAX_HUNKS_PER_FILE).")
                }
                val parsed = parseHunkHeader(raw)
                    ?: return ParsedPatch.Invalid("Line $lineNo: malformed hunk header: ${raw.take(80)}")
                header = parsed
                hunk = mutableListOf()
            }
            raw.startsWith("--- ") -> {
                closeHunk()?.let { return ParsedPatch.Invalid(it) }
                oldPath = parseDiffPath(raw.removePrefix("--- "))
                    ?: return ParsedPatch.Invalid("Line $lineNo: invalid old path.")
                currentPath = null
            }
            raw.startsWith("+++ ") -> {
                closeHunk()?.let { return ParsedPatch.Invalid(it) }
                val target = parseDiffPath(raw.removePrefix("+++ "))
                    ?: return ParsedPatch.Invalid("Line $lineNo: invalid new path.")
                if (oldPath == null) return ParsedPatch.Invalid("Line $lineNo: +++ without a preceding ---.")
                if (target == "/dev/null") {
                    return ParsedPatch.Invalid("Creating or deleting files is not supported — only edits to existing files.")
                }
                if (oldPath == "/dev/null") {
                    return ParsedPatch.Invalid("Creating or deleting files is not supported — only edits to existing files.")
                }
                currentPath = target
                oldPath = null
                val hunks = mutableListOf<PatchHunk>()
                activeHunks = hunks
                files.add(PatchFile(target, hunks))
            }
            raw.startsWith("diff --git ") || raw.startsWith("index ") || raw.startsWith("====") -> {
                // Metadata lines from `git diff`; inert, but a hunk cannot span
                // one. Closing here keeps a stale body from leaking forward.
                closeHunk()?.let { return ParsedPatch.Invalid(it) }
            }
            hunk != null && (raw.startsWith(" ") || raw.startsWith("+") || raw.startsWith("-") || raw.startsWith("\\")) -> {
                val kind = raw[0]
                val text = if (kind == '\\') raw else raw.drop(1)
                hunk!!.add(PatchLine(kind, text))
            }
            raw.isBlank() && hunk == null -> Unit
            else -> {
                return ParsedPatch.Invalid(
                    "Line $lineNo is not part of a diff: ${raw.take(80)}",
                )
            }
        }
    }
    closeHunk()?.let { return ParsedPatch.Invalid(it) }
    if (files.any { it.hunks.isEmpty() }) {
        return ParsedPatch.Invalid("A file in the patch has no hunks.")
    }
    return ParsedPatch.Valid(files)
}

private data class HunkHeader(val oldStart: Int, val oldCount: Int, val newStart: Int, val newCount: Int)

private fun parseHunkHeader(raw: String): HunkHeader? {
    // @@ -old[,count] +new[,count] @@ optional section heading
    val m = Regex("""^@@ -(\d+)(?:,(\d+))? \+(\d+)(?:,(\d+))? @@(?:.*)$""").matchEntire(raw)
        ?: return null
    val oldStart = m.groupValues[1].toIntOrNull() ?: return null
    val newStart = m.groupValues[3].toIntOrNull() ?: return null
    val oldCount = if (m.groupValues[2].isEmpty()) 1 else m.groupValues[2].toIntOrNull() ?: return null
    val newCount = if (m.groupValues[4].isEmpty()) 1 else m.groupValues[4].toIntOrNull() ?: return null
    if (oldCount < 0 || newCount < 0 || oldStart > 1_000_000 || newStart > 1_000_000) {
        return null
    }
    return HunkHeader(oldStart, oldCount, newStart, newCount)
}

/**
 * The path from a ---/+++ line: strip `a/` / `b/`, drop an optional trailing
 * timestamp (git separates it with a tab), and reject anything that could
 * escape the project. The returned form is ALWAYS a relative path with '/'.
 */
private fun parseDiffPath(raw: String): String? {
    val value = raw.substringBefore('\t').trim()
    if (value.isEmpty() || value == "/dev/null") return value.ifEmpty { null }
    val rel = when {
        value.startsWith("a/") -> value.removePrefix("a/")
        value.startsWith("b/") -> value.removePrefix("b/")
        else -> return null // require the git prefix: an absolute path is never accepted
    }
    if (rel.isEmpty() || rel.startsWith("/") || rel.startsWith("\\") ||
        rel.contains("\\") || rel.contains(":") || rel.contains('\u0000') ||
        rel.split('/').any { it == ".." || it == "." }
    ) {
        return null
    }
    if (rel.toByteArray().size > MAX_LINE_LENGTH) return null
    return rel
}

/**
 * Apply all hunks of one file to [original], returning the new text.
 *
 * Each hunk is matched STRICTLY at its stated position (with a running offset
 * for earlier hunks). A mismatch throws rather than guessing a nearby line —
 * a patch applied at the wrong place is worse than no patch. The caller
 * therefore writes once, or not at all.
 */
internal fun applyHunks(original: String, hunks: List<PatchHunk>): String {
    val eol = if (original.contains("\r\n")) "\r\n" else "\n"
    val hadFinalNewline = original.endsWith("\n")
    val source = if (hadFinalNewline) original.dropLast(if (eol == "\r\n") 2 else 1) else original
    val lines = source.split(eol).toMutableList()

    val out = mutableListOf<String>()
    var cursor = 0 // index in `lines` of the next unconsumed original line

    for ((hIndex, hunk) in hunks.withIndex()) {
        // Both hunk ranges are in ORIGINAL-file coordinates (that is what the
        // -start number means), so no offset from earlier hunks belongs here:
        // the new side is only a description, not a second cursor to follow.
        // A zero-length range is an insertion AFTER `oldStart` lines.
        val at = if (hunk.oldCount == 0) hunk.oldStart else hunk.oldStart - 1
        if (at < cursor || at > lines.size) {
            throw PatchApplyException(
                "Hunk ${hIndex + 1} points outside the file (line ${hunk.oldStart}).",
            )
        }
        repeat(at - cursor) { out.add(lines[cursor++]) }

        var seen = 0
        for (line in hunk.lines) {
            when (line.kind) {
                '\\' -> Unit // the no-newline note; EOL style comes from the file
                ' ', '-' -> {
                    if (cursor >= lines.size || lines[cursor] != line.text) {
                        val got = lines.getOrNull(cursor)?.take(60) ?: "<end of file>"
                        throw PatchApplyException(
                            "Hunk ${hIndex + 1} does not match line ${cursor + 1}: " +
                                "expected \"${line.text.take(60)}\", found \"$got\".",
                        )
                    }
                    cursor++
                    seen++
                }
                '+' -> Unit
                else -> throw PatchApplyException("Hunk ${hIndex + 1} has an unknown line marker.")
            }
        }
        if (seen != hunk.oldCount) {
            throw PatchApplyException("Hunk ${hIndex + 1} changed length while applying.")
        }
        for (line in hunk.lines) {
            if (line.kind == ' ' || line.kind == '+') out.add(line.text)
        }
    }
    repeat(lines.size - cursor) { out.add(lines[cursor++]) }
    val body = out.joinToString(eol)
    return if (hadFinalNewline) body + eol else body
}
