package com.turnvpn.app

import android.animation.ObjectAnimator
import android.animation.ValueAnimator
import android.app.Activity
import android.content.Intent
import android.content.res.ColorStateList
import android.net.VpnService
import android.os.Bundle
import android.view.View
import android.view.animation.LinearInterpolator
import android.widget.EditText
import android.widget.ImageButton
import android.widget.TextView
import android.widget.Toast
import androidx.activity.result.contract.ActivityResultContracts
import androidx.appcompat.app.AppCompatActivity
import androidx.core.content.ContextCompat
import com.google.android.material.button.MaterialButton
import com.google.android.material.button.MaterialButtonToggleGroup

// MainActivity is the per-session screen: set/refresh the VK call link + token and
// connect. Everything you set once (VPS endpoint, shared secret, server WireGuard
// key, DTLS identity, this device's key) lives in SettingsActivity (gear icon).
class MainActivity : AppCompatActivity() {

    private lateinit var link: EditText
    private lateinit var token: EditText
    private lateinit var connectBtn: MaterialButton
    private lateinit var disconnectBtn: MaterialButton
    private lateinit var modeToggle: MaterialButtonToggleGroup
    private lateinit var callFields: View
    private lateinit var subtitle: TextView
    private lateinit var exitInfo: TextView
    private var pulse: ObjectAnimator? = null
    @Volatile private var geoToken = 0

    // mode is "direct" (plain WireGuard to the VPS) or "call" (WG over TURN).
    private fun mode(): String = Prefs.of(this).getString("mode", "direct") ?: "direct"

    // VpnService.prepare consent dialog; on OK we launch the service.
    private val consent = registerForActivityResult(ActivityResultContracts.StartActivityForResult()) { res ->
        if (res.resultCode == Activity.RESULT_OK) startVpn()
    }

    // Captcha/join WebView; on success it returns the captured per-call token.
    private val capture = registerForActivityResult(ActivityResultContracts.StartActivityForResult()) { res ->
        if (res.resultCode == Activity.RESULT_OK) {
            val t = res.data?.getStringExtra(CaptchaActivity.EXTRA_TOKEN).orEmpty()
            if (t.isNotBlank()) {
                token.setText(t)
                savePrefs()
                Toast.makeText(this, "Token captured", Toast.LENGTH_SHORT).show()
            }
        }
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        setContentView(R.layout.activity_main)

        link = findViewById(R.id.link)
        token = findViewById(R.id.token)
        connectBtn = findViewById(R.id.connect)
        disconnectBtn = findViewById(R.id.disconnect)
        modeToggle = findViewById(R.id.modeToggle)
        callFields = findViewById(R.id.callFields)
        subtitle = findViewById(R.id.subtitle)
        exitInfo = findViewById(R.id.exitInfo)

        Prefs.ensureWgKeypair(this)
        loadPrefs()

        // Reflect the saved mode, then persist + re-render on toggle.
        modeToggle.check(if (mode() == "call") R.id.modeCall else R.id.modeDirect)
        applyMode(mode())
        modeToggle.addOnButtonCheckedListener { _, checkedId, isChecked ->
            if (!isChecked) return@addOnButtonCheckedListener
            val m = if (checkedId == R.id.modeCall) "call" else "direct"
            Prefs.of(this).edit().putString("mode", m).apply()
            applyMode(m)
        }

        findViewById<ImageButton>(R.id.settings).setOnClickListener {
            startActivity(Intent(this, SettingsActivity::class.java))
        }
        findViewById<MaterialButton>(R.id.getToken).setOnClickListener {
            savePrefs()
            val l = link.text.toString().trim()
            if (l.isEmpty()) {
                Toast.makeText(this, "Enter the VK call link first", Toast.LENGTH_LONG).show()
            } else {
                capture.launch(Intent(this, CaptchaActivity::class.java).putExtra(CaptchaActivity.EXTRA_LINK, l))
            }
        }
        connectBtn.setOnClickListener {
            when (VpnState.state) {
                VpnState.S.ON -> Toast.makeText(this, "Already connected", Toast.LENGTH_SHORT).show()
                VpnState.S.CONNECTING -> Toast.makeText(this, "Connecting…", Toast.LENGTH_SHORT).show()
                VpnState.S.OFF -> {
                    savePrefs()
                    if (!settingsReady()) {
                        Toast.makeText(this, "Заполни настройки (⚙): VPS, secret, server key", Toast.LENGTH_LONG).show()
                        startActivity(Intent(this, SettingsActivity::class.java))
                        return@setOnClickListener
                    }
                    val prep = VpnService.prepare(this)
                    if (prep != null) consent.launch(prep) else startVpn()
                }
            }
        }
        disconnectBtn.setOnClickListener {
            startService(Intent(this, TurnvpnService::class.java).setAction(TurnvpnService.ACTION_STOP))
        }
    }

