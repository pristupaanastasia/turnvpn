# R8/ProGuard keep rules for a release build.

# gomobile binding + Go runtime (called via JNI / reflection — must not be stripped).
-keep class com.turnvpn.turnvpn.** { *; }
-keep class go.** { *; }

# Tink / androidx.security.crypto uses reflection for key types.
-keep class com.google.crypto.tink.** { *; }
-dontwarn com.google.crypto.tink.**

# WebView JS bridge in CaptchaActivity: @JavascriptInterface methods are called by
# name from JavaScript, so keep them.
-keepclassmembers class * {
    @android.webkit.JavascriptInterface <methods>;
}

# App components are referenced from the manifest; AGP keeps them, listed here for
# clarity / safety against aggressive optimization.
-keep class com.turnvpn.app.MainActivity
-keep class com.turnvpn.app.SettingsActivity
-keep class com.turnvpn.app.AppsActivity
-keep class com.turnvpn.app.CaptchaActivity
-keep class com.turnvpn.app.TurnvpnService
