package com.estebanforge.couchpi

import android.annotation.SuppressLint
import android.app.Activity
import android.content.ActivityNotFoundException
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.graphics.Color
import android.net.Uri
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import android.os.Message
import android.webkit.PermissionRequest
import java.io.IOException
import java.net.HttpURLConnection
import java.net.URL
import java.util.concurrent.Executors
import android.speech.RecognitionListener
import android.speech.RecognizerIntent
import android.speech.SpeechRecognizer
import android.util.Log
import android.view.HapticFeedbackConstants
import android.view.View
import android.view.WindowInsets
import android.window.OnBackInvokedCallback
import android.webkit.JavascriptInterface
import android.webkit.ValueCallback
import android.webkit.WebChromeClient
import android.webkit.WebResourceError
import android.webkit.WebResourceRequest
import android.webkit.WebResourceResponse
import android.webkit.WebView
import android.webkit.WebViewClient
import android.widget.Button
import android.widget.EditText
import android.widget.ImageView
import android.widget.LinearLayout
import android.widget.ScrollView
import android.widget.TextView
import android.graphics.drawable.GradientDrawable
import android.view.Gravity
import android.view.ViewGroup
import android.view.inputmethod.EditorInfo
import android.widget.CheckBox
import kotlin.concurrent.thread
import org.json.JSONObject
import tsbridge.Tsbridge


// ADR-0003: one Activity, one WebView, full-screen. An icon and a container,
// nothing more: no IPC bridge, no bundled assets, no FCM. The URL is set on
// first launch and persisted on device; there is no default, so the first-run
// card asks for it.
class MainActivity : Activity() {

    private val prefs by lazy { getSharedPreferences("couch-pi", Context.MODE_PRIVATE) }
    private var web: WebView? = null

    // The configured server origin: the only URL allowed to render in
    // the bridged WebView (see shouldOverrideUrlLoading).
    private var serverUrl: String? = null

    // Pending file-chooser callback: the WebView hands it over in
    // onShowFileChooser and demands exactly one onReceiveValue, on pick
    // or on cancel, or every later tap on the attach button dead-ends.
    private var fileCallback: ValueCallback<Array<Uri>>? = null

    private val fileReq = 7001

    // Pending getUserMedia prompt from the page: the WebView asks through
    // onPermissionRequest and must receive exactly one grant or deny, or
    // the page's mic goes silent until a reload.
    private var pendingWebMic: PermissionRequest? = null

