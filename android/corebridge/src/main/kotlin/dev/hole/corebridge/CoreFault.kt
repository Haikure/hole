package dev.hole.corebridge

import org.json.JSONObject

/** Presentation is supplied by the shared core; code and message stay intact for diagnostics. */
data class CoreFault(
    val code: String = "",
    val message: String = "",
    val title: String = "",
    val hint: String = "",
    val severity: String = "error",
) {
    fun description(): String = listOf(title, hint).filter { it.isNotBlank() }.distinct().joinToString("\n")
        .ifBlank { message.ifBlank { code } }

    companion object {
        fun fromJson(json: JSONObject?): CoreFault? = json?.let {
            CoreFault(it.optString("code"), it.optString("message"), it.optString("title"),
                it.optString("hint"), it.optString("severity", "error"))
        }

        fun fromException(failure: Throwable): CoreFault? = runCatching {
            val json = JSONObject(failure.message.orEmpty())
            if (!json.has("code") || !json.has("message")) null else fromJson(json)
        }.getOrNull()
    }
}
