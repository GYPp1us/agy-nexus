package site.arcol.agynexus

import android.content.Context

data class PairingConfig(
    val serverUrl: String,
    val clientToken: String
) {
    val isValid: Boolean
        get() = serverUrl.startsWith("http") && clientToken.isNotBlank()

    val normalizedUrl: String
        get() = serverUrl.trim().trimEnd('/')
}

class PrefsStore(context: Context) {
    private val prefs = context.getSharedPreferences("agy_nexus_prefs", Context.MODE_PRIVATE)

    fun load(): PairingConfig {
        return PairingConfig(
            serverUrl = prefs.getString("server_url", "https://hz.arcol.site") ?: "https://hz.arcol.site",
            clientToken = prefs.getString("client_token", "") ?: ""
        )
    }

    fun save(serverUrl: String, clientToken: String) {
        prefs.edit()
            .putString("server_url", serverUrl.trim().trimEnd('/'))
            .putString("client_token", clientToken.trim())
            .apply()
    }
}
