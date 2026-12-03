# AGY Nexus (`v0.1.0`)

Self-hosted Antigravity remote access, multi-account OAuth snapshot rotation, sidebar MCP App console, and Android tablet client.

## Architecture

1. **`daemon/` (Go · Windows)**:
   - Manages local Antigravity instances (`codex-guard` mode reusing `CodexProxyGuard` on `127.0.0.1:7891`, `direct-proxy`, or `headless` `language_server.exe`).
   - Captures and swaps Windows Credential Manager (`gemini:antigravity`) blobs together with `%APPDATA%\Antigravity\credential-user-scope` snapshots.
   - Auto-discovers the active `language_server.exe` HTTPS Hub port, transparently proxies HTTP/Connect-RPC/WebSocket with CSRF & Origin injection, and enables static bundle caching for low-bandwidth relays.
   - Exposes `/_nexus/api/*` (account rotation, remote directory picker, `app_storage.json` sync, health & pairing) and maintains an outbound WebSocket + `yamux` reverse tunnel to HZ.
2. **`relay/` (Go · Linux / HZ)**:
   - Accepts the daemon reverse tunnel on `/_nexus/tunnel` (`TUNNEL_SECRET`).
   - Enforces `CLIENT_TOKEN` / `HttpOnly` session cookie auth on client traffic and returns stealth `404` for unauthenticated requests.
3. **`plugin/` (Node.js · AGY MCP App)**:
   - Sidebar (`global`) and side-pane (`aux_pane`) console inside Antigravity.
   - Automatically reports live `ANTIGRAVITY_LS_ADDRESS` and `ANTIGRAVITY_CSRF_TOKEN` to the local daemon every 10s.
4. **`android/` (Kotlin · Android Tablet App)**:
   - Full-screen WebView client with zero-friction cookie auth, desktop wide viewport, and persistent disk caching.
   - Injects `assets/bridge.js` (`window.process.platform = 'win32'`, `window.dialog` native remote folder picker, `window.nativeStorage`, `window.nativeNotifications`).
   - Draggable floating status capsule + quick bottom sheet for 1-tap account switching and auto-reload.

## Releases & CI

All binaries, plugin bundles, and Android APKs are built via GitHub Actions (`.github/workflows/ci.yml` and `.github/workflows/release.yml`).