    // Reachability loop for the error page: generations cancel stale
    // retries the moment a new load or a fresh failure takes over.
    private val probeHandler = Handler(Looper.getMainLooper())
    private val probeExecutor = Executors.newSingleThreadExecutor()
    private var probeGen = 0

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        val embeddedOn = prefs.getBoolean(PREF_EMBEDDED, false)
        if (embeddedOn) {
            // ADR-0016: embedded mode authenticates by tailnet identity;
            // no token entry stands between the app and the sessions list.
            showEmbedded()
        } else {
            val saved = prefs.getString(PREF_URL, null)
            if (saved == null) {
                setContentView(firstRunView())
            } else {
                attachWeb(saved)
            }
        }
    }

    // ADR-0015: the embedded-tailnet card. Owns the tunnel lifecycle in
    // the UI: auto-starts on entry, polls login to completion, and hands
    // the WebView a stable loopback origin. The foreground service keeps
    // the process alive after the card goes away.
    private var embeddedStatus: TextView? = null

    private fun showEmbedded() {
        val content = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            gravity = Gravity.CENTER
            setPadding(dp(28), dp(24), dp(28), dp(24))
        }
        content.addView(ImageView(this).apply {
            setImageResource(R.drawable.ic_launcher_foreground)
            layoutParams = LinearLayout.LayoutParams(dp(96), dp(96))
        })
        content.addView(TextView(this).apply {
            text = "Pi Couch — embedded tailnet"
            textSize = 20f
            setTextColor(Color.parseColor("#d7deea"))
            layoutParams = LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT,
            ).apply { topMargin = dp(12) }
        })
        val status = TextView(this).apply {
            textSize = 15f
            setTextColor(Color.parseColor("#62747f"))
            setPadding(dp(8), dp(16), dp(8), dp(8))
        }
        embeddedStatus = status
        content.addView(status)
        val stop = Button(this).apply {
            text = "Stop tunnel"
            isAllCaps = false
            layoutParams = LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT,
            ).apply { topMargin = dp(16) }
        }
        content.addView(stop)
        val signOut = TextView(this).apply {
            text = "Sign out (forgets the tailnet device)"
            textSize = 13f
            setTextColor(Color.parseColor("#62747f"))
            setPadding(dp(4), dp(16), dp(4), dp(4))
        }
        content.addView(signOut)
        stop.setOnClickListener {
            thread { Tsbridge.stop() }
            TsnetService.stop(this)
            prefs.edit().putBoolean(PREF_EMBEDDED, false).apply()
            embeddedStatus = null
            setContentView(firstRunView())
        }
        signOut.setOnClickListener {
            val dir = filesDir.absolutePath + "/tsnet"
            thread { Tsbridge.signOut(dir) }
            TsnetService.stop(this)
            prefs.edit().putBoolean(PREF_EMBEDDED, false).apply()
            embeddedStatus = null
            setContentView(firstRunView())
        }
        setContentView(ScrollView(this).apply {
            setBackgroundColor(Color.parseColor("#0b1c24"))
            isFillViewport = true
        }.also {
            it.addView(
                content,
                ViewGroup.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT,
                    ViewGroup.LayoutParams.MATCH_PARENT,
                ),
            )
        })
        startEmbedded()
    }

    private fun setEmbeddedStatus(text: String) {
        runOnUiThread { embeddedStatus?.text = text }
    }

    private fun startEmbedded() {
        val port = prefs.getString(PREF_PROXY_PORT, null)?.toLongOrNull() ?: DEFAULT_PORT
        // The upstream is the user's own server address — the same value
        // manual mode WebViews against. No compile-time default: a public
        // install must never knock on someone else's door.
        val upstream = prefs.getString(PREF_URL, null).orEmpty().trimEnd('/')
        if (!upstream.startsWith("https://") && !upstream.startsWith("http://")) {
            setEmbeddedStatus("Set your server URL first — tap Stop, enter it, connect again")
            return
        }
        val dir = filesDir.absolutePath + "/tsnet"
        TsnetService.start(this)
        setEmbeddedStatus("Starting tunnel…")
        thread {
            try {
                Tsbridge.start(dir, deviceHostname(), upstream, port)
                var st = Tsbridge.state()
                if (st == "NeedsLogin") {
                    // AuthURL appears seconds after Start; poll for it,
                    // then wait out the browser approval the same way the
                    // desktop spike did, wiping state on the known
                    // stale-registration failure mode.
                    var url = ""
                    for (i in 1..15) {
                        url = Tsbridge.loginURL()
                        if (url.isNotEmpty() || Tsbridge.state() != "NeedsLogin") break
                        Thread.sleep(2000)
                    }
                    if (url.isNotEmpty()) {
                        setEmbeddedStatus("Waiting for sign-in…")
                        startActivity(Intent(Intent.ACTION_VIEW, Uri.parse(url)))
                        for (i in 1..90) {
                            Thread.sleep(2000)
                            st = Tsbridge.state()
                            if (st == "Running") break
                            if (i == 45 && st == "NeedsLogin") {
                                setEmbeddedStatus("Sign-in stalled; reissuing…")
                                Tsbridge.stop()
                                java.io.File(dir).deleteRecursively()
                                Tsbridge.start(dir, deviceHostname(), upstream, port)
                                val u2 = Tsbridge.loginURL()
                                if (u2.isNotEmpty()) {
                                    startActivity(Intent(Intent.ACTION_VIEW, Uri.parse(u2)))
                                }
                            }
                        }
                    }
                }
                st = Tsbridge.state()
                if (st != "Running") {
                    // ipn walks NeedsLogin → NoState → Starting → Running;
                    // approval can land right where the wait loop ended.
                    // Stay patient and attach the moment it turns up
                    // instead of dead-ending on a transient state.
                    setEmbeddedStatus("Finishing connection…")
                    for (i in 1..120) {
                        Thread.sleep(5000)
                        st = Tsbridge.state()
                        if (st == "Running") break
                    }
                }
                if (st == "Running") {
                    setEmbeddedStatus("Connected")
                    runOnUiThread { attachWeb("http://127.0.0.1:$port") }
                } else {
                    setEmbeddedStatus("Tunnel stuck in $st — tap Stop and retry")
                }
            } catch (e: Exception) {
                setEmbeddedStatus("Tunnel error: ${e.message}")
            }
        }
    }

    private fun deviceHostname(): String {
        val model = android.os.Build.MODEL.lowercase().filter { it.isLetterOrDigit() }
        return "pi-couch-" + if (model.isEmpty()) "android" else model.take(16)
    }

    // First-launch card: enter the server URL, then connect.
    // Native because the WebView needs the URL before it can load anything;
    // styled after the app's default cobalt scheme since it paints before
    // any web theme could.
    private fun firstRunView(preselectEmbedded: Boolean = false): View {
        val content = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            gravity = Gravity.CENTER
            setPadding(dp(28), dp(24), dp(28), dp(24))
        }
        content.addView(ImageView(this).apply {
            setImageResource(R.drawable.ic_launcher_foreground)
            layoutParams = LinearLayout.LayoutParams(dp(96), dp(96))
        })
        content.addView(TextView(this).apply {
            text = "Pi Couch"
            textSize = 26f
            setTextColor(Color.parseColor("#d7deea"))
            layoutParams = LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT,
            ).apply { topMargin = dp(16) }
        })
        content.addView(TextView(this).apply {
            text = "In your Tailscale app, open the machine running Pi Couch and copy its MagicDNS name. Paste it here."
            textSize = 15f
            setTextColor(Color.parseColor("#62747f"))
            layoutParams = LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT,
            ).apply { topMargin = dp(8) }
        })
        val input = EditText(this).apply {
            hint = "box.example.ts.net"
            setSingleLine(true)
            imeOptions = EditorInfo.IME_ACTION_GO
            setTextColor(Color.parseColor("#d7deea"))
            setHintTextColor(Color.parseColor("#62747f"))
            textSize = 15f
            background = GradientDrawable().apply {
                setColor(Color.parseColor("#11242e"))
                cornerRadius = dp(12).toFloat()
            }
            setPadding(dp(16), dp(14), dp(16), dp(14))
            layoutParams = LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT,
            ).apply { topMargin = dp(28) }
        }
        content.addView(input)
        // The port has a project default (the README's serve example), so the
        // main flow never asks for it; Advanced overrides it without leaving
        // the screen.
        val advanced = TextView(this).apply {
            text = "Advanced"
            textSize = 13f
            setTextColor(Color.parseColor("#62747f"))
            layoutParams = LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT,
            ).apply { topMargin = dp(14) }
        }
        content.addView(advanced)
        val portRow = LinearLayout(this).apply {
            orientation = LinearLayout.HORIZONTAL
            gravity = Gravity.CENTER_VERTICAL
            visibility = View.GONE
            layoutParams = LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT,
            ).apply { topMargin = dp(10) }
        }
        portRow.addView(TextView(this).apply {
            text = "Port"
            textSize = 14f
            setTextColor(Color.parseColor("#62747f"))
        })
        val portInput = EditText(this).apply {
            setText("48443")
            setSingleLine(true)
            inputType = android.text.InputType.TYPE_CLASS_NUMBER
            setTextColor(Color.parseColor("#d7deea"))
            textSize = 14f
            background = GradientDrawable().apply {
                setColor(Color.parseColor("#11242e"))
                cornerRadius = dp(10).toFloat()
            }
            setPadding(dp(12), dp(10), dp(12), dp(10))
            layoutParams = LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f).apply {
                marginStart = dp(12)
            }
        }
        portRow.addView(portInput)
        content.addView(portRow)
        // Embedded mode needs a second port: the loopback proxy the app
        // itself binds, distinct from the server's serve port above.
        val proxyRow = LinearLayout(this).apply {
            orientation = LinearLayout.HORIZONTAL
            gravity = Gravity.CENTER_VERTICAL
            visibility = View.GONE
            layoutParams = LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT,
            ).apply { topMargin = dp(10) }
        }
        proxyRow.addView(TextView(this).apply {
            text = "Local port"
            textSize = 14f
            setTextColor(Color.parseColor("#62747f"))
        })
        val proxyInput = EditText(this).apply {
            setText(DEFAULT_PORT.toString())
            setSingleLine(true)
            inputType = android.text.InputType.TYPE_CLASS_NUMBER
            setTextColor(Color.parseColor("#d7deea"))
            textSize = 14f
            background = GradientDrawable().apply {
                setColor(Color.parseColor("#11242e"))
                cornerRadius = dp(10).toFloat()
            }
            setPadding(dp(12), dp(10), dp(12), dp(10))
            layoutParams = LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f).apply {
                marginStart = dp(12)
            }
        }
        proxyRow.addView(proxyInput)
        content.addView(proxyRow)
        val tokenInput = EditText(this).apply {
            hint = "Access token (optional)"
            setSingleLine(true)
            inputType = android.text.InputType.TYPE_CLASS_TEXT or android.text.InputType.TYPE_TEXT_VARIATION_VISIBLE_PASSWORD
            setTextColor(Color.parseColor("#d7deea"))
            setHintTextColor(Color.parseColor("#62747f"))
            textSize = 15f
            background = GradientDrawable().apply {
                setColor(Color.parseColor("#11242e"))
                cornerRadius = dp(12).toFloat()
            }
            setPadding(dp(16), dp(14), dp(16), dp(14))
            layoutParams = LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT,
            ).apply { topMargin = dp(12) }
        }
        content.addView(tokenInput)
        // ADR-0016: embedded mode runs its own tailnet node and a loopback
        // proxy; admission rides the device's tailnet identity, so the
        // token input is the manual-mode path only. The server address is
        // the same value in both modes: it is the WebView origin when
        // manual and the proxy upstream when embedded.
        val embedded = CheckBox(this).apply {
            text = "Use the embedded tailnet (joins your tailnet directly)"
            textSize = 14f
            setTextColor(Color.parseColor("#62747f"))
            layoutParams = LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT,
            ).apply { topMargin = dp(14) }
        }
        content.addView(embedded)
        advanced.setOnClickListener {
            portRow.visibility = if (portRow.visibility == View.VISIBLE) View.GONE else View.VISIBLE
        }
        embedded.isChecked = preselectEmbedded
        embedded.setOnCheckedChangeListener { _, checked ->
            tokenInput.visibility = if (checked) View.GONE else View.VISIBLE
            proxyRow.visibility = if (checked) View.VISIBLE else View.GONE
            if (checked) portRow.visibility = View.VISIBLE
        }
        val connect = Button(this).apply {
            text = getString(R.string.connect)
            isAllCaps = false
            textSize = 16f
            setTextColor(Color.parseColor("#071219"))
            background = GradientDrawable().apply {
                setColor(Color.parseColor("#409dd4"))
                cornerRadius = dp(12).toFloat()
            }
            layoutParams = LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT,
            ).apply { topMargin = dp(12) }
        }
        content.addView(connect)
        connect.setOnClickListener {
            if (embedded.isChecked) {
                prefs.edit()
                    .putBoolean(PREF_EMBEDDED, true)
                    .putString(PREF_PROXY_PORT, proxyInput.text.toString().trim())
                    .apply()
                showEmbedded()
                return@setOnClickListener
            }
            // The Tailscale app's copy button hands over a bare MagicDNS
            // name; scheme and port are ours to compose.
            val host = input.text.toString().trim().trimEnd('/')
            val url = when {
                host.isEmpty() -> ""
                host.startsWith("https://") || host.startsWith("http://") -> host
                host.contains(":") -> "https://" + host
                else -> "https://" + host + ":" + portInput.text.toString().trim()
            }
            if (url.startsWith("https://") || url.startsWith("http://")) {
                prefs.edit().putString(PREF_URL, url).apply()
                setTokenCookie(url, tokenInput.text.toString().trim())
                attachWeb(url)
            } else {
                input.error = getString(R.string.bad_url)
            }
        }
        input.setOnEditorActionListener { _, actionId, _ ->
            if (actionId == EditorInfo.IME_ACTION_GO) { connect.performClick(); true } else false
        }
        // fillViewport + centered column: the keyboard push-up lands on the
        // ScrollView instead of burying the button.
        return ScrollView(this).apply {
            setBackgroundColor(Color.parseColor("#0b1c24"))
            isFillViewport = true
        }.also {
            it.addView(content, ViewGroup.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.MATCH_PARENT))
        }
    }

    @SuppressLint("SetJavaScriptEnabled")
    // The SPA never handles the token itself: it rides as a cookie on every
    // same-origin request (page, fetch, and EventSource alike), so the
    // server's auth gate passes with zero web changes. A blank token clears
    // any earlier cookie so reconnecting tokenless stays tokenless.
    private fun setTokenCookie(url: String, token: String) {
        val origin = android.net.Uri.parse(url).let { u ->
            "${u.scheme}://${u.host}" + if (u.port != -1) ":${u.port}" else ""
        }
        val manager = android.webkit.CookieManager.getInstance()
        if (token.isEmpty()) {
            manager.setCookie(origin, "picouch_token=; Path=/; Max-Age=0")
        } else {
            // HttpOnly keeps the token out of page JS (a foreign page in
            // the WebView or an XSS in the SPA never reads it); the
            // browser still sends it with every request. The token rides
            // a cookie attribute, so stray separators would break the
            // header - percent-escape anything outside the token alphabet.
            val safe = token.filter { it.isLetterOrDigit() || it in "-_~=./" }
            if (safe.length != token.length) {
                Log.w("couch-pi", "token carried unusable characters; cookie not set")
            } else {
                manager.setCookie(origin, "picouch_token=$safe; Path=/; Secure; HttpOnly; SameSite=Lax")
            }
        }
        manager.flush()
    }

    private fun attachWeb(url: String) {
        val view = WebView(this).apply {
            settings.javaScriptEnabled = true
            settings.domStorageEnabled = true
            settings.allowFileAccess = false
            settings.allowContentAccess = false
            // Without this, target=_blank and window.open load in the
            // main view and never reach shouldOverrideUrlLoading, so a
            // model's markdown link renders github.com beside the bridges.
            settings.setSupportMultipleWindows(true)
            // Remote WebView debugging over adb (chrome://inspect). Debug
            // builds only: a release build must not offer its grids to
            // any USB-connected machine.
            WebView.setWebContentsDebuggingEnabled(BuildConfig.DEBUG)
            webViewClient = safeAreaClient() // stay in-app; inject real insets
            // The file input needs a WebChromeClient: without
            // onShowFileChooser the WebView no-ops the tap and the
            // mobile file/gallery picker never opens.
            webChromeClient = object : WebChromeClient() {
                // The popup's destination only ever shows up as a load
                // into the throwaway view, so hand it to the browser
                // and drop the view; no second bridged WebView exists.
                override fun onCreateWindow(
                    view: WebView,
                    isDialog: Boolean,
                    isUserGesture: Boolean,
                    resultMsg: Message,
                ): Boolean {
                    val catcher = WebView(view.context).apply {
                        settings.javaScriptEnabled = false
                        webViewClient = object : WebViewClient() {
                            override fun shouldOverrideUrlLoading(
                                v: WebView,
                                request: WebResourceRequest,
                            ): Boolean {
                                openExternally(request.url)
                                v.post { v.destroy() }
                                return true
                            }
                        }
                    }
                    (resultMsg.obj as WebView.WebViewTransport).webView = catcher
                    resultMsg.sendToTarget()
                    return true
                }

                override fun onPermissionRequest(request: PermissionRequest) {
                    val wantsMic = request.resources.contains(PermissionRequest.RESOURCE_AUDIO_CAPTURE)
                    if (!wantsMic) {
                        request.deny()
                        return
                    }
                    runOnUiThread {
                        if (checkSelfPermission(android.Manifest.permission.RECORD_AUDIO) ==
                            PackageManager.PERMISSION_GRANTED
                        ) {
                            request.grant(request.resources)
                        } else {
                            pendingWebMic = request
                            requestPermissions(arrayOf(android.Manifest.permission.RECORD_AUDIO), micWebReq)
                        }
                    }
                }

                override fun onShowFileChooser(
                    webView: WebView?,
                    callback: ValueCallback<Array<Uri>>,
                    params: FileChooserParams,
                ): Boolean {
                    fileCallback?.onReceiveValue(null)
                    fileCallback = callback
                    // createIntent carries the page's accept list (no
                    // accept attr means any file), CATEGORY_OPENABLE,
                    // and multi-select from the input's multiple attr.
                    startActivityForResult(params.createIntent(), fileReq)
                    return true
                }
            }
            setBackgroundColor(Color.parseColor("#0f1115"))
        }
        // Edge-to-edge at targetSdk 35: the WebView stays full-bleed so the
        // page background flows under the transparent status bar. The page
        // offsets its own content via env(safe-area-inset-*) (viewport-fit
        // cover), so the shell applies no padding of its own.
        web = view
        serverUrl = url
        view.addJavascriptInterface(speech, "CouchPiSpeech")
        view.addJavascriptInterface(haptics, "CouchPiHaptics")
        setContentView(view)
        syncBackInvocation()
        @Suppress("DEPRECATION") // pre-35 devices; ignored on 35+
        window.statusBarColor = Color.TRANSPARENT
        view.loadUrl(url)
    }

    // Native dictation: the Android WebView ships no Web Speech API, so
    // the shell exposes the platform SpeechRecognizer to the page. Same
    // contract the web path offers: finals only, an end, an error. The
    // page installs window.__couchPiDictation callbacks before start().
    private val speech = SpeechBridge()
    private val haptics = HapticsBridge()

    private inner class HapticsBridge {
        @JavascriptInterface
        fun tick() {
            runOnUiThread {
                web?.performHapticFeedback(HapticFeedbackConstants.CLOCK_TICK)
            }
        }

        @JavascriptInterface
        fun confirm() {
            runOnUiThread {
                web?.performHapticFeedback(HapticFeedbackConstants.CONFIRM)
            }
        }

        @JavascriptInterface
        fun longPress() {
            runOnUiThread {
                web?.performHapticFeedback(HapticFeedbackConstants.LONG_PRESS)
            }
        }
    }

    private var pendingSpeechLang: String? = null

    private inner class SpeechBridge {
        private var recognizer: SpeechRecognizer? = null

        // True while the page wants listening: the recognizer restarts
        // per phrase and silence is retried instead of reported.
        private var wanting = false

        @JavascriptInterface
        fun available(): Boolean = SpeechRecognizer.isRecognitionAvailable(this@MainActivity)

        @JavascriptInterface
        fun start(lang: String) {
            runOnUiThread {
                if (checkSelfPermission(android.Manifest.permission.RECORD_AUDIO) !=
                    PackageManager.PERMISSION_GRANTED
                ) {
                    pendingSpeechLang = lang
                    requestPermissions(arrayOf(android.Manifest.permission.RECORD_AUDIO), speechReq)
                    return@runOnUiThread
                }
                begin(lang)
            }
        }

        // The permission-grant path lands here too: listening starts only
        // through this gate.
        fun begin(lang: String) {
            wanting = true
            listen(lang)
        }

        @JavascriptInterface
        fun stop() {
            runOnUiThread {
                wanting = false
                recognizer?.stopListening()
            }
        }

        private fun listen(lang: String) {
            recognizer?.destroy()
            recognizer = null
            // The service needs a beat to release the mic after a long
            // session; an instant re-arm races it into ERROR_CLIENT.
            Handler(Looper.getMainLooper()).postDelayed({ if (wanting) arm(lang) }, 250)
        }

        private fun arm(lang: String) {
            if (!wanting) return
            val rec = SpeechRecognizer.createSpeechRecognizer(this@MainActivity)
            recognizer = rec
            rec.setRecognitionListener(
                object : RecognitionListener {
                    override fun onResults(results: Bundle) {
                        val text = results
                            .getStringArrayList(SpeechRecognizer.RESULTS_RECOGNITION)
                            ?.firstOrNull()
                        Log.i(TAG, "results: wanting=$wanting length=${text?.length ?: 0}")
                        if (!text.isNullOrBlank()) emit("onFinal", text)
                        if (wanting) listen(lang) else finish()
                    }

                    override fun onError(error: Int) {
                        Log.w(TAG, "recognition error $error (wanting=$wanting)")
                        // Silence while the page still wants listening is a
                        // pause, not a failure: re-arm and keep waiting.
                        // CLIENT and RECOGNIZER_BUSY are restart races, not
                        // real failures, while a session is still wanted.
                        if (wanting && (
                                error == SpeechRecognizer.ERROR_NO_MATCH ||
                                    error == SpeechRecognizer.ERROR_SPEECH_TIMEOUT ||
                                    error == SpeechRecognizer.ERROR_CLIENT ||
                                    error == SpeechRecognizer.ERROR_RECOGNIZER_BUSY
                                )
                        ) {
                            listen(lang)
                            return
                        }
                        wanting = false
                        emit("onError", null)
                        finish()
                    }

                    override fun onPartialResults(partialResults: Bundle?) {}

                    override fun onBeginningOfSpeech() {}

                    override fun onEndOfSpeech() {}

                    override fun onReadyForSpeech(params: Bundle?) {}

                    override fun onBufferReceived(buffer: ByteArray?) {}

                    override fun onRmsChanged(rmsdB: Float) {}

                    override fun onEvent(eventType: Int, params: Bundle?) {}
                },
            )
            val intent = Intent(RecognizerIntent.ACTION_RECOGNIZE_SPEECH).apply {
                putExtra(RecognizerIntent.EXTRA_LANGUAGE_MODEL, RecognizerIntent.LANGUAGE_MODEL_FREE_FORM)
                putExtra(RecognizerIntent.EXTRA_LANGUAGE, lang)
            }
            rec.startListening(intent)
        }

        private fun finish() {
            recognizer?.destroy()
            recognizer = null
            web?.evaluateJavascript("window.__couchPiDictation&&window.__couchPiDictation.onEnd()", null)
        }

        private fun emit(fn: String, arg: String?) {
            val a = arg?.let { JSONObject.quote(it) } ?: ""
            web?.evaluateJavascript("window.__couchPiDictation&&window.__couchPiDictation.$fn($a)", null)
        }
    }

    @Deprecated("Deprecated in Java")
    override fun onRequestPermissionsResult(
        requestCode: Int,
        permissions: Array<out String>,
        grantResults: IntArray,
    ) {
        super.onRequestPermissionsResult(requestCode, permissions, grantResults)
        if (requestCode == micWebReq) {
            val req = pendingWebMic
            pendingWebMic = null
            if (grantResults.firstOrNull() == PackageManager.PERMISSION_GRANTED && req != null) {
                req.grant(req.resources)
            } else {
                req?.deny()
            }
            return
        }
        if (requestCode != speechReq) return
        val lang = pendingSpeechLang
        pendingSpeechLang = null
        if (grantResults.firstOrNull() == PackageManager.PERMISSION_GRANTED && lang != null) {
            speech.begin(lang)
        } else {
            web?.evaluateJavascript("window.__couchPiDictation&&window.__couchPiDictation.onError()", null)
        }
    }

    @Deprecated("Deprecated in Java")
    override fun onActivityResult(requestCode: Int, resultCode: Int, data: Intent?) {
        super.onActivityResult(requestCode, resultCode, data)
        if (requestCode != fileReq) return
        val cb = fileCallback ?: return
        fileCallback = null
        if (resultCode != RESULT_OK || data == null) {
            cb.onReceiveValue(null) // picker cancelled: release, don't attach
            return
        }
        val uris = mutableListOf<Uri>()
        val clip = data.clipData
        if (clip != null) {
            for (i in 0 until clip.itemCount) uris.add(clip.getItemAt(i).uri)
        } else if (data.data != null) {
            uris.add(data.data!!)
        }
        cb.onReceiveValue(uris.toTypedArray())
    }

    // Chromium WebView keeps env(safe-area-inset-*) at 0, so pass the real
    // window insets (in CSS px) to the page on every load. Datastar patches
    // keep the injected documentElement vars; navigations refire this hook.
    private fun safeAreaClient(): WebViewClient {
        return object : WebViewClient() {
            // The bridges stay attached to this WebView for its whole
            // life, so only the configured origin may render here; every
            // other link (markdown, target=_blank, redirects) hands off
            // to the browser. NavGuard fails closed.
            override fun shouldOverrideUrlLoading(
                view: WebView,
                request: WebResourceRequest,
            ): Boolean {
                // The error page's reload affordance: probe, don't navigate.
                if (request.url.scheme == PROBE_SCHEME) {
                    startProbe()
                    return true
                }
                // ADR-0015: opt into the embedded tailnet from the error card.
                // The token lives only behind the Connect button's check,
                // so land on setup instead of writing prefs blind.
                if (request.url.scheme == EMBEDDED_SCHEME) {
                    setContentView(firstRunView(preselectEmbedded = true))
                    return true
                }
                if (!NavGuard.opensExternally(serverUrl, request.url.toString())) return false
                openExternally(request.url)
                return true
            }

            override fun onPageFinished(view: WebView, url: String?) {
                syncBackInvocation()
                val ins = view.rootWindowInsets?.getInsets(
                    WindowInsets.Type.statusBars() or WindowInsets.Type.navigationBars()
                ) ?: return
                val d = resources.displayMetrics.density
                val js = "document.documentElement.style.setProperty" +
                    "(\"--safe-top\",\"${ins.top / d}px\");" +
                    "document.documentElement.style.setProperty" +
                    // Halved: the full gesture-bar inset reads as a huge
                    // empty strip under the composer; half clears the bar
                    // while keeping the app close to the bottom edge.
                    "(\"--safe-bottom\",\"${ins.bottom / d / 2}px\")"
                view.evaluateJavascript(js, null)
            }

            // SPA navigation (pushState/replaceState, the router's own
            // backs) never fires onPageFinished; this does.
            override fun doUpdateVisitedHistory(view: WebView, url: String?, isReload: Boolean) {
                syncBackInvocation()
            }

            // A failed load (tailnet down, server stopped, proxy 5xx)
            // must not leave a bare dark page: say what happened and
            // start probing for recovery.
            override fun onReceivedError(
                view: WebView,
                req: WebResourceRequest,
                err: WebResourceError,
            ) {
                if (req.isForMainFrame) showError(view, req.url.toString())
            }

            // The proxy 5xx path surfaces here, not in onReceivedError,
            // and still paints the WebView's own dead-end page unless we
            // replace it.
            override fun onReceivedHttpError(
                view: WebView,
                req: WebResourceRequest,
                resp: WebResourceResponse,
            ) {
                if (req.isForMainFrame) showError(view, req.url.toString())
            }
        }
    }

    private fun showError(view: WebView, failedUrl: String) {
        Log.i(WEB_TAG, "main frame failed: $failedUrl")
        // post, not inline: a synchronous load here races the failing
        // navigation, and the WebView's own error page wins, leaving
        // nothing to recover with but an app restart.
        view.post {
            // loadDataWithBaseURL over loadData: loadData parses its
            // payload as a URL, so the hex colors' '#' read as URL
            // fragments and the card rendered as an empty document.
            view.loadDataWithBaseURL(failedUrl, loadErrorHtml(), "text/html", "utf-8", null)
            startProbe()
        }
    }

    // Poll /healthz through the tunnel and reload the app the moment
    // it answers. Generation-checked so a successful load or a newer
    // failure cancels older loops.
    private fun startProbe() {
        val url = serverUrl ?: return
        probeGen++
        val gen = probeGen
        fun attempt(tries: Int) {
            if (gen != probeGen || tries == 0) return
            probeExecutor.execute {
                val ok = try {
                    val conn = URL(url.trimEnd('/') + "/healthz").openConnection() as HttpURLConnection
                    conn.connectTimeout = 3000
                    conn.readTimeout = 3000
                    conn.instanceFollowRedirects = false
                    val code = conn.responseCode
                    conn.disconnect()
                    code in 200..299
                } catch (_: IOException) {
                    false
                }
                runOnUiThread {
                    if (gen != probeGen) return@runOnUiThread
                    if (ok) {
                        Log.i(WEB_TAG, "probe ok; reloading")
                        setStatus("Loading…")
                        web?.loadUrl(url)
                    } else {
                        setStatus("Still unreachable. Retrying…")
                        probeHandler.postDelayed({ attempt(tries - 1) }, 2000)
                    }
                }
            }
        }
        // 2s cadence for half an hour: tunnel and tailnet DNS outages
        // run long, and recovery must not need a human tapping reload.
        attempt(900)
    }

    private fun setStatus(text: String) {
        web?.evaluateJavascript(
            "(function(){var s=document.getElementById('s');if(s)s.textContent='$text';})();",
            null,
        )
    }

    private fun openExternally(url: Uri) {
        try {
            startActivity(Intent(Intent.ACTION_VIEW, url).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK))
        } catch (_: ActivityNotFoundException) {
            // No browser installed: dropping the link beats loading it
            // next to the mic bridge.
        }
    }

    private fun loadErrorHtml(): String {
        // Recovery is native (startProbe); the button only re-kicks the
        // probe through a scheme shouldOverrideUrlLoading intercepts.
        // The failed URL itself never rides the markup, so nothing to
        // escape.
        val body = "<html><body style='background:#0f1115;color:#e5e7eb;" +
            "font-family:sans-serif;display:flex;align-items:center;" +
            "justify-content:center;height:100%;margin:0'>" +
            "<div style='text-align:center'><p>Pi Couch is unreachable.</p>" +
            "<p id='s' style='opacity:0.6;font-size:0.9em'>Reconnecting — check the tailnet.</p>" +
            "<p><button id='b' onclick=\"location.href='" + PROBE_URL + "'\" " +
            "style='margin-top:16px;padding:10px 24px;border-radius:8px;border:0;" +
            "background:#4d9abf;color:#0f1115'>Reload</button></p>" +
            "<p><a onclick=\"location.href='" + EMBEDDED_URL + "'\" " +
            "style='color:#4d9abf;cursor:pointer'>Use the embedded tailnet instead</a></p>" +
            "</div></body></html>"
        return body
    }

    // Registered only while the WebView can go back: a PRIORITY_DEFAULT
    // callback consumes every back gesture, and a consumed gesture never
    // reaches the system's predictive back-to-home animation. Unregistered
    // at the app root, the gesture falls through to the system and the
    // preview plays (Android 15+, dev option on 13/14). API 32 keeps the
    // legacy onBackPressed path below.
    private var backCallback: OnBackInvokedCallback? = null

    private fun syncBackInvocation() {
        if (android.os.Build.VERSION.SDK_INT < android.os.Build.VERSION_CODES.TIRAMISU) return
        val canBack = web?.canGoBack() ?: false
        val registered = backCallback
        if (canBack && registered == null) {
            val cb = OnBackInvokedCallback {
                val w = web
                if (w != null && w.canGoBack()) {
                    w.goBack()
                } else {
                    finish()
                }
            }
            backCallback = cb
            onBackInvokedDispatcher.registerOnBackInvokedCallback(
                android.window.OnBackInvokedDispatcher.PRIORITY_DEFAULT,
                cb,
            )
        } else if (!canBack && registered != null) {
            onBackInvokedDispatcher.unregisterOnBackInvokedCallback(registered)
            backCallback = null
        }
    }

    // API 32 only: Android 13+ dispatches through the callback above and
    // never calls this (enableOnBackInvokedCallback is on in the manifest).
    // Back walks browser history inside the shell before leaving the app.
    @Deprecated("Deprecated in Java")
    override fun onBackPressed() {
        val w = web
        if (w != null && w.canGoBack()) {
            w.goBack()
        } else {
            @Suppress("DEPRECATION")
            super.onBackPressed()
        }
    }

    private fun dp(v: Int): Int = (v * resources.displayMetrics.density).toInt()

    private companion object {
        // Tailscale serve fronts the loopback-only Go server; the tailnet is
        // the boundary (project P1). Same URL works on LAN and off-site.
        // :48443 — the live serve port (moved from 8443 on 2026-10-26).
        const val PREF_URL = "url"
        const val speechReq = 7002
        const val micWebReq = 7003

        // ADR-0015 embedded mode: the loopback port is a setting (stable
        // WebView origin), the upstream is the user's own server address
        // stored in PREF_URL — nothing compile-time, installs are public.
        const val PREF_EMBEDDED = "embedded"
        const val PREF_TOKEN = "embedded_token"
        const val PREF_PROXY_PORT = "proxy_port"
        const val DEFAULT_PORT = 7831L

        private const val TAG = "CouchPiSpeech"

        // The error page's Reload navigates here; shouldOverrideUrlLoading
        // intercepts the scheme and re-kicks the native probe instead of
        // driving the WebView into a dead tunnel again.
        const val PROBE_SCHEME = "couchpi-probe"
        const val PROBE_URL = "$PROBE_SCHEME://reload"
        const val EMBEDDED_SCHEME = "couchpi-embedded"
        const val EMBEDDED_URL = "$EMBEDDED_SCHEME://setup"
        const val WEB_TAG = "CouchPiWeb"
    }
}
