package site.arcol.agynexus

import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody.Companion.toRequestBody
import org.json.JSONArray
import org.json.JSONObject
import java.net.URLEncoder
import java.util.concurrent.TimeUnit

data class HealthResult(
    val ok: Boolean,
    val rttMs: Long,
    val daemonOnline: Boolean,
    val tunnelConnected: Boolean,
    val lsHttpsPort: Int,
    val proxyGuardHealthy: Boolean,
    val activeProfileId: String,
    val activeProfileName: String,
    val accountEmail: String,
    val switchInProgress: Boolean,
    val switchStage: String,
    val switchError: String,
    val error: String = ""
)

data class AccountProfile(
    val id: String,
    val name: String,
    val email: String,
    val note: String
)

data class FsEntry(
    val name: String,
    val path: String,
    val isDir: Boolean
)

data class FsListResult(
    val path: String,
    val parent: String,
    val entries: List<FsEntry>,
    val error: String = ""
)

class NexusApiClient(private val configProvider: () -> PairingConfig) {
    private val client = OkHttpClient.Builder()
        .connectTimeout(8, TimeUnit.SECONDS)
        .readTimeout(15, TimeUnit.SECONDS)
        .build()

    private val jsonType = "application/json; charset=utf-8".toMediaType()

    private fun buildRequest(path: String): Request.Builder {
        val cfg = configProvider()
        return Request.Builder()
            .url("${cfg.normalizedUrl}$path")
            .header("X-Nexus-Token", cfg.clientToken)
            .header("Accept", "application/json")
    }

    suspend fun bootstrapAuth(): Boolean = withContext(Dispatchers.IO) {
        val cfg = configProvider()
        if (!cfg.isValid) return@withContext false
        val url = "${cfg.normalizedUrl}/_nexus/auth?json=1&token=${URLEncoder.encode(cfg.clientToken, "UTF-8")}"
        val req = Request.Builder().url(url).header("Accept", "application/json").build()
        try {
            client.newCall(req).execute().use { it.isSuccessful }
        } catch (_: Exception) {
            false
        }
    }

    suspend fun fetchHealth(): HealthResult = withContext(Dispatchers.IO) {
        val start = System.currentTimeMillis()
        try {
            val req = buildRequest("/_nexus/api/health").get().build()
            client.newCall(req).execute().use { resp ->
                val rtt = System.currentTimeMillis() - start
                val raw = resp.body?.string().orEmpty()
                if (!resp.isSuccessful) {
                    return@withContext HealthResult(
                        ok = false, rttMs = rtt, daemonOnline = false, tunnelConnected = false,
                        lsHttpsPort = 0, proxyGuardHealthy = false, activeProfileId = "",
                        activeProfileName = "", accountEmail = "", switchInProgress = false,
                        switchStage = "", switchError = "", error = "HTTP ${resp.code}"
                    )
                }
                val j = JSONObject(raw)
                val ls = j.optJSONObject("ls") ?: JSONObject()
                val tun = j.optJSONObject("tunnel") ?: JSONObject()
                val sw = j.optJSONObject("switchState") ?: JSONObject()
                HealthResult(
                    ok = j.optBoolean("ok", true),
                    rttMs = rtt,
                    daemonOnline = true,
                    tunnelConnected = tun.optBoolean("connected", true),
                    lsHttpsPort = ls.optInt("httpsPort", 0),
                    proxyGuardHealthy = j.optBoolean("proxyGuardHealthy", false),
                    activeProfileId = j.optString("activeProfileId", ""),
                    activeProfileName = j.optString("activeProfileName", ""),
                    accountEmail = ls.optString("accountEmail", ""),
                    switchInProgress = sw.optBoolean("inProgress", false),
                    switchStage = sw.optString("stage", ""),
                    switchError = sw.optString("error", "")
                )
            }
        } catch (e: Exception) {
            HealthResult(
                ok = false, rttMs = System.currentTimeMillis() - start, daemonOnline = false,
                tunnelConnected = false, lsHttpsPort = 0, proxyGuardHealthy = false,
                activeProfileId = "", activeProfileName = "", accountEmail = "",
                switchInProgress = false, switchStage = "", switchError = "",
                error = e.message ?: "network error"
            )
        }
    }

    suspend fun listAccounts(): Pair<String, List<AccountProfile>> = withContext(Dispatchers.IO) {
        try {
            val req = buildRequest("/_nexus/api/accounts").get().build()
            client.newCall(req).execute().use { resp ->
                if (!resp.isSuccessful) return@withContext "" to emptyList()
                val j = JSONObject(resp.body?.string().orEmpty())
                val activeId = j.optString("activeProfileId", "")
                val arr = j.optJSONArray("profiles") ?: JSONArray()
                val list = mutableListOf<AccountProfile>()
                for (i in 0 until arr.length()) {
                    val o = arr.getJSONObject(i)
                    list.add(
                        AccountProfile(
                            id = o.optString("id"),
                            name = o.optString("name"),
                            email = o.optString("email"),
                            note = o.optString("note")
                        )
                    )
                }
                activeId to list
            }
        } catch (_: Exception) {
            "" to emptyList()
        }
    }

    suspend fun switchAccount(profileId: String): Pair<Boolean, String> = withContext(Dispatchers.IO) {
        try {
            val body = JSONObject().put("profileId", profileId).toString().toRequestBody(jsonType)
            val req = buildRequest("/_nexus/api/accounts/switch").post(body).build()
            client.newCall(req).execute().use { resp ->
                val raw = resp.body?.string().orEmpty()
                if (resp.isSuccessful) true to "ok"
                else false to (runCatching { JSONObject(raw).optString("error") }.getOrDefault("HTTP ${resp.code}"))
            }
        } catch (e: Exception) {
            false to (e.message ?: "error")
        }
    }

    suspend fun restartAgy(): Pair<Boolean, String> = withContext(Dispatchers.IO) {
        try {
            val req = buildRequest("/_nexus/api/agy/restart").post("{}".toRequestBody(jsonType)).build()
            client.newCall(req).execute().use { resp ->
                if (resp.isSuccessful) true to "ok" else false to "HTTP ${resp.code}"
            }
        } catch (e: Exception) {
            false to (e.message ?: "error")
        }
    }

    suspend fun listDirectory(path: String): FsListResult = withContext(Dispatchers.IO) {
        try {
            val q = if (path.isBlank()) "" else "?path=${URLEncoder.encode(path, "UTF-8")}&dirsOnly=true"
            val req = buildRequest("/_nexus/api/fs/list$q").get().build()
            client.newCall(req).execute().use { resp ->
                val raw = resp.body?.string().orEmpty()
                if (!resp.isSuccessful) {
                    return@withContext FsListResult(path, "", emptyList(), "HTTP ${resp.code}")
                }
                val j = JSONObject(raw)
                val arr = j.optJSONArray("entries") ?: JSONArray()
                val out = mutableListOf<FsEntry>()
                for (i in 0 until arr.length()) {
                    val o = arr.getJSONObject(i)
                    out.add(FsEntry(o.optString("name"), o.optString("path"), o.optBoolean("isDir", true)))
                }
                FsListResult(j.optString("path", ""), j.optString("parent", ""), out)
            }
        } catch (e: Exception) {
            FsListResult(path, "", emptyList(), e.message ?: "error")
        }
    }
}
