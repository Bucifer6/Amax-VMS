package uk.co.amax.amax_vms

import android.app.Activity
import android.content.ActivityNotFoundException
import android.content.Intent
import android.net.Uri
import android.provider.DocumentsContract
import android.provider.OpenableColumns
import io.flutter.embedding.android.FlutterActivity
import io.flutter.embedding.engine.FlutterEngine
import io.flutter.plugin.common.MethodChannel
import java.io.File
import java.io.FileInputStream
import java.io.IOException
import java.io.OutputStream

/**
 * The app's window. It also saves files the app makes (report CSVs, the
 * audit log, incident reports, exported clips) through Android's own Save
 * dialog, so they go in Downloads or another folder the person picks,
 * where a file manager can open and share them. The app's own folder
 * can't be reached from outside it.
 */
class MainActivity : FlutterActivity() {
    private var pending: MethodChannel.Result? = null
    private var pendingBytes: ByteArray? = null
    private var pendingFile: File? = null

    override fun configureFlutterEngine(flutterEngine: FlutterEngine) {
        super.configureFlutterEngine(flutterEngine)
        MethodChannel(flutterEngine.dartExecutor.binaryMessenger, CHANNEL)
            .setMethodCallHandler { call, result ->
                when (call.method) {
                    "saveBytes" -> save(
                        call.argument<String>("name") ?: "file",
                        call.argument<String>("mime") ?: "application/octet-stream",
                        call.argument<ByteArray>("bytes"),
                        null,
                        result,
                    )
                    // A file too big to pass over the channel, such as an
                    // exported clip: the app made it in its cache, and the
                    // app deletes it once this answers.
                    "saveFile" -> save(
                        call.argument<String>("name") ?: "file",
                        call.argument<String>("mime") ?: "application/octet-stream",
                        null,
                        call.argument<String>("path")?.let { File(it) },
                        result,
                    )
                    else -> result.notImplemented()
                }
            }
    }

    /**
     * Asks where to save [bytes], or the [file] the app made, as [name];
     * the answer comes to onActivityResult.
     */
    private fun save(
        name: String,
        mime: String,
        bytes: ByteArray?,
        file: File?,
        result: MethodChannel.Result,
    ) {
        if (bytes == null && (file == null || !file.isFile)) {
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
        pendingFile = file
        try {
            startActivityForResult(intent, SAVE_REQUEST)
        } catch (e: ActivityNotFoundException) {
            pending = null
            pendingBytes = null
            pendingFile = null
            result.error("no_picker", "This device has no way to choose where to save files.", null)
        }
    }

    override fun onActivityResult(requestCode: Int, resultCode: Int, data: Intent?) {
        super.onActivityResult(requestCode, resultCode, data)
        if (requestCode != SAVE_REQUEST) return
        val result = pending ?: return
        val bytes = pendingBytes
        val file = pendingFile
        pending = null
        pendingBytes = null
        pendingFile = null
        val uri = data?.data
        if (resultCode != Activity.RESULT_OK || uri == null || (bytes == null && file == null)) {
            result.success(null)
            return
        }
        // A clip can be gigabytes: copy it away from the window's thread,
        // a piece at a time, and answer on that thread once done.
        Thread {
            val error = try {
                val out = contentResolver.openOutputStream(uri, "wt")
                    ?: throw IOException("The file could not be opened.")
                out.use { write(it, bytes, file) }
                null
            } catch (e: Exception) {
                // A part of a file is no evidence: don't leave it looking
                // like the whole one.
                removeQuietly(uri)
                e.message ?: "The file could not be written."
            }
            val name = if (error == null) nameOf(uri) ?: uri.toString() else null
            runOnUiThread {
                if (error == null) {
                    result.success(name)
                } else {
                    result.error("write_failed", error, null)
                }
            }
        }.start()
    }

    /** Writes [bytes], or streams [file] without holding it in memory. */
    private fun write(out: OutputStream, bytes: ByteArray?, file: File?) {
        when {
            bytes != null -> out.write(bytes)
            file != null -> FileInputStream(file).use { it.copyTo(out, COPY_BUFFER) }
        }
    }

    private fun removeQuietly(uri: Uri) {
        try {
            DocumentsContract.deleteDocument(contentResolver, uri)
        } catch (e: Exception) {
            // The picker's app may not allow it; nothing more to do.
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
        const val COPY_BUFFER = 64 * 1024
    }
}
