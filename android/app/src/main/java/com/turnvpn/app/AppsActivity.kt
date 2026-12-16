package com.turnvpn.app

import android.content.Intent
import android.content.pm.PackageManager
import android.os.Bundle
import android.widget.ArrayAdapter
import android.widget.ListView
import android.widget.TextView
import androidx.appcompat.app.AppCompatActivity

// AppsActivity lets the user pick which installed apps bypass the tunnel ("split
// tunnel"). Checked apps are added to the VpnService's disallowed list, so their
// traffic egresses normally even while the VPN is on — handy for Russian apps that
// only work from a local IP. The selection is stored as a package-name set in the
// encrypted prefs under "bypass_apps" and read by TurnvpnService at connect time.
class AppsActivity : AppCompatActivity() {

    private data class App(val pkg: String, val label: String)

    private lateinit var list: ListView
    private val apps = mutableListOf<App>()

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        setContentView(R.layout.activity_apps)
        list = findViewById(R.id.appList)
        list.choiceMode = ListView.CHOICE_MODE_MULTIPLE
        findViewById<TextView>(R.id.appsBack).setOnClickListener { finish() }
        loadApps()
    }

    private fun loadApps() {
        findViewById<TextView>(R.id.appsLoading).text = "Загружаю приложения…"
        Thread {
            val pm = packageManager
            val launch = Intent(Intent.ACTION_MAIN).addCategory(Intent.CATEGORY_LAUNCHER)
            val resolved = pm.queryIntentActivities(launch, 0)
            val seen = HashSet<String>()
            val found = mutableListOf<App>()
            for (ri in resolved) {
                val pkg = ri.activityInfo.packageName
                if (pkg == packageName || !seen.add(pkg)) continue
                val label = ri.loadLabel(pm)?.toString() ?: pkg
                found.add(App(pkg, label))
            }
            found.sortBy { it.label.lowercase() }
            runOnUiThread { showApps(found) }
        }.start()
    }

    private fun showApps(found: List<App>) {
        apps.clear()
        apps.addAll(found)
        findViewById<TextView>(R.id.appsLoading).text =
            if (apps.isEmpty()) "Приложения не найдены" else ""

        val adapter = ArrayAdapter(this, android.R.layout.simple_list_item_multiple_choice, apps.map { it.label })
        list.adapter = adapter

        val saved = Prefs.of(this).getStringSet("bypass_apps", emptySet()).orEmpty()
        apps.forEachIndexed { i, app -> list.setItemChecked(i, saved.contains(app.pkg)) }

        list.setOnItemClickListener { _, _, _, _ -> save() }
    }

    // save writes the currently-checked packages. Called on every toggle so the set
    // is always current even if the user just backs out.
    private fun save() {
        val checked = list.checkedItemPositions
        val set = HashSet<String>()
        for (i in apps.indices) {
            if (checked.get(i)) set.add(apps[i].pkg)
        }
        Prefs.of(this).edit().putStringSet("bypass_apps", set).apply()
    }

    override fun onPause() {
        super.onPause()
        if (apps.isNotEmpty()) save()
    }
}
