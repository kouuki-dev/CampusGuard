package sztu.campusguard

import android.content.Context
import android.security.keystore.KeyGenParameterSpec
import android.security.keystore.KeyProperties
import android.util.Base64
import java.nio.charset.StandardCharsets
import java.security.KeyStore
import javax.crypto.Cipher
import javax.crypto.KeyGenerator
import javax.crypto.SecretKey
import javax.crypto.spec.GCMParameterSpec

/**
 * AES/GCM credentials sealed with an Android Keystore key.
 * Ciphertext is stored in private SharedPreferences; plaintext never is.
 */
class CredentialStore(context: Context) {
    private val prefs = context.applicationContext.getSharedPreferences(PREFS, Context.MODE_PRIVATE)

    data class Config(
        val username: String,
        val password: String,
        val ssid: String,
        val autoGuard: Boolean
    )

    fun save(config: Config) {
        val payload = listOf(
            config.username,
            config.password,
            config.ssid,
            if (config.autoGuard) "1" else "0"
        ).joinToString("\n")
        val blob = encrypt(payload.toByteArray(StandardCharsets.UTF_8))
        prefs.edit().putString(KEY_BLOB, blob).apply()
    }

    fun load(): Config? {
        val blob = prefs.getString(KEY_BLOB, null) ?: return null
        return try {
            val plain = String(decrypt(blob), StandardCharsets.UTF_8)
            val parts = plain.split("\n")
            if (parts.size < 4) return null
            Config(parts[0], parts[1], parts[2], parts[3] == "1")
        } catch (_: Exception) {
            null
        }
    }

    fun clear() {
        prefs.edit().clear().apply()
    }

    fun hasSaved(): Boolean = prefs.contains(KEY_BLOB)

    private fun encrypt(plain: ByteArray): String {
        val cipher = Cipher.getInstance(TRANSFORMATION)
        cipher.init(Cipher.ENCRYPT_MODE, getOrCreateKey())
        val iv = cipher.iv
        val encrypted = cipher.doFinal(plain)
        val packed = ByteArray(1 + iv.size + encrypted.size)
        packed[0] = iv.size.toByte()
        System.arraycopy(iv, 0, packed, 1, iv.size)
        System.arraycopy(encrypted, 0, packed, 1 + iv.size, encrypted.size)
        return Base64.encodeToString(packed, Base64.NO_WRAP)
    }

    private fun decrypt(blob: String): ByteArray {
        val packed = Base64.decode(blob, Base64.NO_WRAP)
        val ivLen = packed[0].toInt() and 0xff
        val iv = packed.copyOfRange(1, 1 + ivLen)
        val encrypted = packed.copyOfRange(1 + ivLen, packed.size)
        val cipher = Cipher.getInstance(TRANSFORMATION)
        cipher.init(Cipher.DECRYPT_MODE, getOrCreateKey(), GCMParameterSpec(128, iv))
        return cipher.doFinal(encrypted)
    }

    private fun getOrCreateKey(): SecretKey {
        val ks = KeyStore.getInstance(ANDROID_KEYSTORE).apply { load(null) }
        val existing = ks.getKey(KEY_ALIAS, null) as? SecretKey
        if (existing != null) return existing
        val gen = KeyGenerator.getInstance(KeyProperties.KEY_ALGORITHM_AES, ANDROID_KEYSTORE)
        gen.init(
            KeyGenParameterSpec.Builder(
                KEY_ALIAS,
                KeyProperties.PURPOSE_ENCRYPT or KeyProperties.PURPOSE_DECRYPT
            )
                .setBlockModes(KeyProperties.BLOCK_MODE_GCM)
                .setEncryptionPaddings(KeyProperties.ENCRYPTION_PADDING_NONE)
                .setKeySize(256)
                .build()
        )
        return gen.generateKey()
    }

    companion object {
        private const val PREFS = "campusguard_sealed"
        private const val KEY_BLOB = "cred"
        private const val ANDROID_KEYSTORE = "AndroidKeyStore"
        private const val KEY_ALIAS = "campusguard_aes_gcm"
        private const val TRANSFORMATION = "AES/GCM/NoPadding"
    }
}
