@file:Suppress("DEPRECATION") // security-crypto is deprecated without a replacement library.

package app.handoff

import android.content.Context
import android.content.SharedPreferences
import androidx.core.content.edit
import androidx.security.crypto.EncryptedSharedPreferences
import androidx.security.crypto.MasterKey

private const val FILE = "handoff_session"

/** Persists who is signed in, and where, in encrypted preferences. */
class Session(context: Context) {
    // Preferences restored onto a new device have lost their Keystore key and can't be opened: start over.
    private val prefs: SharedPreferences = try {
        open(context)
    } catch (_: Exception) {
        context.deleteSharedPreferences(FILE)
        open(context)
    }

    private fun open(context: Context) = EncryptedSharedPreferences.create(
        context,
        FILE,
        MasterKey.Builder(context).setKeyScheme(MasterKey.KeyScheme.AES256_GCM).build(),
        EncryptedSharedPreferences.PrefKeyEncryptionScheme.AES256_SIV,
        EncryptedSharedPreferences.PrefValueEncryptionScheme.AES256_GCM,
    )

    private fun text(key: String) = prefs.getString(key, null)
    private fun set(key: String, v: String?) = prefs.edit { putString(key, v) }

    var host: String?
        get() = text("host")
        set(v) = set("host", v)

    var cookie: String?
        get() = text("cookie")
        set(v) = set("cookie", v)

    /** The device token push was last registered with, to take back on sign-out. */
    var pushToken: String?
        get() = text("push_token")
        set(v) = set("push_token", v)

    /** Kept so the app opens without a connection. */
    var member: Member?
        get() = text("member")?.let { runCatching { json.decodeFromString<Member>(it) }.getOrNull() }
        set(v) = set("member", v?.let { json.encodeToString(Member.serializer(), it) })

    var orgName: String
        get() = text("org").orEmpty()
        set(v) = set("org", v)

    /** Signing out keeps the workspace's address, to sign in to it again. */
    fun signOut() = prefs.edit { listOf("cookie", "push_token", "member", "org").forEach(::remove) }
}

/** "acme.handoff.app" / "handoff.localhost:8080" / "https://x/" → a base URL we can call. */
fun normalizeHost(input: String): String {
    var h = input.trim().removeSuffix("/")
    if (!h.contains("://")) h = "https://$h"
    return h
}

/** Extracts the token from a pasted /auth/verify?token=… link (or accepts the bare token). */
fun linkToken(input: String): String? {
    val s = input.trim()
    if (s.isEmpty()) return null
    val m = Regex("[?&]token=([^&\\s]+)").find(s)
    if (m != null) return m.groupValues[1]
    return if (s.matches(Regex("[A-Za-z0-9_-]+"))) s else null
}
