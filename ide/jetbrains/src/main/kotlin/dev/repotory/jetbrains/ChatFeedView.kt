// The conversation feed's surface, in two flavours.
//
// The feed is HTML either way, but the two renderers are not equivalent:
// JEditorPane speaks HTML 3.2 and cannot run a script, so a mermaid block can
// only ever be its source there. JCEF (the IDE's bundled Chromium) renders the
// same HTML properly and runs the bundled mermaid engine, which is what makes
// flowcharts and sequence diagrams actually appear.
//
// So: JCEF when the platform supports it, JEditorPane as the fallback. The
// panel talks to this class, never to either renderer — scrolling, links and
// repaint are the view's business, decided where the renderer is known.
package dev.repotory.jetbrains

import com.intellij.openapi.application.PathManager
import com.intellij.openapi.diagnostic.Logger
import com.intellij.ui.JBColor
import com.intellij.ui.jcef.JBCefApp
import com.intellij.ui.jcef.JBCefBrowser
import com.intellij.ui.jcef.JBCefBrowserBase
import com.intellij.ui.jcef.JBCefJSQuery
import com.intellij.util.ui.UIUtil
import org.cef.browser.CefBrowser
import org.cef.browser.CefFrame
import org.cef.handler.CefLoadHandlerAdapter
import org.cef.handler.CefRequestHandlerAdapter
import org.cef.network.CefRequest
import java.awt.Color
import java.io.File
import javax.swing.JComponent
import javax.swing.JEditorPane
import javax.swing.JScrollPane
import javax.swing.SwingUtilities
import javax.swing.event.HyperlinkEvent

/**
 * The feed as the panel sees it: one component, one HTML setter.
 *
 * [html] is the whole document (the JEditorPane needs it); [fragment] is the
 * body content, used by the browser view so it can swap content without
 * reloading the document and re-initialising the diagram engine.
 */
internal class ChatFeedView(private val onLink: (String) -> Unit) {

    private var browser: JBCefBrowser? = null
    private var fallback: JEditorPane? = null
    private var fallbackScroll: JScrollPane? = null
    private var pendingFragment: String? = null
    private var documentLoaded = false

    /** The JS→Kotlin bridge a click on an `<a>` uses. */
    private var linkQuery: JBCefJSQuery? = null

    /** The injected bridge call, kept so a reloaded shell can be rebuilt. */
    private var linkBridge: String = ""

    /** Where the engine and the shell are served from. */
    private var baseUrl: String = ""

    private val logger = Logger.getInstance(ChatFeedView::class.java)

    /** The component the panel adds to its layout. */
    val component: JComponent
        get() = browser?.component ?: fallbackScroll!!

    init {
        // JCEF is the only renderer that can run the diagram engine. When the
        // platform cannot start it (JCEF off, headless IDE, a failed load) the
        // Swing pane takes over with the same HTML — mermaid blocks then show
        // their source, which is worse but never blank.
        val started = JBCefApp.isSupported() && runCatching { startBrowser() }.getOrDefault(false)
        if (!started) startFallback()
    }