    override fun onResume() {
        super.onResume()
        VpnState.listener = { render(it) }
        VpnState.errorListener = { msg -> Toast.makeText(this, msg, Toast.LENGTH_LONG).show() }
        render(VpnState.state)
    }

    override fun onPause() {
        super.onPause()
        VpnState.listener = null
        VpnState.errorListener = null
    }

    // applyMode shows the call-only fields and the subtitle for the active transport.
    private fun applyMode(m: String) {
        val call = m == "call"
        callFields.visibility = if (call) View.VISIBLE else View.GONE
        subtitle.text = if (call) "тоннель через TURN VK из белого списка" else "прямой WireGuard к VPS"
    }

    // settingsReady checks the one-time config (in Settings) is filled for the active
    // mode before we connect, so the user gets a clear nudge instead of an opaque
    // failure. Both modes need the WireGuard keys; direct also needs the VPS wg
    // endpoint, call also needs the DTLS peer + secret.
    private fun settingsReady(): Boolean {
        val p = Prefs.of(this)
        val haveWg = !p.getString("server_pub", "").isNullOrBlank() &&
            !p.getString("wgkey", "").isNullOrBlank()
        return if (mode() == "direct") {
            haveWg && !p.getString("wg_endpoint", "").isNullOrBlank()
        } else {
            haveWg && !p.getString("peer", "").isNullOrBlank() &&
                !p.getString("secret", "").isNullOrBlank()
        }
    }

    // render reflects the connection status in the Connect button: a calm violet
    // "Connect" when off, "Connecting…" while establishing, and a green, gently
    // pulsing "Connected" once the tunnel is up.
    private fun render(s: VpnState.S) {
        when (s) {
            VpnState.S.OFF -> {
                stopPulse()
                connectBtn.text = "Connect"
                connectBtn.backgroundTintList =
                    ColorStateList.valueOf(ContextCompat.getColor(this, R.color.accent))
                connectBtn.setTextColor(ContextCompat.getColor(this, R.color.onConnected))
                connectBtn.isEnabled = true
                disconnectBtn.isEnabled = false
                disconnectBtn.alpha = 0.4f
                hideExit()
            }
            VpnState.S.CONNECTING -> {
                stopPulse()
                connectBtn.text = "Connecting…"
                connectBtn.backgroundTintList =
                    ColorStateList.valueOf(ContextCompat.getColor(this, R.color.accent))
                connectBtn.setTextColor(ContextCompat.getColor(this, R.color.onConnected))
                connectBtn.isEnabled = true
                disconnectBtn.isEnabled = true
                disconnectBtn.alpha = 1f
                hideExit()
            }
            VpnState.S.ON -> {
                connectBtn.text = "● Connected"
                connectBtn.backgroundTintList =
                    ColorStateList.valueOf(ContextCompat.getColor(this, R.color.connected))
                connectBtn.setTextColor(ContextCompat.getColor(this, R.color.onConnected))
                connectBtn.isEnabled = true
                disconnectBtn.isEnabled = true
                disconnectBtn.alpha = 1f
                startPulse()
                showExitCountry()
            }
        }
    }

    private fun startPulse() {
        if (pulse?.isRunning == true) return
        pulse = ObjectAnimator.ofFloat(connectBtn, "alpha", 1f, 0.6f).apply {
            duration = 850
            repeatCount = ValueAnimator.INFINITE
            repeatMode = ValueAnimator.REVERSE
            interpolator = LinearInterpolator()
            start()
        }
    }

    private fun stopPulse() {
        pulse?.cancel()
        pulse = null
        connectBtn.alpha = 1f
    }

    private fun hideExit() {
        geoToken++ // invalidate any in-flight lookup
        exitInfo.visibility = View.GONE
        exitInfo.text = ""
    }

    // showExitCountry displays the exit country under the Connected button. The app
    // is kept out of the tunnel, so instead of measuring our own egress we geolocate
    // the VPS endpoint IP (which IS the exit) over the normal network.
    private fun showExitCountry() {
        exitInfo.visibility = View.VISIBLE
        exitInfo.text = "Определяю страну…"
        val token = ++geoToken
        val p = Prefs.of(this)
        val hostport = (if (mode() == "direct") p.getString("wg_endpoint", "") else p.getString("peer", "")).orEmpty()
        val host = hostport.substringBefore(":").trim()
        if (host.isBlank()) {
            exitInfo.text = "Подключено"
            return
        }
        Thread {
            val label = lookupCountry(host)
            runOnUiThread {
                if (token == geoToken && VpnState.state == VpnState.S.ON) {
                    exitInfo.text = label
                }
            }
        }.start()
    }

