package us.lastra.chit

import android.content.Context
import android.content.Intent
import android.content.pm.ShortcutInfo
import android.content.pm.ShortcutManager
import android.graphics.Bitmap
import android.graphics.Canvas
import android.graphics.drawable.Icon
import android.net.Uri
import android.os.Build

/**
 * A note pinned to the home screen ("Add to home screen" in the note's
 * menu): a shortcut that opens chit://app/note/<id>, named by the note's
 * title, its icon the note's color with a mark for its kind. Dart keeps
 * them current as notes are renamed, recolored, or go.
 */
object NoteShortcuts {
    data class Spec(val note: String, val title: String, val background: Int, val glyph: Int, val kind: String) {
        val id get() = "note-$note"

        companion object {
            fun of(args: Any?): Spec {
                val m = args as Map<*, *>
                return Spec(
                    note = m["note"] as String,
                    title = (m["title"] as String).ifBlank { "Note" },
                    background = (m["background"] as Number).toInt(),
                    glyph = (m["glyph"] as Number).toInt(),
                    kind = m["kind"] as? String ?: "note",
                )
            }
        }
    }

    fun canPin(context: Context): Boolean =
        Build.VERSION.SDK_INT >= Build.VERSION_CODES.O &&
            context.getSystemService(ShortcutManager::class.java)?.isRequestPinShortcutSupported == true

    /** Asks the launcher to pin [spec]; it shows its own confirmation. */
    fun pin(context: Context, spec: Spec): Boolean {
        if (!canPin(context)) return false
        val manager = context.getSystemService(ShortcutManager::class.java) ?: return false
        return manager.requestPinShortcut(info(context, spec), null)
    }

    /** The notes pinned now, by note id. */
    fun pinned(context: Context): List<String> {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.O) return emptyList()
        val manager = context.getSystemService(ShortcutManager::class.java) ?: return emptyList()
        return manager.pinnedShortcuts.map { it.id }.filter { it.startsWith("note-") }.map { it.removePrefix("note-") }
    }

    fun update(context: Context, specs: List<Spec>) {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.O || specs.isEmpty()) return
        val manager = context.getSystemService(ShortcutManager::class.java) ?: return
        // a note that came back (restored from the trash) works again
        manager.enableShortcuts(specs.map { it.id })
        manager.updateShortcuts(specs.map { info(context, it) })
    }

    fun disable(context: Context, notes: List<String>, message: String) {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.O || notes.isEmpty()) return
        val manager = context.getSystemService(ShortcutManager::class.java) ?: return
        manager.disableShortcuts(notes.map { "note-$it" }, message)
    }

    private fun info(context: Context, spec: Spec): ShortcutInfo {
        val intent = Intent(Intent.ACTION_VIEW, Uri.parse("chit://app/note/${spec.note}"))
            .setClass(context, MainActivity::class.java)
        return ShortcutInfo.Builder(context, spec.id)
            .setShortLabel(spec.title.take(24))
            .setLongLabel(spec.title.take(48))
            .setIcon(icon(context, spec))
            .setIntent(intent)
            .build()
    }

    /** The note's color, its kind's mark in the middle (an adaptive icon:
     *  108dp, the mark within the 66dp the launcher always shows). */
    private fun icon(context: Context, spec: Spec): Icon {
        val px = (108 * context.resources.displayMetrics.density).toInt()
        val bitmap = Bitmap.createBitmap(px, px, Bitmap.Config.ARGB_8888)
        val canvas = Canvas(bitmap)
        canvas.drawColor(spec.background)
        val glyph = when (spec.kind) {
            "list" -> R.drawable.shortcut_glyph_list
            "drawing" -> R.drawable.shortcut_glyph_drawing
            else -> R.drawable.shortcut_glyph_note
        }
        context.getDrawable(glyph)?.mutate()?.let {
            it.setTint(spec.glyph)
            it.setBounds(0, 0, px, px)
            it.draw(canvas)
        }
        return Icon.createWithAdaptiveBitmap(bitmap)
    }
}