    /** Bring up the browser view; false when the native peer refused to load. */
    private fun startBrowser(): Boolean {
        val view = JBCefBrowser()
        val ok = runCatching {
            // Clicks are carried over a JS query rather than by letting the
            // page navigate: `repotory:` is not a scheme Chromium can load, and
            // an http(s) link must open in the SYSTEM browser, not inside the
            // panel (which is what a plain navigation would do).
            // Bind the Base overload on purpose: create(JBCefBrowser) is
            // @Deprecated(forRemoval = true), and Kotlin picks it by default
            // because JBCefBrowser is the more specific parameter type.
            // create(JBCefBrowserBase) is the supported entry point and exists
            // unchanged in both 2024.2 and 2025.2 — verified, not assumed.
            val browserBase: JBCefBrowserBase = view
            val query = JBCefJSQuery.create(browserBase)
            query.addHandler { href ->
                SwingUtilities.invokeLater { onLink(href) }
                JBCefJSQuery.Response("ok")
            }
            linkQuery = query
            linkBridge = query.inject("cinderLink")
            baseUrl = engineBaseUrl()
            view.loadHTML(shellHtml(linkBridge), baseUrl)
            view.jbCefClient.addRequestHandler(
                object : CefRequestHandlerAdapter() {
                    override fun onBeforeBrowse(
                        cefBrowser: CefBrowser?,
                        frame: CefFrame?,
                        request: CefRequest?,
                        userGesture: Boolean,
                        isRedirect: Boolean,
                    ): Boolean {
                        // Belt and braces: a click the page's handler missed
                        // (e.g. a link inside a <pre>) still never navigates.
                        val url = request?.url ?: return false
                        if (url.startsWith(ChatConsoleHtml.LINK_SCHEME) ||
                            url.startsWith("http://") ||
                            url.startsWith("https://")
                        ) {
                            SwingUtilities.invokeLater { onLink(url) }
                            return true
                        }
                        return false
                    }
                },
                view.cefBrowser,
            )
            // The shell is loaded asynchronously; the first content waits for
            // the document, so a repaint arriving early is not dropped.
            view.jbCefClient.addLoadHandler(
                object : CefLoadHandlerAdapter() {
                    override fun onLoadEnd(cefBrowser: CefBrowser?, frame: CefFrame?, httpStatusCode: Int) {
                        if (frame?.isMain != true) return
                        documentLoaded = true
                        val queued = pendingFragment ?: return
                        pendingFragment = null
                        runCatching {
                            cefBrowser?.executeJavaScript("cinderRender(${quote(queued)})", cefBrowser.url, 0)
                        }
                    }
                },
                view.cefBrowser,
            )
        }.isSuccess
        if (!ok) {
            runCatching { view.dispose() }
            return false
        }
        browser = view
        return true
    }

    /** The Swing pane: HTML 3.2, no script, mermaid as source. */
    private fun startFallback() {
        val pane = JEditorPane()
        pane.contentType = "text/html"
        pane.isEditable = false
        pane.editorKit = detailHtmlKit()
        pane.border = javax.swing.BorderFactory.createEmptyBorder()
        pane.addHyperlinkListener { event ->
            if (event.eventType == HyperlinkEvent.EventType.ACTIVATED) onLink(event.description)
        }
        val scroll = JScrollPane(pane)
        scroll.border = javax.swing.BorderFactory.createEmptyBorder()
        fallback = pane
        fallbackScroll = scroll
    }

    /**
     * Replace the feed from its body fragment.
     *
     * Only the fragment is passed in: wrapping it in html/body is a renderer
     * detail, not something the panel should have to know twice.
     */
    fun show(fragment: String) {
        val view = browser
        if (view != null) {
            if (!documentLoaded) {
                pendingFragment = fragment
                return
            }
            // A dropped injection would leave the panel showing an older feed
            // and looking like history had gone missing, so a failure falls
            // back to a full document reload instead of being swallowed.
            val ok = runCatching {
                view.cefBrowser.executeJavaScript("cinderRender(${quote(fragment)})", view.cefBrowser.url, 0)
            }.isSuccess
            if (!ok) {
                reload(view, fragment)
            }
            return
        }
        val pane = fallback ?: return
        val bar = fallbackScroll?.verticalScrollBar
        // Stick to the bottom while the reader is already there; otherwise put
        // the old offset back (a repaint must not yank a scrolled reader down).
        val stick = bar == null || bar.value + bar.visibleAmount >= bar.maximum - 48
        val top = bar?.value ?: 0
        pane.text = ChatConsoleHtml.BODY_OPEN + fragment + ChatConsoleHtml.BODY_CLOSE
        pane.caretPosition = 0
        if (bar != null) {
            SwingUtilities.invokeLater {
                bar.value = if (stick) bar.maximum else top
            }
        }
    }

    /**
     * Rebuild the page when a scripted repaint fails.
     *
     * The fragment is queued and the document reloaded; [onLoadEnd] renders it
     * once the shell is back. Slower and it loses the scroll offset, but an
     * up-to-date feed is what the panel is for.
     */
    private fun reload(view: JBCefBrowser, fragment: String) {
        logger.warn("Cinder feed: scripted repaint failed, reloading the document")
        pendingFragment = fragment
        documentLoaded = false
        runCatching { view.loadHTML(shellHtml(linkBridge), baseUrl) }
    }