    // lookupCountry resolves the VPS host and asks a geo-IP service for its country,
    // returning e.g. "через 🇩🇪 Germany" (or a plain fallback on any failure).
    private fun lookupCountry(host: String): String {
        return try {
            val ip = java.net.InetAddress.getByName(host).hostAddress
            val conn = (java.net.URL("https://ipwho.is/$ip").openConnection() as java.net.HttpURLConnection).apply {
                connectTimeout = 5000
                readTimeout = 5000
            }
            val body = conn.inputStream.bufferedReader().use { it.readText() }
            conn.disconnect()
            val j = org.json.JSONObject(body)
            val country = j.optString("country", "")
            val cc = j.optString("country_code", "")
            if (country.isNotBlank()) "через ${flagEmoji(cc)} ${ruCountry(cc, country)}".trim() else "Подключено"
        } catch (e: Exception) {
            "Подключено"
        }
    }

    // ruCountry maps an ISO country code to its Russian name (common exit
    // countries), falling back to the geo service's English name.
    private val ruCountryNames = mapOf(
        "FR" to "Франция", "DE" to "Германия", "NL" to "Нидерланды", "FI" to "Финляндия",
        "SE" to "Швеция", "GB" to "Великобритания", "US" to "США", "RU" to "Россия",
        "UA" to "Украина", "PL" to "Польша", "CZ" to "Чехия", "AT" to "Австрия",
        "CH" to "Швейцария", "IT" to "Италия", "ES" to "Испания", "PT" to "Португалия",
        "RO" to "Румыния", "BG" to "Болгария", "LT" to "Литва", "LV" to "Латвия",
        "EE" to "Эстония", "NO" to "Норвегия", "DK" to "Дания", "IE" to "Ирландия",
        "BE" to "Бельгия", "HU" to "Венгрия", "GR" to "Греция", "TR" to "Турция",
        "CA" to "Канада", "JP" to "Япония", "SG" to "Сингапур", "HK" to "Гонконг",
        "AU" to "Австралия", "IN" to "Индия", "BR" to "Бразилия", "KZ" to "Казахстан",
        "AM" to "Армения", "GE" to "Грузия", "AZ" to "Азербайджан", "MD" to "Молдова",
        "BY" to "Беларусь", "RS" to "Сербия", "HR" to "Хорватия", "SI" to "Словения",
        "SK" to "Словакия", "LU" to "Люксембург", "IS" to "Исландия", "AE" to "ОАЭ",
        "IL" to "Израиль", "CN" to "Китай", "KR" to "Южная Корея", "MX" to "Мексика",
        "ZA" to "ЮАР", "CY" to "Кипр", "MT" to "Мальта",
    )

    private fun ruCountry(cc: String, fallback: String): String =
        ruCountryNames[cc.uppercase()] ?: fallback

    // flagEmoji turns a 2-letter ISO country code into its flag emoji (regional
    // indicator pair), e.g. "DE" -> 🇩🇪.
    private fun flagEmoji(cc: String): String {
        if (cc.length != 2) return ""
        val base = 0x1F1E6
        val a = base + (cc[0].uppercaseChar() - 'A')
        val b = base + (cc[1].uppercaseChar() - 'A')
        return String(Character.toChars(a)) + String(Character.toChars(b))
    }

    private fun startVpn() {
        val p = Prefs.of(this)
        val intent = Intent(this, TurnvpnService::class.java)
            .putExtra(TurnvpnService.EXTRA_MODE, mode())
            .putExtra(TurnvpnService.EXTRA_ENDPOINT, p.getString("wg_endpoint", "").orEmpty().trim())
            .putExtra(TurnvpnService.EXTRA_PEER, p.getString("peer", "").orEmpty().trim())
            .putExtra(TurnvpnService.EXTRA_SECRET, p.getString("secret", "").orEmpty().trim())
            .putExtra(TurnvpnService.EXTRA_LINK, link.text.toString().trim())
            .putExtra(TurnvpnService.EXTRA_TOKEN, token.text.toString().trim())
            .putExtra(TurnvpnService.EXTRA_WGKEY, p.getString("wgkey", "").orEmpty())
            .putExtra(TurnvpnService.EXTRA_WGSERVERPUB, p.getString("server_pub", "").orEmpty().trim())
            .putExtra(TurnvpnService.EXTRA_WGADDR, TurnvpnService.DEFAULT_WGADDR)
            .putExtra(TurnvpnService.EXTRA_IDENTITY, p.getString("identity", "").orEmpty().trim())
            .putExtra(TurnvpnService.EXTRA_TURN_SERVER, p.getString("turn_server", "").orEmpty().trim())
            .putExtra(TurnvpnService.EXTRA_TURN_USER, p.getString("turn_user", "").orEmpty().trim())
            .putExtra(TurnvpnService.EXTRA_TURN_PASS, p.getString("turn_pass", "").orEmpty().trim())
        startService(intent)
    }

    private fun loadPrefs() {
        val p = Prefs.of(this)
        link.setText(p.getString("link", ""))
        token.setText(p.getString("token", ""))
    }

    private fun savePrefs() {
        Prefs.of(this).edit()
            .putString("link", link.text.toString().trim())
            .putString("token", token.text.toString().trim())
            .apply()
    }
}
