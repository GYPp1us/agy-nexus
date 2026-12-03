package site.arcol.agynexus

import android.Manifest
import android.annotation.SuppressLint
import android.app.NotificationChannel
import android.app.NotificationManager
import android.content.ClipData
import android.content.ClipboardManager
import android.content.Context
import android.content.pm.PackageManager
import android.graphics.Color
import android.graphics.drawable.GradientDrawable
import android.os.Build
import android.os.Bundle
import android.view.Gravity
import android.view.MotionEvent
import android.view.View
import android.view.ViewGroup
import android.webkit.CookieManager
import android.webkit.WebChromeClient
import android.webkit.WebResourceRequest
import android.webkit.WebSettings
import android.webkit.WebView
import android.webkit.WebViewClient
import android.widget.Button
import android.widget.EditText
import android.widget.FrameLayout
import android.widget.LinearLayout
import android.widget.ScrollView
import android.widget.TextView
import android.widget.Toast
import androidx.appcompat.app.AppCompatActivity
import androidx.core.app.ActivityCompat
import androidx.core.app.NotificationCompat
import androidx.core.app.NotificationManagerCompat
import androidx.core.content.ContextCompat
import com.google.android.material.bottomsheet.BottomSheetDialog
import com.google.android.material.dialog.MaterialAlertDialogBuilder
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.delay
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
import org.json.JSONArray
import org.json.JSONObject
import java.net.URLEncoder
import kotlin.math.abs