    fun dispose() {
        browser?.dispose()
    }

    // --------------------------------------------------------------- the shell

    /**
     * The browser document, built once: theme colours, the feed container, the
     * bundled engine, the link bridge and the two functions the panel calls
     * into.
     */
    private fun shellHtml(linkBridge: String): String {
        val background = colorHex(JBColor.background())
        val foreground = colorHex(JBColor.foreground())
        val border = colorHex(JBColor.border())
        val muted = metaColorHex()
        val font = UIUtil.getLabelFont()
        val theme = if (JBColor.isBright()) "default" else "dark"
        return """
            <!DOCTYPE html>
            <html><head><meta charset="utf-8">
            <style>
              body { margin:0; padding:0; background:$background; color:$foreground;
                     font-family:"${font.family}", sans-serif; font-size:${font.size}px; }
              #feed { padding:8px 10px 14px 10px; }
              a { color:#4a90d9; }
              img { max-width:100%; }
              table { border-collapse:collapse; }
              th, td { border:1px solid $border; padding:4px 10px; text-align:left; vertical-align:top; }
              th { background:rgba(128,128,128,.12); }
              .mermaid { margin:10px 0; padding:10px; border:1px solid $border;
                         border-radius:6px; background:rgba(128,128,128,.08);
                         overflow-x:auto; text-align:center; }
              .mermaid:not([data-processed]) { text-align:left; white-space:pre;
                         font-family:monospace; font-size:12px; line-height:1.5; }
              .mermaid svg { max-width:100%; height:auto; }
              .muted { color:$muted; }
            </style>
            </head><body>
            <div id="feed"></div>
            <script src="mermaid.min.js"></script>
            <script>
              $linkBridge
              // Every interactive thing in the feed is an <a href="repotory:…">;
              // the click is carried to the panel, the page never navigates.
              document.addEventListener('click', function (e) {
                var a = e.target && e.target.closest ? e.target.closest('a') : null;
                if (!a) return;
                var href = a.getAttribute('href') || '';
                if (!href) return;
                e.preventDefault();
                cinderLink(href);
              });
              var mmReady = false;
              function renderDiagrams() {
                if (!window.mermaid) return;
                var nodes = [].slice.call(document.querySelectorAll('.mermaid:not([data-processed])'));
                if (!nodes.length) return;
                if (!mmReady) {
                  mermaid.initialize({ startOnLoad: false, theme: '$theme', securityLevel: 'strict' });
                  mmReady = true;
                }
                mermaid.run({ nodes: nodes }).catch(function () { /* source stays visible */ });
              }
              function cinderRender(html) {
                var stick = (window.innerHeight + window.scrollY) >= document.body.scrollHeight - 48;
                var top = window.scrollY;
                document.getElementById('feed').innerHTML = html;
                renderDiagrams();
                window.scrollTo(0, stick ? document.body.scrollHeight : top);
              }
            </script>
            </body></html>
        """.trimIndent()
    }

    /**
     * The directory the engine is served from.
     *
     * JCEF loads a file:// document, so the bundle is copied once into the
     * system temp dir — reading it from inside the plugin jar would need a
     * custom scheme for one static file.
     */
    private fun engineBaseUrl(): String {
        val dir = File(PathManager.getTempPath(), "cinder-feed").apply { mkdirs() }
        val target = File(dir, "mermaid.min.js")
        if (!target.exists() || target.length() < 100_000) {
            javaClass.classLoader.getResourceAsStream("web/mermaid.min.js")?.use { input ->
                target.outputStream().use { out -> input.copyTo(out) }
            }
        }
        return target.parentFile.toURI().toString()
    }

    /** A JS string literal, quoted for executeJavaScript. */
    private fun quote(text: String): String = com.google.gson.Gson().toJson(text)

    private fun colorHex(color: Color): String =
        String.format("#%02x%02x%02x", color.red, color.green, color.blue)
}
