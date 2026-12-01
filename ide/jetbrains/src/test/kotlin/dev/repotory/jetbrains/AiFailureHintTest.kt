// A failure reaches the panel as wire text, and the panel's job is to say what
// the reader can do — not to paste the provider's JSON envelope over the feed.
package dev.repotory.jetbrains

import kotlin.test.Test
import kotlin.test.assertContains
import kotlin.test.assertEquals
import kotlin.test.assertFalse

class AiFailureHintTest {

    @Test
    fun `a full connection pool is named as transient`() {
        val hint = aiFailureHint(
            """AI endpoint returned 429: {"error":{"message":"***.RateLimitError: OpenAIException - max connections reached: 666","code":"429"}}""",
        )
        assertContains(hint, "connection pool is full")
        assertContains(hint, "retry in a few seconds")
        assertFalse("error" in hint.lowercase(), "the envelope must not survive: $hint")
    }

    @Test
    fun `a spent free window says what to wait for`() {
        val hint = aiFailureHint(
            """AI endpoint returned 429: {"error":{"message":"You've reached the API rate limit for free users. Upgrade to an Agent Plan"}}""",
        )
        assertContains(hint, "free plan's window is used up")
        assertFalse("Agent Plan" in hint, "the provider's upgrade pitch is not our sentence: $hint")
    }

    @Test
    fun `an unrecognised 429 still reads as a rate limit`() {
        val hint = aiFailureHint("""AI endpoint returned 429: {"error":{"message":"slow down"}}""")
        assertContains(hint, "Rate limited (429)")
        assertFalse("\"error\"" in hint, "the envelope must not survive: $hint")
    }

    @Test
    fun `the probe's own 429 wording is recognised too`() {
        val hint = aiFailureHint(
            """rate limited by the endpoint (429) after 4 attempts — the provider's quota is exhausted, not a config error: {"error":{"message":"max connections reached: 666"}}""",
        )
        assertContains(hint, "connection pool is full")
        assertFalse("666" in hint, "the raw body is not the message: $hint")
    }

    @Test
    fun `other statuses keep the sentence they came with`() {
        assertEquals(
            """AI endpoint returned 500: {"error":"boom"}""",
            aiFailureHint("""AI endpoint returned 500: {"error":"boom"}"""),
        )
    }

    @Test
    fun `a 404 still names the base-URL cause`() {
        assertContains(aiFailureHint("AI endpoint returned 404: not found"), "Base URL")
    }
}
