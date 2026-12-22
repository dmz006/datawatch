---
docs:
  index: true
  topics: [multi-server, federation, remote-servers, pwa, aggregation, proxy, "header server button", "header server icon", "server picker", "switching servers", "three-finger swipe", "unreachable", "Showing:"]
exec_params:
  - {name: server_name, required: false, description: "Short name for the remote server (e.g. nas, prod)"}
  - {name: server_url, required: false, description: "Base URL of the remote datawatch instance (e.g. http://192.0.2.136:8080)"}
exec_steps:
  - tool: mcp__datawatch__get_version
    description: Check local daemon version
    args: {}
    read_only: true
  - tool: mcp__datawatch__backends_list
    description: List all configured backends on this instance
    args: {}
    read_only: true
---
# How-to: Multi-Server Management

Datawatch can manage and monitor multiple remote datawatch instances from a
single PWA session. You register remote servers, then switch views between
them — or select "All" to see aggregated data from every server at once.

## What it is

Five surfaces. In the web app the server choice is one **server icon button** in the fixed app header. It replaces the old dropdown and the per-page chip rows: the button opens a **Servers** window listing **All**, **This server** and every registered peer, and it is the only server selector in the app:

| Surface | What was added |
|---------|---------------|
| PWA Settings → Comms → **Remote Servers** card | Add / edit / delete / test remote server connections |
| PWA header server icon button | One compact button (server icon, a dot that shows the connection state and, on wider screens, a short name) at the upper right of the fixed app header, present on every page; a tap opens the **Servers** window, a hold of about 600 ms reconnects, and the app remembers the entry this browser picked (see [Switch between servers (header server button)](#switch-between-servers-header-server-button), below) |
| REST | `GET/POST /api/servers`, `GET/PUT/DELETE /api/servers/{name}`, `POST /api/servers/{name}/test` |
| MCP | `server_list`, `server_add`, `server_delete`, `server_test` tools |
| CLI | `datawatch server {list,add,delete,test}` |

## Base requirements

- `datawatch start` — daemon up.
- Network reachability to each remote datawatch instance.
- Token credentials for remote instances stored as secrets (use `${secret:NAME}` in server config). See [secrets-manager.md](secrets-manager.md).

> **Note**: Multi-server is distinct from Federated Observer. For peer-to-peer metrics and memory sharing, see [federated-observer.md](federated-observer.md).

## Relationship to Federated Observer

**Multi-server** and **Federated Observer** are complementary but distinct:

| | Multi-server | Federated Observer |
|-|----------------------|-------------------|
| **Direction** | This PWA actively queries remotes | Remotes push stats to this daemon |
| **Surface** | Sessions / Alerts / Automata / Observer / Dashboard | Observer view → Federated Peers card |
| **Use case** | Operate across hosts from one browser tab | Aggregate process/GPU/net telemetry |
| **Auth** | Bearer token per server | Push token per peer |

You can use both simultaneously: register a server for picking it in the
header server picker AND
configure it as a federated peer for push stats.

## Register a remote server

### PWA

1. Open **Settings → Comms → Servers**.
2. Click **+ Add server**.
3. Fill in **Name** (short slug, e.g. `nas`), **URL** (base URL including port,
   e.g. `http://192.0.2.136:8080`), and **Bearer token**.
   The example URL is a placeholder; the real URL for a given server lives in
   your operator config and is not committed to this repository.
4. Click **Test** to verify connectivity — a green toast confirms the version.
5. Click **Save**.

The server appears in the list immediately and is available in the
header server picker on every view.

### REST

```bash
# Create
curl -X POST https://localhost:8443/api/servers \
  -H "Authorization: Bearer $TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"name":"nas","url":"http://192.0.2.136:8080","token":"remote-token","enabled":true}'

# List
curl https://localhost:8443/api/servers -H "Authorization: Bearer $TOKEN"

# Get single
curl https://localhost:8443/api/servers/nas -H "Authorization: Bearer $TOKEN"

# Update
curl -X PUT https://localhost:8443/api/servers/nas \
  -H "Authorization: Bearer $TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"name":"nas","url":"http://192.0.2.136:8080","token":"new-token","enabled":true}'

# Test connectivity
curl -X POST https://localhost:8443/api/servers/nas/test \
  -H "Authorization: Bearer $TOKEN"

# Delete
curl -X DELETE https://localhost:8443/api/servers/nas \
  -H "Authorization: Bearer $TOKEN"
```

### MCP

```
server_list                       # list all registered servers
server_add name=nas url=http://... token=xxx
server_test name=nas
server_delete name=nas
```

### CLI

```bash
datawatch server list
datawatch server add --name nas --url http://192.0.2.136:8080 --token xxx
datawatch server test nas
datawatch server delete nas
```

### YAML (datawatch.yaml)

YAML-seeded servers are read-only in the UI (marked `builtin: true`). Use
them to seed servers at deploy time:

```yaml
servers:
  - name: nas
    url: http://192.0.2.136:8080
    token: ${secret:nas-token}
    enabled: true
```

`${secret:nas-token}` resolves from the secrets store at startup so you don't
store raw tokens in config files.

## Peer TLS (verified by default)

When a remote's `url` is `https://`, the daemon **verifies the remote's
certificate against the system trust store by default**. The daemon makes
the proxy calls itself (`/api/proxy/{name}/...`, health probes, the Test
button's probe), so trusting the CA in the *browser* is not enough for them
— a self-signed or private-CA remote needs one of the two per-peer options
below, or the requests fail the TLS handshake.

| Option | Effect |
|--------|--------|
| `tls_cert_fingerprint` (recommended for self-signed remotes) | Pins the remote's **leaf certificate**: the SHA-256 of that one certificate, 64 hex characters (colons and spaces ignored). With a pin, the chain is **not** checked and the leaf must match. Derive it by saving the leaf with `openssl s_client -connect <host:port>` and running `openssl x509 -noout -fingerprint -sha256 -in <leaf.pem>`. A malformed value is **rejected when saved** (REST `400` / CLI error). The pin **wins over** `tls_skip_verify` — the two cannot both be set. When the remote's leaf later changes (renewal, re-issue) the pin stops matching and the peer goes unreachable until you update it. |
| `tls_skip_verify: true` | Turns certificate verification off **for this peer only** — every other peer keeps full verification. For a self-signed/local-dev peer on a trusted network, never a production posture. Saving such a peer announces it: the create/update response carries a `warnings` array, and the daemon emits a warn-level system alert titled **Peer certificate not verified** (at most once per peer per daemon run) with the one line `<name>: this peer's certificate is not verified (tls_skip_verify is set); set tls_cert_fingerprint to pin its leaf certificate instead` (also logged). |

**Where to set it (all surfaces agree):**

| Surface | How |
|---------|-----|
| **PWA** | Settings → Comms → Servers, Add/Edit form: the **Skip TLS certificate verification** checkbox (shows the line "TLS certificate verification is disabled for this server — use only on a trusted network.") and the **Certificate fingerprint (pin)** field; the form keeps the two mutually exclusive. The Observer → Federation Peers card's add/edit peer form carries the same pair. |
| **CLI** | `datawatch server add --tls-cert-fingerprint <64-hex>` or `--tls-skip-verify` (same flags on `datawatch server update <name>`; there, omitting `--tls-cert-fingerprint` leaves the pin unchanged). `datawatch federation peer add/update` take the same flags — `--tls-cert-fingerprint` is unrelated to `--fingerprint-sync`, which opts the peer into the resource-fingerprint exchange. |
| **REST** | `tls_cert_fingerprint` / `tls_skip_verify` in the `POST`/`PUT` body on `/api/servers` (and `/api/federation/peers`); create/update responses carry the `warnings` array when applicable, and `POST /api/servers/{name}/test` surfaces it after the probe. Pin + skip together, or a malformed pin, is a `400`. |
| **YAML** | `tls_cert_fingerprint: <64-hex>` (or `tls_skip_verify: true`) on the `servers:` entry — daemon restart required (YAML entries are read-only builtins). |

**Operator review:** an `https://` remote you reached before by trusting its
CA only in the browser now needs that CA in the daemon's system trust store,
a leaf pin, or the explicit skip — and the skip is warned. Prefer the pin
(or a trusted CA) over `tls_skip_verify`; if you used the skip, watch for
the **Peer certificate not verified** alert and replace it with a pin once
the peer's certificate is stable.

## Switch between servers (header server button)

Every page has a **server button** at the upper right of the fixed app
header, as its last control (`id="serverPickerBtn"`). It replaces the old
server dropdown. It shows a server icon, a
small dot and — on screens wider than a phone (over 600 px) — the selected
server's short name (about 14 characters, then an ellipsis); on a phone only
the icon and the dot show, so the header never wraps or pushes its other
controls off screen. The full name is always in the button's tooltip and its
accessible name (**Server: \<name\>**).

The dot shows the connection state: **green** while the app is connected to the
chosen server, **amber and pulsing** while it reconnects, **red** while the
browser is offline. While the connection is down, **Offline** or **Retry #n**
appears beside the button. While connected, the dot's colour tells the choices
apart: one colour for this server, another for a remote peer, another for
**All servers**, and the warning colour when the selected peer is not
answering. Hover the dot for the state in words (**Connected**, **Offline** or
**Reconnecting (attempt n)**).

**Hold the button for about 600 ms** (move less than 10 px) to reconnect: the app
shows a short notice, checks for a new app version and closes and reopens its
connection. A tap still opens the **Servers** window; the end of a hold does not.

There are two ways to open the same **Servers** window:

| How | What to do |
|-----|-----------|
| Mouse, touch or keyboard | Press the header server button (focus it with **Tab**, then **Enter** or **Space**) |
| Three-finger swipe up | On a touch screen, put three fingers on any page and drag up by at least 64 px (the average of the three fingers is measured). It opens the same window as the button, from any page. A second swipe within half a second is ignored, and you lift your fingers and start again to repeat it |

At the top the window shows the connection state in words and two rows:

| Row | What it does |
|-----|--------------|
| **Reconnect and check for update** | Closes the window, checks for a new app version and reconnects, the same as holding the button |
| **Diagnostic console** | Closes the window and opens a pop-up with the last 50 logged events, with **Clear** and **Copy JSON** |

Below them the window has one row per choice:

| Entry | Behaviour |
|------|-----------|
| **All** | Fetch from all servers via aggregated endpoints; WebSocket stays on local |
| **This server** (labelled with this daemon's real hostname once `/api/health` resolves it; the generic **This server** word until then — never the word "Local") | Show only this daemon's data (the boot default only while this browser has no saved choice) |
| **\<name\>** | Proxy to the named remote server; REST calls go via `/api/proxy/{name}/...` |

The active row is marked with a filled dot (**●**) and the others with an empty
one (**○**); the active row is also marked as the current one for screen readers.
While a remote server is selected the window also offers **Back to
\<hostname\>**, and it always has **+ Add server** (opens Settings → Comms →
Remote Servers) and **Close**. A **?** link in its title row opens this page.

### Keyboard use and Escape

The window is a proper dialog, so it works without a mouse:

- When it opens, keyboard focus moves into it, onto the active row (or onto the
  first button if no row is active).
- **Tab** and **Shift+Tab** stay inside the window and wrap from the last
  control to the first and back; focus cannot wander to the page behind it.
- Every row, **+ Add server**, **Close** and the **?** link is a real button or
  link, so the keyboard reaches all of them; **Enter** or **Space** picks a row.
- **Escape** closes the window. So do **Close** and a click outside it.
- Picking a row switches server and closes the window.
- On close, focus returns to the header server button, and its expanded state is
  reset.

If the peer list or this server's hostname arrives while the window is open, the
rows are redrawn without taking focus away from the row you are on.

The button is shared by all pages, so **All servers** can be chosen
anywhere — but the **Observer** and **Settings** views are the two that have
no "all servers" form: while **All servers** is the active entry they are
deliberately not re-rendered, so they keep showing the single server whose
data they last rendered (operator decision, 2026-10-07). The Sessions page
has no server selector of its own any more — there is no second server select in
its toolbar; use the header button.

The active entry is remembered by the browser, per device (this browser's
local storage, under the key `dw_server_choice`; nothing is stored on the
daemon): the button follows you as you navigate between pages, and
when you reload the page or come back later the same entry is already
selected — the boot round of data fetches runs against it, so restoring the
choice costs no second refresh. A saved peer name is validated against the
server list before the app commits to it: if that peer has since been
removed or disabled, the PWA starts on **All servers** instead and keeps
that, so the stale choice does not survive the next reload. If the choice
cannot be validated against the list within a short bound at boot (this
daemon's `/api/servers` is down or slow), the PWA also starts on
**All servers** rather than holding the page open, and keeps that. (With
local storage blocked the choice simply lives in memory for the page's
lifetime, as it did before the choice was saved.) It works with any number
of registered peers — one scrolling list, so a roster of two or of two
hundred is the same control, with long names truncating instead of wrapping.

### Switch in place

Selecting an entry acts on the page you are on, immediately. Choosing a
federated host re-renders the tab you are currently looking at — Sessions,
Alerts, Automata, Observer, Settings or Dashboard — in place, against that
server:
the **Showing: \<name\>** line above the view updates to the host you
picked and the list/content becomes that host's data, without you leaving
and re-opening the view. Picking **This server** or **All servers** takes the same page
back to that view the same way.

On the **Dashboard** the switch is per panel rather than one list: each
panel re-fetches for the active host. Only the **Automata** and **Cost**
panels aggregate under **All servers** (`/api/autonomous/prds/aggregated`,
`/api/cost/aggregated`); the other panels have no aggregated variant.

> **Confirm this on your setup before relying on it.** The in-place switch
> is recorded in the [changelog](../../CHANGELOG.md) under “Switch the page
> to the chosen federated host from the server picker” (Fixed, found
> 2026-11-08), and that entry records that no live verification had been run
> when it was recorded. It is
> implemented in this tree's `internal/server/web/app.js` — `selectServer`
> re-renders the tab you're on, and the **Automata** re-render spans the
> whole tab, **Automation** sub-tab included — with PWA tests for the
> re-render. Confirm it live on a two-host setup; the checklist is the
> [Operator review](#operator-review) section below.

## Operator review

The compact header's controls — the server icon button and its status
dot, the **Servers** window, the funnel scope button and its **Scope**
window (see [The header scope button](projects-tab.md#the-header-scope-button))
— are pinned by PWA tests but a running browser is the only place to see
the layout and the colours. Before treating the compact header as
settled, check on the build in use:

- **Documentation after a merge.** If the compact header came in through a
merge, confirm the result documents the server icon button and the scope
button once each, this page and
[projects-tab.md](projects-tab.md#the-header-scope-button) still cross-link,
and the header regression tests (`app-header-*.test.js`) still pass.
- **Phone-width header.** On a phone the header no longer wraps: the
server button, the last control at the upper right, shrinks to icon and dot (its name
label hides at 600 px and below, while the row in the **Servers** window, the
**Showing: <name>** line and the tooltip still say which server is
active), the scope button stays icon-only with its small **Filter
active** badge, and the three-finger swipe still opens the same
**Servers** window at that width. On the Sessions page and on a session page
nothing wraps, overlaps or produces a horizontal scrollbar down to 320 px, with
the alert count at 0, 12, 99, **99+** or **muted**, paused or not. The Automata page
carries two more buttons (scope and identity), so the Identity wizard and the Help (?) link
sit in a **More** menu (the three-dot button, one extra tap) on every page and width. The menu
closes on a tap outside, Escape, a choice or a page change; More is hidden only on a page with no
entry. The alert count shows **99+** above 99 (the tooltip keeps the exact
number), and on every page at 600 px and narrower the **Paused** word becomes the pause icon alone, still named
"Automation work is paused" in its tooltip and accessible name. With those, the Automata page fits
at every width from 320 px with every count, paused or not, and every control
keeps a 44 px hit area.
- **Unreachable-peer dot.** While connected, the dot colours tell This server /
peer / All / unreachable apart (green / blue / light-blue / warning). With a peer
that is not answering selected, the header server button's dot turns to
the warning colour and its tooltip reads **(unreachable)**; the peer's
row stays listed and selectable in the **Servers** window (never
disabled), **All servers** and **This server** never carry the marker,
and the dot returns to its normal colour as soon as you are off the
peer that is not answering.
- **Scope button placement.** The scope button shows only on the
Automata pages, as [projects-tab.md](projects-tab.md#the-header-scope-button)
describes, and the server icon button appears on every view.

## Behaviours worth knowing

- **Re-selecting the active server is a no-op.** Choosing the entry that is
  already active does not reload the view, refetch data or reset scroll
  position and filters.
- **A real switch clears the previous server's data first.** On any
  genuine picker switch (not a no-op re-selection), the old server's
  session list is dropped before the view redraws — the tab cannot keep
  showing the previous server's sessions. Sub-pages (session detail, the
  New session form) are not re-rendered by a switch; they keep their
  contents until you leave them.
- **\<label\> (unreachable).** A peer whose background reachability check
  failed (a 4-second-capped `/api/proxy/\<name\>/api/health` probe, run once
  per peer for as long as the page stays open) keeps its row, with
  **(unreachable)** after its name — the row stays listed and selectable
  (never disabled and never hidden), and choosing it is exactly how the
  authoritative error surfaces. The marker is added to the single row of an
  open window in place (it never re-renders the whole list mid-interaction, so
  keyboard focus is not lost), and the header button's dot turns to the warning
  colour, and its tooltip reads **(unreachable)**, when the selected peer is the
  one that is not answering. **All** and **This server** are never marked.
- **Back to \<hostname\>.** Extra one-tap ways to return to local data
  (where \<hostname\> is this daemon's own name), in addition to the
  always-present **This server** entry — they all perform the same "go back
to
  local" action:
  - the error panel, when a remote server cannot be reached and no
    sessions are loaded, offers an explicit **Back to \<hostname\>**
    button;
  - the header server button's window lists **This server** and, while a
    remote server is active, a **Back to \<hostname\>** row — both go through
    the same `selectServer()` path as every other control (the Sessions
    toolbar no longer carries a server select of its own);
  - a clickable **🌐 \<name\>** indicator on the line below the Sessions toolbar,
    next to **Tree** and **History** (it lives on the Sessions page
    toolbar, not the one-line top bar) — it appears while a remote server
    is the active one and clicking it returns you to local data; it is the
    `.server-indicator` chip in `renderSessionsView` in
    `internal/server/web/app.js` (`onclick="selectServer(null)"`), covered
    by the PWA test
    `internal/server/web/app-select-server-controls.test.js`;
  - on the **Servers card** under Settings → Comms → Remote Servers, the
    row for the active remote server carries a **Back to \<hostname\>**
    button next to its Select/Connected button.
- **Showing: \<name\> header line.** Every page carries a
  **Showing: \<name\>** line above the view naming the server whose data
  is on screen: the server's hostname, or **All servers** in all-servers
  mode.

## All-servers (aggregated) mode

Selecting **All** uses two dedicated endpoints that fan out in parallel:

| View | Aggregated endpoint |
|------|---------------------|
| Sessions | `GET /api/sessions/aggregated` |
| Alerts | `GET /api/alerts/aggregated` |
| Automata | `GET /api/autonomous/prds/aggregated` |

Each item in the response carries a `server` field (e.g. `"server":"nas"`)
identifying its origin. The PWA renders a **[nas]** tag on each card.

The **Observer** and **Settings** views are the two for which selecting
**All servers** has no effect — they have no aggregated variant, so the
in-place re-render is deliberately skipped for them and they keep showing
the single server whose data they last rendered (operator decision,
2026-10-07). On the Dashboard, **All servers** aggregates per panel:
the Automata and Cost panels use the aggregated endpoints above
(`/api/autonomous/prds/aggregated`, `/api/cost/aggregated`); the other
Dashboard panels have no aggregated variant and show the selected server's
data.

## Proxy mode (specific server)

When you select a named server in the header server picker, the PWA routes
through the local
daemon's proxy:

```
GET /api/sessions  →  GET /api/proxy/{name}/sessions  →  remote /api/sessions
WS  /ws            →  WS  /api/proxy/{name}/ws         →  remote /ws
```

The proxy authenticates with the remote server's stored bearer token —
you never expose the remote token to the browser directly.

Runtime-registered servers (added via REST/MCP/CLI) are available for proxy
routing immediately. YAML-seeded servers are also proxy-reachable.

## Version skew between a primary and its peers

A federated peer's daemon can run a different release than the daemon
serving this page (the primary). The PWA makes that difference visible
without changing behavior:

- **Version-skew note on the About page.** While a peer is selected,
  **Settings → About** reads the version from the *peer's* daemon (through
  the local proxy). If the peer reports a different build than the primary,
  an informational note appears under the version line: "This server is
  running vX, a different release than vY, the one serving this page.
  Behavior is unchanged and no reload is needed." The note is hidden while
  the two builds match or while you are looking at the local server.
- **Switching servers never reloads the page.** Each server's reported
  version is recorded under that server's own key. A version seen for the
  first time on a given server is only recorded — it is never read as an
  update. So selecting a peer whose build differs from the primary's, and
  switching back to local, fire no reload and no prompt (the page itself is
  only ever served by the primary; nothing about the switch reloads it).
- **When the update prompt appears.** The "Update available — tap to
  reload" banner (and the automatic reload that follows once you are
  idle), shown at most once per version change, fires when the selected
  server reports a *different* build than the one last recorded for *that
  server*. That can be the primary reporting a newer build while you are
  on it, or a selected peer whose own daemon changed builds while that
  peer was the active server. A peer that merely runs a different release
  from the primary does not trigger it: only a version change attributed
  to that server does.
- **What the `Showing: <server>` line means.** The About, General,
  Plugins, Comms, Compute and Automata settings tabs each carry a
  "Showing:" line. It names the daemon whose data those tabs actually
  display: the peer's name when a peer is selected, the local hostname when
  you are viewing the local server. When it shows a peer's name, the rows
  below it — version, plugins, config, comms, compute, automata — describe
  *that* peer, not your local daemon.

What to do: keep the status quo and align the versions on your own
schedule. Both daemons keep working across the release difference, so the
skew note is informational rather than an error. When it suits your
rollout, upgrade whichever side is older — the peer to the primary's
release, or the primary forward — and the note disappears the next time
the About tab sees two matching builds.

## Troubleshooting

**Test button returns red / error toast**
- Verify the URL is reachable from the browser (not just from the daemon host).
- Check that the remote bearer token matches what the remote daemon is configured with.
- If using TLS: the daemon verifies the remote's certificate against its
  system trust store (browser trust does not cover the daemon's proxy
calls) — trust the CA on the daemon host, pin the leaf with
  `tls_cert_fingerprint`, or explicitly set `tls_skip_verify: true`
  (announced with a warning); see [Peer TLS (verified by default)](#peer-tls-verified-by-default).

**[remote] badge missing on aggregated cards**
- The remote server may be offline; the aggregated endpoint skips unreachable
  servers and returns only what succeeded.

**Proxy 502 / 504**
- The daemon can reach the remote (test passes) but a specific API call is
  failing. Check the remote daemon's log: `datawatch logs --tail 50`.

**YAML-seeded servers show "read-only"**
- This is intentional. Builtin entries can't be deleted via the UI; remove
  them from `datawatch.yaml` and restart.

## See also

- [`howto/federated-observer.md`](federated-observer.md) — push-based peer stats aggregation
- [`howto/federation-fingerprint.md`](federation-fingerprint.md) — the `fingerprint-sync` per-peer flag (distinct from the `tls_cert_fingerprint` pin)
- [`howto/secrets-manager.md`](secrets-manager.md) — store remote bearer tokens as `${secret:...}` refs
- [`howto/daemon-operations.md`](daemon-operations.md) — start / configure remote instances
- [`architecture-overview.md`](../architecture-overview.md) — how proxy routing and server store fit together
