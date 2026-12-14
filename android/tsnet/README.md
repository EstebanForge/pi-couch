# android/tsnet

The Go half of the Android embedded tailnet (ADR-0015, amended by ADR-0016): one gomobile AAR that runs a tsnet node plus an `httputil.ReverseProxy` on a fixed loopback port, so the WebView keeps a stable origin and the server's bearer path stays available.

Bind surface (Java class `tsbridge.Tsbridge`): `Start(stateDir, hostname, upstream, port)`, `Stop`, `State`, `LoginURL`, `SetToken`, `ProxyURL`, `SignOut(stateDir)`. `SetToken` is optional — embedded mode authenticates by tailnet identity at the server (serve-injected header on the identity socket), the injection survives for rollback and manual setups.

## Rebuilding the AAR

The AAR is a build artifact, never committed. `tailscale-patched/` is the pinned vendored tree, also never committed (32 MB). To reconstruct:

1. Extract tailscale `v1.106.4` (`go mod download -x tailscale.com@v1.106.4` shows the zip, or fetch the GitHub tarball) into `tailscale-patched/`.
2. Apply tailscale PR #19455 verbatim: it adds three files under `net/netmon/androidbind/` (kept in this repo at `tailscale-patch/`), a purely additive libc `getifaddrs` wrapper that self-registers via `netmon.RegisterInterfaceGetter` in its `init`. Without it, tsnet on Android cannot enumerate interfaces (untrusted_app netlink permission denied) and DERP/control report no network.
3. `go.mod` already carries `replace tailscale.com => ./tailscale-patched` and the blank import lives in `tsbridge.go`.
4. Build with the omits that keep `logpolicy.LogsDir` from panicking on android (no GOOS case matches, no cache dir, no TMPDIR), and 16 KB page alignment so `libgojni.so` passes the Android 15+ 16 KB compatibility check:
   ```
   export PATH=$PATH:~/.local/share/go/bin   # gomobile lives there
   cd android/tsnet
   gomobile bind -tags ts_omit_logtail,ts_omit_netlog \
     -target=android/arm64 -androidapi 32 \
     -ldflags='-extldflags=-Wl,-z,max-page-size=16384' -o picouchtsnet.aar .
   ```
5. Copy the AAR to `../app/libs/picouchtsnet.aar` (gitignored) and build the APK from `android/`.

NDK requirement: cgo android build, API 32 (matches the app's minSdk). The stderr trap in `Start` (fd-2 `dup3` into the app's files dir) exists because Android discards Go runtime panics — read crashes from `adb logcat -b crash` and the trapped `stderr.log`, never the main logcat buffer.
