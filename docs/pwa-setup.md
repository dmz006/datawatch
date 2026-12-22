# PWA Setup Guide

## What the PWA provides vs Signal

| Feature | Signal | PWA |
|---|---|---|
| Session start/stop | Yes (async) | Yes (real-time) |
| Session list | Yes (on demand) | Yes (live-updating) |
| Output streaming | No — tail on demand | Yes — real-time WebSocket push |
| Needs-input notification | Signal message | Browser notification + highlight |
| Network model | Global Signal infrastructure | Tailscale overlay (direct to machine) |
| Requires internet | Yes | Only Tailscale (local or remote) |
| Install to home screen | No | Yes (Android Chrome, iOS Safari) |

Both interfaces share the same session state. Commands sent via Signal are immediately visible in the PWA and vice versa.

---

## Prerequisites

- **Tailscale** installed and connected on:
  - The machine(s) running `datawatch`
  - Your phone / tablet
- `datawatch` daemon running with `server.enabled: true` (the default)
- Chrome on Android (for "Add to Home Screen" PWA install)
  or Safari on iOS (for "Add to Bookmark")

---

## Finding the Tailscale IP of a machine

On the machine running `datawatch`:

```bash
tailscale ip -4
```

This gives you an IP in the `100.x.x.x` range. The PWA is accessible at:

```
http://100.x.x.x:8080
```

You can also use the Tailscale MagicDNS hostname if enabled:

```
http://hostname.your-tailnet.example.net:8080
```

(Example values; your real tailnet IP/hostname lives in your operator
config and is not committed to this repository.)

---

## Accessing the PWA

1. Make sure `datawatch start` is running on the target machine.
2. Connect your phone to Tailscale.
3. Open Chrome on Android (or Safari on iOS) and navigate to:

   ```
   http://<tailscale-ip>:8080
   ```

4. You should see the Sessions view with any current sessions.

---

## Expand-to-Window Mode (any browser)

The More menu (⋯ in the header) has an Expand window entry, shown on screens wider than 600 px, that removes the app's normal 480px card-width cap so it fills the whole browser window. While expanded the entry reads Restore window size; choose it again to restore the normal width. Works in both a regular browser tab and an installed standalone PWA, without installing anything.

This is a CSS layout change, not the browser's native fullscreen mode (`requestFullscreen()`) — it doesn't hide the address bar or tabs. An earlier version used true native fullscreen, but that took over the entire browser chrome on top of an already-chromeless installed PWA, which was undesirable; a later version tried `window.resizeTo()` instead, but that's silently blocked in a regular (non-popup) browser tab. The current CSS-toggle approach is the one that actually works everywhere.

---

## Installing as a Standalone App

When opened in a browser that supports PWA install (Chrome on Android/desktop, Edge on desktop), the header shows a **⬇ Install** button once the browser decides the site qualifies (fires its own `beforeinstallprompt` event — usually after a brief delay or a bit of engagement, not necessarily on the very first load). Clicking it triggers the browser's native install flow. This button is purely a discoverability convenience — the browser always offers its own generic install affordance (an icon in the address bar, or a menu item) regardless of whether this button has appeared yet.

### Android (Chrome)

1. Open the PWA URL in **Chrome**.
2. Either tap **⬇ Install** in the header once it appears — or tap the three-dot menu → **Add to Home Screen** (always available, no need to wait for the button).
3. Confirm and tap **Add**.

### Desktop (Chrome / Edge)

1. Open the PWA URL.
2. Click **⬇ Install** in the header once it appears — or look for the install icon in the address bar.
3. Confirm.

### iOS (Safari)

1. Open the PWA URL in **Safari** (Chrome does not support PWA install on iOS, and `beforeinstallprompt`/the **⬇ Install** button never appear there).
2. Tap the **Share** button → **Add to Home Screen**.
3. Confirm and tap **Add**.

The installed app opens in standalone mode with no browser chrome. The Expand window entry of the More menu remains available inside the installed PWA too.

---

## Enabling Notifications

Browser notifications alert you when a session enters `waiting_input` state — identical to the Signal message but delivered as a native phone notification.

1. Open the PWA.
2. Tap **Settings** (gear icon in nav bar).
3. Tap **Request Notification Permission**.
4. Allow notifications when the browser prompts.

Notifications fire whenever any session on the connected machine transitions to `waiting_input`. The notification includes the session ID and the last prompt text.

---

## Token Authentication

By default the PWA is open to anyone who can reach the machine via Tailscale. Since Tailscale is an encrypted, authenticated overlay network this is sufficient for most setups.

If you want an additional layer of auth (e.g. you share your Tailscale network with others):

1. Add to `~/.datawatch/config.yaml`:

   ```yaml
   server:
     token: your-secret-token
   ```

2. Restart the daemon.
3. Open the PWA → Settings → enter the token in the **Bearer Token** field → **Save Token & Reconnect**.

The token is sent as a WebSocket query parameter (`?token=...`) and as an HTTP `Authorization: Bearer ...` header for API calls. It is stored in the browser's `localStorage`.

---

## Multi-Machine Setup

Each machine has its own PWA at its own Tailscale IP. Bookmark all of them in Chrome or add each to the home screen.

```
http://198.51.100.110:8080  → laptop
http://198.51.100.120:8080  → desktop
http://198.51.100.130:8080  → vps
```

