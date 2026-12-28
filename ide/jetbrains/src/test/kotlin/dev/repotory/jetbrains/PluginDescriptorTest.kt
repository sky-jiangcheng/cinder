package dev.repotory.jetbrains

import java.io.File
import javax.xml.parsers.DocumentBuilderFactory
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertNotNull
import kotlin.test.assertTrue

/**
 * Guards the shortcut declaration in META-INF/plugin.xml against the two
 * startup failures the IntelliJ platform has already handed us:
 *
 * 1. `<keystroke>` as a child of `<keyboard-shortcut>` — on 252,
 *    `KeymapShortcutOperationKt.processKeyboardShortcutNode` only reads
 *    `first-keystroke` / `second-keystroke` attributes, so the child form
 *    threw `"first-keystroke" attribute must be specified` and the shortcut
 *    never registered.
 * 2. `first-keystroke` without `keymap` — the same method requires a
 *    non-blank `keymap` attribute (`attribute "keymap" should be defined`)
 *    and the SDK documents both as required on `<keyboard-shortcut>`.
 *
 * `gradle buildPlugin` does not catch either one: the XML parses fine, and
 * the failure only happens when the IDE's ActionManager registers the action
 * at startup. This test needs no IDE fixtures, so `gradle test` (also run by
 * CI's jetbrains-plugin-test job) is the cheap place to catch a regression.
 */
class PluginDescriptorTest {
    @Test
    fun `every shortcut declares the attributes the platform requires`() {
        val document = DocumentBuilderFactory.newInstance()
            .newDocumentBuilder()
            .parse(descriptorFile())

        val keyboardShortcuts = document.getElementsByTagName("keyboard-shortcut")
        assertTrue(keyboardShortcuts.length > 0, "plugin.xml should declare the Cinder shortcut")

        for (i in 0 until keyboardShortcuts.length) {
            val shortcut = keyboardShortcuts.item(i)
            val keymap = shortcut.attributes.getNamedItem("keymap")?.nodeValue?.trim()
            assertTrue(
                !keymap.isNullOrEmpty(),
                "keyboard-shortcut #$i must declare a non-blank keymap attribute",
            )
            val first = shortcut.attributes.getNamedItem("first-keystroke")?.nodeValue?.trim()
            assertTrue(
                !first.isNullOrEmpty(),
                "keyboard-shortcut #$i must declare a non-blank first-keystroke attribute",
            )
            // `<keystroke>` is only a child of `<mouse-shortcut>`, never of
            // `<keyboard-shortcut>` — a stray child is silently ignored by the
            // platform and leaves the shortcut unregistered.
            val children = shortcut.childNodes
            for (j in 0 until children.length) {
                assertTrue(
                    children.item(j).nodeType != org.w3c.dom.Node.ELEMENT_NODE,
                    "keyboard-shortcut #$i must not use child elements",
                )
            }
        }

        // `$default` is KeymapManager.DEFAULT_KEYMAP_ID on both the declared
        // floor (242) and the build target (252); it is what makes Ctrl+Alt+R
        // active in the default keymap.
        assertEquals(
            "\$default",
            keyboardShortcuts.item(0).attributes.getNamedItem("keymap")?.nodeValue?.trim(),
            "the Cinder shortcut should be registered in the default keymap",
        )

        val mouseShortcuts = document.getElementsByTagName("mouse-shortcut")
        for (i in 0 until mouseShortcuts.length) {
            val shortcut = mouseShortcuts.item(i)
            assertTrue(
                !shortcut.attributes.getNamedItem("keymap")?.nodeValue.isNullOrBlank(),
                "mouse-shortcut #$i must declare a non-blank keymap attribute",
            )
        }
    }

    private fun descriptorFile(): File {
        val inProjectDir = File("src/main/resources/META-INF/plugin.xml")
        if (inProjectDir.isFile) return inProjectDir
        val url = javaClass.classLoader.getResource("META-INF/plugin.xml")
        assertNotNull(url, "META-INF/plugin.xml must be on the test classpath")
        return File(url.toURI())
    }
}