class MainActivity : AppCompatActivity() {

    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.Main)
    private lateinit var prefs: PrefsStore
    private lateinit var api: NexusApiClient
    private lateinit var webView: WebView
    private lateinit var pillButton: TextView
    private var bridgeScript: String = ""
    private var heartbeatJob: Job? = null
    private var lastHealth: HealthResult? = null

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        prefs = PrefsStore(this)
        api = NexusApiClient { prefs.load() }
        bridgeScript = assets.open("bridge.js").bufferedReader().use { it.readText() }

        createNotificationChannel()
        requestNotificationPermissionIfNeeded()
        setupRootUI()

        val cfg = prefs.load()
        if (cfg.isValid) {
            connectAndLoad(cfg)
        } else {
            showPairingDialog(firstRun = true)
        }
        startHeartbeatLoop()
    }

    override fun onDestroy() {
        super.onDestroy()
        heartbeatJob?.cancel()
        scope.cancel()
        webView.destroy()
    }

    @SuppressLint("SetJavaScriptEnabled", "ClickableViewAccessibility")
    private fun setupRootUI() {
        val root = FrameLayout(this).apply {
            setBackgroundColor(Color.parseColor("#0F1115"))
        }

        webView = WebView(this).apply {
            layoutParams = FrameLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT,
                ViewGroup.LayoutParams.MATCH_PARENT
            )
            settings.javaScriptEnabled = true
            settings.domStorageEnabled = true
            settings.databaseEnabled = true
            settings.cacheMode = WebSettings.LOAD_DEFAULT
            settings.useWideViewPort = true
            settings.loadWithOverviewMode = true
            settings.mediaPlaybackRequiresUserGesture = false
            settings.mixedContentMode = WebSettings.MIXED_CONTENT_COMPATIBILITY_MODE
            // Keep desktop-friendly UA hint while staying Chromium-compatible
            settings.userAgentString = settings.userAgentString.replace("Mobile", "")

            addJavascriptInterface(
                BridgeInterface(
                    onOpenFolderDialog = { reqId, multi ->
                        runOnUiThread {
                            RemoteFilePickerDialog(this@MainActivity, scope, api).show { selected ->
                                val payload = when {
                                    selected == null -> "null"
                                    multi -> JSONArray().put(selected).toString()
                                    else -> JSONObject.quote(selected)
                                }
                                webView.evaluateJavascript(
                                    "window.__agyNexusResolveDialog(${JSONObject.quote(reqId)}, ${JSONObject.quote(payload)});",
                                    null
                                )
                            }
                        }
                    },
                    onNotify = { title, body ->
                        runOnUiThread { sendLocalNotification(title, body) }
                    }
                ),
                "__AgyNexusAndroid"
            )

            webChromeClient = WebChromeClient()
            webViewClient = object : WebViewClient() {
                override fun onPageStarted(view: WebView?, url: String?, favicon: android.graphics.Bitmap?) {
                    super.onPageStarted(view, url, favicon)
                    view?.evaluateJavascript(bridgeScript, null)
                }

                override fun onPageFinished(view: WebView?, url: String?) {
                    super.onPageFinished(view, url)
                    view?.evaluateJavascript(bridgeScript, null)
                }

                override fun shouldOverrideUrlLoading(view: WebView?, request: WebResourceRequest?): Boolean {
                    return false
                }
            }
        }

        val cm = CookieManager.getInstance()
        cm.setAcceptCookie(true)
        cm.setAcceptThirdPartyCookies(webView, true)

        pillButton = TextView(this).apply {
            text = "● Nexus"
            textSize = 12f
            setTextColor(Color.WHITE)
            setPadding(28, 16, 28, 16)
            background = GradientDrawable().apply {
                setColor(Color.parseColor("#CC181C24"))
                cornerRadius = 48f
                setStroke(2, Color.parseColor("#443B82F6"))
            }
            elevation = 12f
        }

        val pillParams = FrameLayout.LayoutParams(
            ViewGroup.LayoutParams.WRAP_CONTENT,
            ViewGroup.LayoutParams.WRAP_CONTENT
        ).apply {
            gravity = Gravity.TOP or Gravity.END
            topMargin = 28
            marginEnd = 24
        }

        // Draggable floating capsule (tap opens control sheet, drag moves freely)
        var dX = 0f
        var dY = 0f
        var startX = 0f
        var startY = 0f
        var moved = false
        pillButton.setOnTouchListener { v, event ->
            when (event.actionMasked) {
                MotionEvent.ACTION_DOWN -> {
                    dX = v.x - event.rawX
                    dY = v.y - event.rawY
                    startX = event.rawX
                    startY = event.rawY
                    moved = false
                    true
                }
                MotionEvent.ACTION_MOVE -> {
                    if (abs(event.rawX - startX) > 12 || abs(event.rawY - startY) > 12) {
                        moved = true
                    }
                    if (moved) {
                        v.x = (event.rawX + dX).coerceIn(0f, (root.width - v.width).toFloat().coerceAtLeast(0f))
                        v.y = (event.rawY + dY).coerceIn(0f, (root.height - v.height).toFloat().coerceAtLeast(0f))
                    }
                    true
                }
                MotionEvent.ACTION_UP -> {
                    if (!moved) {
                        showControlDrawer()
                    }
                    true
                }
                else -> false
            }
        }

        root.addView(webView)
        root.addView(pillButton, pillParams)
        setContentView(root)
    }

    private fun connectAndLoad(cfg: PairingConfig) {
        val authUrl = "${cfg.normalizedUrl}/_nexus/auth?token=${URLEncoder.encode(cfg.clientToken, "UTF-8")}"
        webView.loadUrl(authUrl)
    }

    private fun startHeartbeatLoop() {
        heartbeatJob?.cancel()
        heartbeatJob = scope.launch {
            while (isActive) {
                val cfg = prefs.load()
                if (cfg.isValid) {
                    val h = api.fetchHealth()
                    lastHealth = h
                    updatePill(h)
                } else {
                    pillButton.text = "● 未配对"
                }
                delay(12_000)
            }
        }
    }

    private fun updatePill(h: HealthResult) {
        val label = when {
            !h.daemonOnline -> "🔴 离线"
            h.switchInProgress -> "🟡 切号中(${h.switchStage})"
            h.lsHttpsPort <= 0 -> "🟡 等待AGY"
            else -> {
                val acc = h.activeProfileName.ifBlank { h.accountEmail.substringBefore("@") }.ifBlank { "在线" }
                "🟢 $acc · ${h.rttMs}ms"
            }
        }
        pillButton.text = label
    }

    private fun showControlDrawer() {
        val sheet = BottomSheetDialog(this)
        val scroll = ScrollView(this)
        val box = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            setPadding(44, 36, 44, 48)
        }

        val title = TextView(this).apply {
            text = "AGY Nexus 快捷控制"
            textSize = 18f
            setPadding(0, 0, 0, 12)
        }
        val statusText = TextView(this).apply {
            text = "正在获取实时状态…"
            textSize = 13f
            setPadding(0, 0, 0, 20)
        }
        val accountsContainer = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
        }

        box.addView(title)
        box.addView(statusText)
        box.addView(TextView(this).apply {
            text = "一键切换账号"
            textSize = 14f
            setPadding(0, 8, 0, 12)
        })
        box.addView(accountsContainer)

        val actionsRow = LinearLayout(this).apply {
            orientation = LinearLayout.HORIZONTAL
            setPadding(0, 24, 0, 0)
        }

        fun addActionButton(label: String, onClick: () -> Unit) {
            val btn = Button(this).apply {
                text = label
                textSize = 12f
                setOnClickListener { onClick() }
            }
            actionsRow.addView(btn, LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f).apply {
                marginEnd = 12
            })
        }

        addActionButton("刷新页面") {
            sheet.dismiss()
            webView.reload()
        }
        addActionButton("代理重启AGY") {
            scope.launch {
                val (ok, msg) = api.restartAgy()
                Toast.makeText(this@MainActivity, if (ok) "正在通过代理重启 AGY…" else "失败: $msg", Toast.LENGTH_SHORT).show()
                if (ok) {
                    sheet.dismiss()
                    waitForReadyAndReload()
                }
            }
        }
        addActionButton("配对设置") {
            sheet.dismiss()
            showPairingDialog(firstRun = false)
        }

        box.addView(actionsRow)

        val extraRow = LinearLayout(this).apply {
            orientation = LinearLayout.HORIZONTAL
            setPadding(0, 12, 0, 0)
        }
        extraRow.addView(Button(this).apply {
            text = "浏览 PC 目录"
            textSize = 12f
            setOnClickListener {
                sheet.dismiss()
                RemoteFilePickerDialog(this@MainActivity, scope, api).show { path ->
                    if (!path.isNullOrBlank()) {
                        val cm = getSystemService(Context.CLIPBOARD_SERVICE) as ClipboardManager
                        cm.setPrimaryClip(ClipData.newPlainText("path", path))
                        Toast.makeText(this@MainActivity, "已复制路径: $path", Toast.LENGTH_LONG).show()
                    }
                }
            }
        }, LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f).apply { marginEnd = 12 })

        extraRow.addView(Button(this).apply {
            text = "清缓存重连"
            textSize = 12f
            setOnClickListener {
                sheet.dismiss()
                webView.clearCache(true)
                connectAndLoad(prefs.load())
            }
        }, LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f))
        box.addView(extraRow)

        scroll.addView(box)
        sheet.setContentView(scroll)
        sheet.show()

        scope.launch {
            val h = api.fetchHealth()
            lastHealth = h
            updatePill(h)
            statusText.text = if (h.daemonOnline) {
                "PC 在线 · RTT ${h.rttMs}ms · LS 端口: ${if (h.lsHttpsPort > 0) h.lsHttpsPort else "等待中"} · 代理7891: ${if (h.proxyGuardHealthy) "正常" else "异常"}"
            } else {
                "无法连接 PC 守护进程 (${h.error})"
            }

            val (activeId, profiles) = api.listAccounts()
            accountsContainer.removeAllViews()
            if (profiles.isEmpty()) {
                accountsContainer.addView(TextView(this@MainActivity).apply {
                    text = "暂无已保存账号，请在 AGY 左侧边栏的「AGY Nexus」面板录入快照。"
                    textSize = 12f
                })
            } else {
                profiles.forEach { p ->
                    val isActive = p.id == activeId
                    val btn = Button(this@MainActivity).apply {
                        text = buildString {
                            append(if (isActive) "✅ " else "🔄 ")
                            append(p.name)
                            if (p.email.isNotBlank()) append(" (${p.email})")
                            if (p.note.isNotBlank()) append(" · ${p.note}")
                        }
                        isAllCaps = false
                        setOnClickListener {
                            scope.launch {
                                val (ok, msg) = api.switchAccount(p.id)
                                if (ok) {
                                    Toast.makeText(this@MainActivity, "正在切换到 ${p.name}…", Toast.LENGTH_SHORT).show()
                                    sheet.dismiss()
                                    waitForReadyAndReload()
                                } else {
                                    Toast.makeText(this@MainActivity, "切换失败: $msg", Toast.LENGTH_LONG).show()
                                }
                            }
                        }
                    }
                    accountsContainer.addView(btn, LinearLayout.LayoutParams(
                        ViewGroup.LayoutParams.MATCH_PARENT,
                        ViewGroup.LayoutParams.WRAP_CONTENT
                    ).apply { bottomMargin = 10 })
                }
            }
        }
    }

    private fun waitForReadyAndReload() {
        scope.launch {
            pillButton.text = "🟡 切号重启中…"
            delay(2500)
            repeat(25) {
                val h = api.fetchHealth()
                updatePill(h)
                if (h.daemonOnline && !h.switchInProgress && h.lsHttpsPort > 0) {
                    Toast.makeText(this@MainActivity, "账号已就绪，自动刷新会话", Toast.LENGTH_SHORT).show()
                    connectAndLoad(prefs.load())
                    return@launch
                }
                delay(2000)
            }
            Toast.makeText(this@MainActivity, "等待超时，请点击胶囊手动刷新", Toast.LENGTH_LONG).show()
        }
    }

    private fun showPairingDialog(firstRun: Boolean) {
        val current = prefs.load()
        val container = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            setPadding(48, 24, 48, 12)
        }
        val urlInput = EditText(this).apply {
            hint = "转发地址，例如 https://hz.arcol.site"
            setText(current.serverUrl)
        }
        val tokenInput = EditText(this).apply {
            hint = "Client Token"
            setText(current.clientToken)
        }
        val pasteBtn = Button(this).apply {
            text = "从剪贴板粘贴配对 JSON"
            setOnClickListener {
                val cm = getSystemService(Context.CLIPBOARD_SERVICE) as ClipboardManager
                val clip = cm.primaryClip?.getItemAt(0)?.text?.toString()?.trim().orEmpty()
                try {
                    val j = JSONObject(clip)
                    val u = j.optString("serverUrl")
                    val t = j.optString("clientToken")
                    if (u.isNotBlank()) urlInput.setText(u)
                    if (t.isNotBlank()) tokenInput.setText(t)
                    Toast.makeText(this@MainActivity, "已解析配对配置", Toast.LENGTH_SHORT).show()
                } catch (_: Exception) {
                    Toast.makeText(this@MainActivity, "剪贴板不是有效的配对 JSON", Toast.LENGTH_SHORT).show()
                }
            }
        }

        container.addView(pasteBtn)
        container.addView(urlInput)
        container.addView(tokenInput)

        val builder = MaterialAlertDialogBuilder(this)
            .setTitle("绑定 AGY Nexus 转发节点")
            .setView(container)
            .setCancelable(!firstRun)
            .setPositiveButton("保存并连接") { _, _ ->
                val u = urlInput.text.toString().trim()
                val t = tokenInput.text.toString().trim()
                prefs.save(u, t)
                val cfg = prefs.load()
                if (cfg.isValid) {
                    connectAndLoad(cfg)
                } else {
                    Toast.makeText(this, "地址和 Token 不能为空", Toast.LENGTH_SHORT).show()
                    showPairingDialog(firstRun)
                }
            }
        if (!firstRun) {
            builder.setNegativeButton("取消", null)
        }
        builder.show()
    }

    private fun createNotificationChannel() {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
            val ch = NotificationChannel(
                "agy_nexus_alerts",
                "Antigravity 任务提醒",
                NotificationManager.IMPORTANCE_DEFAULT
            )
            getSystemService(NotificationManager::class.java)?.createNotificationChannel(ch)
        }
    }

    private fun requestNotificationPermissionIfNeeded() {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) {
            if (ContextCompat.checkSelfPermission(this, Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED) {
                ActivityCompat.requestPermissions(this, arrayOf(Manifest.permission.POST_NOTIFICATIONS), 1001)
            }
        }
    }

    @SuppressLint("MissingPermission")
    private fun sendLocalNotification(title: String, body: String) {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU &&
            ContextCompat.checkSelfPermission(this, Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED
        ) {
            return
        }
        val notif = NotificationCompat.Builder(this, "agy_nexus_alerts")
            .setSmallIcon(android.R.drawable.ic_dialog_info)
            .setContentTitle(title)
            .setContentText(body)
            .setAutoCancel(true)
            .build()
        NotificationManagerCompat.from(this).notify((System.currentTimeMillis() % 100000).toInt(), notif)
    }

    @Deprecated("Deprecated in Java")
    override fun onBackPressed() {
        if (this::webView.isInitialized && webView.canGoBack()) {
            webView.goBack()
        } else {
            super.onBackPressed()
        }
    }
}
