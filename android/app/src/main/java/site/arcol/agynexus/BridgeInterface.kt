package site.arcol.agynexus

import android.webkit.JavascriptInterface

class BridgeInterface(
    private val onOpenFolderDialog: (reqId: String, multi: Boolean) -> Unit,
    private val onNotify: (title: String, body: String) -> Unit
) {
    @JavascriptInterface
    fun openFolderDialog(reqId: String, multi: Boolean) {
        onOpenFolderDialog(reqId, multi)
    }

    @JavascriptInterface
    fun notify(title: String, body: String) {
        onNotify(title, body)
    }
}