Sessions from each machine are shown independently — the PWA for `laptop` only shows `laptop` sessions.

---

## Custom Port

To change the port:

```yaml
server:
  port: 9090
```

To bind only on Tailscale (not all interfaces), find your Tailscale IP and set:

```yaml
server:
  host: 100.x.x.x
  port: 8080
```

---

## TLS / HTTPS Setup

HTTPS is **required** for a full standalone PWA experience (service worker, install-to-homescreen, push notifications). Without HTTPS, "Add to Home Screen" creates a browser shortcut instead of a standalone app.

### Quick Start (self-signed cert)

```yaml
server:
  tls: true
  tls_port: 8443
  tls_auto_generate: true   # generates self-signed cert with hostname + all IPs
```

Or via any comm channel: `configure server.tls=true server.tls_auto_generate=true`

This enables **dual-port mode**: HTTP on port 8080 (redirects to HTTPS) and HTTPS on port 8443. Both ports are configurable.

### Using your own certificates

```yaml
server:
  tls: true
  tls_port: 8443
  tls_cert: /path/to/cert.pem
  tls_key: /path/to/key.pem
```

### Using Tailscale HTTPS (easiest)

If you use Tailscale, it provides valid certificates automatically:

```bash
tailscale cert hostname.your-tailnet.example.net
```

```yaml
server:
  tls: true
  tls_cert: /path/to/hostname.your-tailnet.example.net.crt
  tls_key: /path/to/hostname.your-tailnet.example.net.key
```

Access via `https://hostname.your-tailnet.example.net:8443` — no cert warnings.

### Installing the CA Certificate (self-signed only)

When using `tls_auto_generate: true`, browsers will show a certificate warning. To eliminate this and enable full PWA standalone mode, install the CA cert on your device.

**Download the certificate** from the web UI: Settings > Comms > Web Server > **Download CA Certificate (.crt)**. Or visit directly:
- PEM format: `https://your-host:8443/api/cert`
- DER format: `https://your-host:8443/api/cert?format=der`

**Android:**
1. Download the .crt (DER format) from the link above
2. Settings > Security & privacy > More security & privacy > Encryption & credentials > Install a certificate > CA certificate
3. Select the downloaded file, confirm install
4. Restart Chrome — the certificate warning should be gone

**iPhone / iPad:**
1. Download the .pem file from the link above
2. Settings > General > VPN & Device Management > tap the downloaded profile > Install
3. Settings > General > About > Certificate Trust Settings > enable full trust for the datawatch certificate
4. Restart Safari

### PWA Standalone Mode Checklist

For the PWA to install as a standalone app (no browser chrome):

1. **HTTPS enabled** — `server.tls: true`
2. **CA cert installed** on your device (or using Tailscale/valid cert)
3. **PNG icons present** — datawatch ships with 192x192 and 512x512 PNG icons in the manifest
4. Navigate to `https://your-host:8443`
5. Tap browser menu > "Add to Home Screen" or "Install app"

---

## Architecture: Why Tailscale is sufficient (without TLS)

If you don't need standalone PWA mode or push notifications, Tailscale encrypts all traffic between nodes, making plain HTTP secure:

- **Encrypted**: WireGuard's ChaCha20-Poly1305
- **Authenticated**: only your Tailscale-authenticated devices can connect
- **Direct or relayed**: tries direct peer-to-peer; falls back to DERP relay if NAT prevents it

Plain HTTP on Tailscale is equivalent to HTTPS on the public internet. TLS is only needed for browser features that require a secure context (service worker, push notifications, standalone PWA install).

---

## Troubleshooting

**Cannot reach the PWA**
- Check that `datawatch` is running: `datawatch start`
- Verify the port is correct (default 8080)
- Verify Tailscale is connected on both the server and your phone: `tailscale status`
- Check the server is not firewalled: `curl http://100.x.x.x:8080/api/sessions`

**WebSocket disconnects immediately**
- Check the token setting in Settings matches `config.yaml`
- Look at the daemon stdout for error messages

**Sessions list is empty**
- The PWA shows sessions from the machine it is connected to
- Run `datawatch session list` on the machine to verify sessions exist

**Notifications not working**
- Ensure notification permission was granted in Settings
- On Android: check that Chrome notifications are not blocked in system settings
- The PWA must be open in the background (or installed to home screen) to receive push events

**Service worker not installing**
- Open DevTools → Application → Service Workers to check registration status
- Clear the site cache and reload

**PWA still shows the old version after a datawatch upgrade**
- Upgrades normally apply themselves: the service worker is registered per release (`/sw.js?v=<release>`) with its own cache, the new worker purges the old caches and the page reloads at most once per upgrade. The page registers the versioned worker URL as soon as it loads and never the bare `/sw.js` when it knows its release, so an unchanged release installs no new worker, shows no update bar and does not reload. In DevTools → Application → Service Workers the registration URL should read `/sw.js?v=<release>`.
- If you were mid-thing (typing, terminal focused, an unsent draft) the reload is deferred — wait for the "Update available — tap to reload" banner and tap **Reload**. The bar appears only when the release the page was loaded with differs from the release the daemon reports; the idle reload that follows happens once per browser tab session, so a tab that already reloaded keeps the bar for a manual tap.
- Last resort: run `forcePWAUpdate()` in the browser console (unregisters the worker, drops its caches, reloads with bypass), or clear the site data and reload.
