package com.turnvpn.app

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.content.Intent
import android.net.VpnService
import android.os.Build
import android.os.ParcelFileDescriptor
import android.util.Log
import androidx.core.app.NotificationCompat
import com.turnvpn.turnvpn.Turnvpn

// TurnvpnService establishes a VPN tun interface and hands its file descriptor to the
// Go core, which runs a WireGuard device on it over the turnvpn transport
// (TURN + PSK-DTLS) to the VPS exit. WireGuard routes the whole device (TCP, UDP,
// QUIC); DNS resolves at the exit.
class TurnvpnService : VpnService() {

    private var tun: ParcelFileDescriptor? = null

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        if (intent?.action == ACTION_STOP) {
            stopVpn()
            return START_NOT_STICKY
        }
        if (intent == null) {
            stopSelf()
            return START_NOT_STICKY
        }
        startForegroundNotif()
        VpnState.set(VpnState.S.CONNECTING)
        Thread { startVpn(intent) }.start()
        return START_STICKY
    }

    private fun startVpn(intent: Intent) {
        var goFd = -1
        try {
            val mode = intent.getStringExtra(EXTRA_MODE)?.ifBlank { null } ?: "direct"
            val wgAddr = intent.getStringExtra(EXTRA_WGADDR)?.ifBlank { null } ?: DEFAULT_WGADDR
            // Direct WireGuard has no encapsulation, so it keeps a normal MTU; in call
            // mode WireGuard rides inside DTLS inside a TURN datagram, so the inner MTU
            // is kept small to leave room for all of it.
            val mtu = if (mode == "call") 1280 else 1420
            val builder = Builder()
                .setSession("turnvpn")
                .setMtu(mtu)
                .addAddress(wgAddr, 32)
                // IPv6 leak guard: capture all IPv6 into the tunnel too. The exit is
                // IPv4-only, so these are dropped at the server (the peer's allowed-ips
                // are IPv4) and apps fall back to IPv4 — but the real IPv6 address
                // never leaks to the open internet.
                .addAddress("fd00:6969:6969::2", 128)
                .addRoute("0.0.0.0", 0)
                .addRoute("::", 0)
            // DNS: user-configured (comma-separated) or 1.1.1.1 by default. Queries
            // resolve through the tunnel, so no DNS leak; a configurable resolver
            // helps when 1.1.1.1 is throttled/blocked.
            val dnsList = Prefs.of(this).getString("dns", "").orEmpty()
                .split(",").map { it.trim() }.filter { it.isNotEmpty() }
                .ifEmpty { listOf("1.1.1.1") }
            for (d in dnsList) {
                try {
                    builder.addDnsServer(d)
                } catch (_: Exception) {
                    // invalid address — skip it
                }
            }
            // Keep this app out of the tunnel so control/credential traffic (and
            // loops) don't go through it.
            try {
                builder.addDisallowedApplication(packageName)
            } catch (_: Exception) {
            }
            // Split tunnel: apps the user chose to keep off the VPN (e.g. Russian
            // apps that only work from a local IP) egress normally even while the
            // tunnel is up.
            for (pkg in Prefs.of(this).getStringSet("bypass_apps", emptySet()).orEmpty()) {
                try {
                    builder.addDisallowedApplication(pkg)
                } catch (_: Exception) {
                    // app not installed anymore — skip
                }
            }

            val pfd = builder.establish() ?: throw IllegalStateException("establish() returned null")
            tun = pfd
            // Hand Go an independent dup of the tun fd. Passing pfd.fd directly makes
            // both the ParcelFileDescriptor and tun2socks claim ownership of the same
            // fd, and Android's fdsan then aborts the whole process (on connect and on
            // disconnect). A dup is a separate fd on the same tun: Go closes its fd, we
            // close ours — no ownership clash.
            goFd = pfd.dup().detachFd()

            if (mode == "direct") {
                Turnvpn.startDirect(
                    goFd.toLong(),
                    mtu.toLong(),
                    intent.getStringExtra(EXTRA_ENDPOINT) ?: "",
                    intent.getStringExtra(EXTRA_WGKEY) ?: "",
                    intent.getStringExtra(EXTRA_WGSERVERPUB) ?: "",
                    wgAddr,
                )
            } else {
                val turnServer = intent.getStringExtra(EXTRA_TURN_SERVER) ?: ""
                if (turnServer.isNotBlank()) {
                    Turnvpn.startWithTURN(
                        goFd.toLong(),
                        mtu.toLong(),
                        intent.getStringExtra(EXTRA_PEER) ?: "",
                        intent.getStringExtra(EXTRA_SECRET) ?: "",
                        turnServer,
                        intent.getStringExtra(EXTRA_TURN_USER) ?: "",
                        intent.getStringExtra(EXTRA_TURN_PASS) ?: "",
                        intent.getStringExtra(EXTRA_WGKEY) ?: "",
                        intent.getStringExtra(EXTRA_WGSERVERPUB) ?: "",
                        wgAddr,
                        intent.getStringExtra(EXTRA_IDENTITY) ?: "",
                    )
                } else {
                    Turnvpn.start(
                        goFd.toLong(),
                        mtu.toLong(),
                        intent.getStringExtra(EXTRA_PEER) ?: "",
                        intent.getStringExtra(EXTRA_SECRET) ?: "",
                        intent.getStringExtra(EXTRA_LINK) ?: "",
                        intent.getStringExtra(EXTRA_TOKEN) ?: "",
                        intent.getStringExtra(EXTRA_APPKEY) ?: DEFAULT_APPKEY,
                        intent.getStringExtra(EXTRA_WGKEY) ?: "",
                        intent.getStringExtra(EXTRA_WGSERVERPUB) ?: "",
                        wgAddr,
                        intent.getStringExtra(EXTRA_IDENTITY) ?: "",
                    )
                }
            }
            goFd = -1 // ownership handed to Go; the engine closes it on Stop()
            Log.i(TAG, "turnvpn started")
            VpnState.set(VpnState.S.ON)
            updateNotif("Connected")
        } catch (e: Exception) {
            Log.e(TAG, "start failed: ${e.message}", e)
            // Go never adopted the dup (setup failed before the engine) — close it.
            if (goFd >= 0) {
                try {
                    ParcelFileDescriptor.adoptFd(goFd).close()
                } catch (_: Exception) {
                }
            }
            stopVpn()
            // Surface the reason so the UI doesn't just fail silently.
            VpnState.fail(e.message ?: "не удалось подключиться")
        }
    }

    private fun stopVpn() {
        try {
            Turnvpn.stop()
        } catch (_: Exception) {
        }
        try {
            tun?.close()
        } catch (_: Exception) {
        }
        tun = null
        VpnState.set(VpnState.S.OFF)
        stopForeground(STOP_FOREGROUND_REMOVE)
        stopSelf()
    }

    override fun onDestroy() {
        stopVpn()
        super.onDestroy()
    }

    private fun startForegroundNotif() {
        val channelId = "turnvpn"
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
            val nm = getSystemService(NotificationManager::class.java)
            nm.createNotificationChannel(
                NotificationChannel(channelId, "turnvpn", NotificationManager.IMPORTANCE_LOW)
            )
        }
        val notif: Notification = NotificationCompat.Builder(this, channelId)
            .setContentTitle("HolubVPN")
            .setContentText("VPN active")
            .setSmallIcon(R.drawable.ic_stat_turnvpn)
            .setOngoing(true)
            .build()
        startForeground(1, notif)
    }

    private fun updateNotif(text: String) {
        val notif: Notification = NotificationCompat.Builder(this, "turnvpn")
            .setContentTitle("HolubVPN")
            .setContentText(text)
            .setSmallIcon(R.drawable.ic_stat_turnvpn)
            .setOngoing(true)
            .build()
        getSystemService(NotificationManager::class.java).notify(1, notif)
    }

    companion object {
        private const val TAG = "turnvpn"
        const val ACTION_STOP = "com.turnvpn.app.STOP"
        const val EXTRA_MODE = "mode"
        const val EXTRA_ENDPOINT = "endpoint"
        const val EXTRA_PEER = "peer"
        const val EXTRA_SECRET = "secret"
        const val EXTRA_LINK = "link"
        const val EXTRA_TOKEN = "token"
        const val EXTRA_APPKEY = "appkey"
        const val EXTRA_WGKEY = "wgkey"
        const val EXTRA_WGSERVERPUB = "wgserverpub"
        const val EXTRA_WGADDR = "wgaddr"
        const val EXTRA_IDENTITY = "identity"
        const val EXTRA_TURN_SERVER = "turn_server"
        const val EXTRA_TURN_USER = "turn_user"
        const val EXTRA_TURN_PASS = "turn_pass"
        const val DEFAULT_APPKEY = "CGMMEJLGDIHBABABA"
        const val DEFAULT_WGADDR = "10.6.0.2"
    }
}
