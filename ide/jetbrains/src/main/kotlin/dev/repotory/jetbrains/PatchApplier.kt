// The IntelliJ half of "apply a patch from the answer". Everything about
// WHAT the patch means lives in PatchText.kt; this file only does what the
// platform alone can do: resolve a path inside the current project, get the
// editor's Document, write it in ONE undoable command, and open the result.
//
// Contract (ADR-0080, L3):
//   · the user confirms first — this function is never called on a link click
//     without a Yes from the confirmation dialog;
//   · every file is validated AND its new text computed before any write, so
//     a bad hunk cannot leave a half-applied patch behind;
//   · writes go to the in-memory Document only. No save, no disk write, no
//     git command. The user reviews in the editor and saves (or undoes).
package dev.repotory.jetbrains

import com.intellij.openapi.command.WriteCommandAction
import com.intellij.openapi.fileEditor.FileDocumentManager
import com.intellij.openapi.fileEditor.FileEditorManager
import com.intellij.openapi.project.Project
import com.intellij.openapi.vfs.LocalFileSystem
import com.intellij.openapi.vfs.VirtualFile
import com.intellij.openapi.editor.Document
import java.io.File

/** One validated file, ready to be written. No work is left after phase 1. */
private data class PendingEdit(
    val path: String,
    val file: VirtualFile,
    val document: Document,
    val newText: String,
)

/** What one apply attempt did. Shown verbatim in the panel's announcement bar. */
internal sealed interface PatchApplyOutcome {
    data class Applied(val files: List<String>, val added: Int, val removed: Int) : PatchApplyOutcome
    data class Failed(val reason: String) : PatchApplyOutcome
}

/**
 * Apply the diff blocks of [answer] to the current project's editor buffers.
 *
 * MUST be called on the EDT: FileDocumentManager and WriteCommandAction are
 * UI-thread APIs. The caller is the feed's link dispatcher, which is.
 */
internal fun applyAnswerPatch(project: Project, answer: String): PatchApplyOutcome {
    val blocks = extractDiffBlocks(answer)
    val parsed = parsePatch(blocks)
    val files = when (parsed) {
        is ParsedPatch.Invalid -> return PatchApplyOutcome.Failed(parsed.reason)
        is ParsedPatch.Valid -> parsed.files
    }
    val root = project.basePath?.let { File(it).canonicalFile }
        ?: return PatchApplyOutcome.Failed("This project has no local root path to apply a patch to.")

    // Phase 1: resolve and compute, with NO writes. `document.setText` is
    // deliberately not touched until every file has passed.
    val pending = mutableListOf<PendingEdit>()
    for (file in files) {
        val vf = resolveInside(root, file.path)
            ?: return PatchApplyOutcome.Failed(
                "${file.path} is not an editable file inside this project.",
            )
        val document = FileDocumentManager.getInstance().getDocument(vf)
            ?: return PatchApplyOutcome.Failed("${file.path} is not a text file the editor can change.")
        if (document.textLength > MAX_PATCH_FILE_BYTES) {
            return PatchApplyOutcome.Failed(
                "${file.path} is too large to patch from chat (limit ${MAX_PATCH_FILE_BYTES / 1024} KB).",
            )
        }
        val newText = try {
            applyHunks(document.text, file.hunks)
        } catch (e: PatchApplyException) {
            return PatchApplyOutcome.Failed("${file.path}: ${e.message}")
        }
        pending.add(PendingEdit(file.path, vf, document, newText))
    }

    // Phase 2: one write command for the whole patch — one Undo step, and an
    // editor that shows the change as a dirty buffer instead of saving it.
    WriteCommandAction.runWriteCommandAction(project) {
        for (edit in pending) edit.document.setText(edit.newText)
    }
    for (edit in pending) {
        FileEditorManager.getInstance(project).openFile(edit.file, true)
    }
    return PatchApplyOutcome.Applied(
        files = pending.map { it.path },
        added = files.sumOf { it.added },
        removed = files.sumOf { it.removed },
    )
}

private const val MAX_PATCH_FILE_BYTES = 2 * 1024 * 1024

/** Directories that never receive a chat-authored patch. */
private val EXCLUDED_TOP = setOf(".git", ".idea", ".gradle", "node_modules", "build", "out", "dist", "target")

/**
 * Resolve a project-relative path to a real file, rejecting escapes.
 *
 * `canonicalFile` resolves `..` AND symlinks/junctions, so a link inside the
 * project that points outside it is caught by the startsWith check — a plain
 * string prefix check would not be enough. Existing file only: L3 edits code,
 * it does not create files (PatchText rejects /dev/null headers too).
 */
private fun resolveInside(root: File, relative: String): VirtualFile? {
    val target = File(root, relative).canonicalFile
    if (!target.toPath().startsWith(root.toPath())) return null
    if (EXCLUDED_TOP.any { root.toPath().relativize(target.toPath()).startsWith(it) }) return null
    if (!target.isFile) return null
    return LocalFileSystem.getInstance().findFileByPath(target.path)
}
