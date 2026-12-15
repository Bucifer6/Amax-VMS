package uk.co.amax.amax_vms

import android.app.Activity
import android.content.ActivityNotFoundException
import android.content.Intent
import android.net.Uri
import android.provider.OpenableColumns
import io.flutter.embedding.android.FlutterActivity
import io.flutter.embedding.engine.FlutterEngine
import io.flutter.plugin.common.MethodChannel
import java.io.IOException

/**
 * The app's window. It also saves files the app makes (report CSVs, the
 * audit log, incident reports) through Android's own Save dialog, so they
 * go in Downloads or another folder the person picks, where a file
 * manager can open and share them. The app's own folder can't be reached
 * from outside it.
 */
class MainActivity : FlutterActivity() {
    private var pending: MethodChannel.Result? = null
    private var pendingBytes: ByteArray? = null

    override fun configureFlutterEngine(flutterEngine: FlutterEngine) {
        super.configureFlutterEngine(flutterEngine)
        MethodChannel(flutterEngine.dartExecutor.binaryMessenger, CHANNEL)
            .setMethodCallHandler { call, result ->
                when (call.method) {
                    "saveBytes" -> save(
                        call.argument<String>("name") ?: "file",
                        call.argument<String>("mime") ?: "application/octet-stream",
                        call.argument<ByteArray>("bytes"),
                        result,
                    )
                    else -> result.notImplemented()
                }
            }
    }

    /** Asks where to save [bytes] as [name]; the answer comes to onActivityResult. */
    private fun save(name: String, mime: String, bytes: ByteArray?, result: MethodChannel.Result) {
        if (bytes == null) {
            result.error("no_file", "There is nothing to save.", null)
            return
        }
        if (pending != null) {
            result.error("busy", "Another file is waiting to be saved.", null)
            return
        }
        val intent = Intent(Intent.ACTION_CREATE_DOCUMENT).apply {
            addCategory(Intent.CATEGORY_OPENABLE)
            type = mime
            putExtra(Intent.EXTRA_TITLE, name)
        }
        pending = result
        pendingBytes = bytes
        try {
            startActivityForResult(intent, SAVE_REQUEST)
        } catch (e: ActivityNotFoundException) {
            pending = null
            pendingBytes = null
            result.error("no_picker", "This device has no way to choose where to save files.", null)
        }
    }

    override fun onActivityResult(requestCode: Int, resultCode: Int, data: Intent?) {
        super.onActivityResult(requestCode, resultCode, data)
        if (requestCode != SAVE_REQUEST) return
        val result = pending ?: return
        val bytes = pendingBytes
        pending = null
        pendingBytes = null
        val uri = data?.data
        if (resultCode != Activity.RESULT_OK || uri == null || bytes == null) {
            result.success(null)
            return
        }
        try {
            val out = contentResolver.openOutputStream(uri, "wt")
                ?: throw IOException("The file could not be opened.")
            out.use { it.write(bytes) }
            result.success(nameOf(uri) ?: uri.toString())
        } catch (e: Exception) {
            result.error("write_failed", e.message ?: "The file could not be written.", null)
        }
    }

    /** The file's name as the person's file manager shows it. */
    private fun nameOf(uri: Uri): String? = try {
        contentResolver.query(uri, arrayOf(OpenableColumns.DISPLAY_NAME), null, null, null)
            ?.use { c -> if (c.moveToFirst()) c.getString(0) else null }
    } catch (e: Exception) {
        null
    }

    private companion object {
        const val CHANNEL = "amax/file_dialog"
        const val SAVE_REQUEST = 7301
    }
}
