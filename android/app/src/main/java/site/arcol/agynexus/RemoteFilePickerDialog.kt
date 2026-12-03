package site.arcol.agynexus

import android.content.Context
import android.widget.ArrayAdapter
import android.widget.LinearLayout
import android.widget.ListView
import android.widget.TextView
import com.google.android.material.dialog.MaterialAlertDialogBuilder
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.launch

class RemoteFilePickerDialog(
    private val context: Context,
    private val scope: CoroutineScope,
    private val api: NexusApiClient
) {
    fun show(onSelected: (String?) -> Unit) {
        var currentPath = ""
        var parentPath = ""
        var currentEntries = emptyList<FsEntry>()
        var settled = false

        val container = LinearLayout(context).apply {
            orientation = LinearLayout.VERTICAL
            setPadding(40, 20, 40, 12)
        }
        val pathLabel = TextView(context).apply {
            text = "此电脑 / 快捷工作区"
            textSize = 13f
            setPadding(0, 0, 0, 16)
        }
        val listView = ListView(context)
        val adapter = ArrayAdapter<String>(context, android.R.layout.simple_list_item_1, mutableListOf("加载中…"))
        listView.adapter = adapter
        container.addView(pathLabel)
        container.addView(listView, LinearLayout.LayoutParams(
            LinearLayout.LayoutParams.MATCH_PARENT,
            820
        ))

        fun loadDir(target: String) {
            adapter.clear()
            adapter.add("加载中…")
            adapter.notifyDataSetChanged()
            scope.launch {
                val res = api.listDirectory(target)
                currentPath = res.path
                parentPath = res.parent
                currentEntries = res.entries
                pathLabel.text = if (currentPath.isBlank()) "此电脑 / 快捷工作区" else currentPath
                adapter.clear()
                if (currentPath.isNotBlank()) {
                    adapter.add("⬅️ 返回上一级")
                }
                if (res.error.isNotBlank()) {
                    adapter.add("⚠️ ${res.error}")
                } else if (res.entries.isEmpty()) {
                    adapter.add("（空目录）")
                } else {
                    res.entries.forEach { adapter.add("📁 ${it.name}") }
                }
                adapter.notifyDataSetChanged()
            }
        }

        val dialog = MaterialAlertDialogBuilder(context)
            .setTitle("选择 PC 端工作区目录")
            .setView(container)
            .setPositiveButton("选择当前目录") { _, _ ->
                settled = true
                onSelected(currentPath.ifBlank { null })
            }
            .setNegativeButton("取消") { _, _ ->
                settled = true
                onSelected(null)
            }
            .setOnDismissListener {
                if (!settled) onSelected(null)
            }
            .create()

        listView.setOnItemClickListener { _, _, position, _ ->
            var idx = position
            if (currentPath.isNotBlank()) {
                if (idx == 0) {
                    loadDir(parentPath)
                    return@setOnItemClickListener
                }
                idx -= 1
            }
            if (idx in currentEntries.indices) {
                loadDir(currentEntries[idx].path)
            }
        }

        dialog.show()
        loadDir("")
    }
}
