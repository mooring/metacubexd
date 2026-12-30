# mxserver — your own MetaCubeXD-style server, in Go

A single Go binary that gives you the "MetaCubeXD server" feature set on
Windows, macOS and Linux, without the TypeScript project:

- supervises the official **mihomo** binary as a child process (sidecar)
- serves the **prebuilt MetaCubeXD web UI** (static files, no TS toolchain)
- adds the control layer mihomo's API doesn't have:
  - **profile store** — create / upload / delete named profiles
  - **profile switching** — activate = render config, validate with
    `mihomo -t`, hot-reload the running kernel (restart as fallback),
    roll back on an invalid config
  - **subscription import** by URL (fetched with a `clash.meta` UA)
  - **append rules** — per-profile override rules stored as plain text and
    prepended at activation, so they survive subscription refreshes;
    appending to the active profile re-activates it automatically
  - **global rules extend** — Clash Verge-style prepend/append/delete
    lists applied to every profile, edited on the dashboard's Extend page
  - **global config overrides** — Config-page settings that apply over
    every profile at render time and survive reloads/restarts
  - **keyword + protocol auto-switch** — per-group automatic node
    selection scoped to exactly the dashboard-filtered subset
  - **kernel version management** — download/switch mihomo releases
    per platform from the dashboard. Official linux/darwin amd64 builds
    need x86-64-v3 (AVX2/FMA): on an older CPU the switch is refused
    with the reason, so put an extracted
    `mihomo-linux-amd64-compatible-<version>.gz` binary in place instead
  - **in-place UI updates** — fork UI bundles from GitHub Releases,
    swapped in while running (see "Updating" below)

The browser keeps talking to mihomo's own API (`external-controller`) for
node selection, connections, live rules and logs — that's the dashboard's
job and it already does it well.

## Layout

```
mxserver/
  main.go            entry point only — the implementation is under src/
  src/               one package per module (stdlib + gopkg.in/yaml.v3):
    server/            HTTP API, routing, activation orchestration, entry point
    kernel/            mihomo sidecar supervision (incl. root-helper mode)
    kernelver/         kernel version list / download / switching
    profiles/          profile store + subscription import
    render/            config composition (extend + overrides + autoswitch + defaults)
    extend/            global extend store (prepend / append / delete)
    overrides/         global config-overrides store
    autoswitch/        per-group keyword/protocol auto-switch
    geosite/           geosite.dat parser + search
    rootkernel/        root-kernel helper detection + sudoers specification
    uiupdate/          in-place UI bundle update from GitHub Releases
    util/              YAML node helpers, JSON/log plumbing
  mxserver-bin       compiled linux/amd64 binary (rebuild: go build -ldflags "-s -w" -buildvcs=false -trimpath -o mxserver-bin .)
  bin/mihomo         mihomo v1.19.34 linux/amd64 (replace with your arch/version)
  ui/                prebuilt MetaCubeXD (gh-pages build)
  profiles/          your profile store (empty in git; profiles are never committed)
  data/              created at runtime: config.yaml, active.txt, mihomo.log, geo caches
  mxserver.service   systemd unit (installed layout, see below)
  mxserver.openrc    OpenRC init script for Alpine (same layout)
  installer/         Windows setup.exe (NSIS script + build-setup.sh)
```

## Run

```sh
cd mxserver
CONTROL_TOKEN=$(openssl rand -hex 24) CLASH_SECRET=$(openssl rand -hex 24) \
  ./mxserver-bin -mihomo ./bin/mihomo
```

- UI + control API: `http://<host>:8080/`
- In the dashboard's connect form, point it at `http://<host>:9090` with the
  `CLASH_SECRET` as the secret. mxserver injects that secret (and the
  controller address) into every activated config, overriding whatever the
  profile file itself says.
- If the tokens are not set in the environment, mxserver generates them and
  prints them once in its startup log.
- With no profile active yet, the kernel still starts — on an
  API-only bootstrap config (no proxy ports, no TUN, no rules) — so
  the dashboard can connect and log in on a fresh install; import a
  profile and activate it to start the core on it.
- Config-page settings (mode, ports, DNS, sniffer, TUN, ...) are
  global, not per-subscription: they are stored in
  `data/config-overrides.yaml` and applied over every profile at
  render time, so they survive profile switches, subscription
  refreshes, config reloads and kernel restarts. Stored profiles
  are never modified by config-page edits.
- First activation downloads the GeoIP database into `data/` (the kernel
  does this itself); on restricted networks, drop a `geoip.metadb` there
  manually.

Flags: `-addr :8080`, `-data ./data`, `-profiles ./profiles`, `-ui ./ui`,
`-mihomo <path>`, `-api-addr 127.0.0.1:9090`, `-validate=true`,
`-autostart=true`, `-env <path>`. Every flag has an env equivalent
(`MX_ADDR`, `MX_DATA`, `MX_PROFILES`, `MX_UI`, `MIHOMO_BIN`,
`CLASH_API_ADDR`, `MX_ENV_FILE`). The kernel API binds loopback by
default; mxserver reverse-proxies it same-origin at `/api/kernel`
(HTTP + WebSocket, kernel secret still required) and `config.js`
points the dashboard there, so only the UI port needs exposing.
Set `CLASH_API_ADDR=0.0.0.0:9090` in `mxserver.env` only when a
browser must reach the kernel directly on 9090.

The env file (`mxserver.env`: `MX_ADDR`, `CONTROL_TOKEN`,
`CLASH_SECRET`; LF or CRLF both parse) is searched at the
`-env`/`MX_ENV_FILE` path first, then next to the executable, then
the Windows per-user root, then the parent of the `-data`
directory; mxserver logs which file it loaded and warns loudly when
none is found (tokens are then generated for that run only). File
values are **authoritative over inherited environment** — a stale
`CLASH_SECRET` in the Windows machine/user environment cannot
shadow the file. The Windows service is registered with an
explicit `-env` path, because as LocalSystem per-user resolution
differs from the installing user. Editing the env file does not
need a service restart: every kernel (re)start render and every
profile activation re-reads it first, so a core restart from the
dashboard applies a new secret/token. And the env secret always
wins over a stale rendered config: on every render path (success,
broken profile, bootstrap) `config.yaml`'s
`secret:`/`external-controller:` are force-synced from the env
before the kernel starts, so dashboard login with the env secret
always works. On Linux/macOS the env file lives at
`/var/lib/mihomo-server/mxserver.env`; on Windows at
`%AppData%\mxserver\mxserver.env`.

## Control API

All endpoints except health need `Authorization: Bearer <CONTROL_TOKEN>`.

| Method  | Path                                       | Body / notes                                    |
| ------- | ------------------------------------------ | ----------------------------------------------- |
| GET     | `/api/control/health`                      | no auth                                         |
| GET     | `/api/control/status`                      | kernel pid, active profile                      |
| GET     | `/api/control/profiles`                    | list                                            |
| PUT     | `/api/control/profiles/{name}`             | raw YAML body; stored as-is                     |
| DELETE  | `/api/control/profiles/{name}`             | refuses to delete the active one                |
| POST    | `/api/control/profiles/import-url`         | `{"name": "...", "url": "https://..."}`         |
| POST    | `/api/control/profiles/{name}/activate`    | validate + hot-reload                           |
| GET     | `/api/control/profiles/{name}/rules`       | current override rules                          |
| PUT     | `/api/control/profiles/{name}/rules`       | `{"rules": ["...", "..."]}` replace all         |
| POST    | `/api/control/profiles/{name}/rules`       | `{"rule": "DOMAIN-SUFFIX,x.com,DIRECT"}` append |
| POST    | `/api/control/kernel/start\|stop\|restart` |                                                 |
| GET/PUT | `/api/control/extend`                      | global prepend/append/delete rule lists         |
| GET/PUT | `/api/control/autoswitch`                  | per-group keyword/protocol auto-switch          |
| GET     | `/api/control/kernel/versions`             | bundled + managed + recent stable tags          |
| POST    | `/api/control/kernel/switch`               | `{"version": "vX.Y.Z"}` download + switch       |
| POST    | `/api/control/geo/update`                  | refresh geodata files                           |
| GET     | `/api/control/geosite/search?domain=`      | GeoSite categories matching a domain            |
| GET     | `/api/control/geosite/names?q=`            | GeoSite category name search                    |
| GET     | `/api/control/geosite/domains?name=&page=` | paginated domains of a category                 |
| GET     | `/api/control/ui/update-check`             | current vs latest fork UI bundle                |
| POST    | `/api/control/ui/update`                   | download + verify + swap UI bundle in place     |     |

Appending/replacing rules on the **active** profile re-activates it, so the
change is live in the kernel within a second (verified: the rule shows up in
mihomo's `GET /rules`).

## Dashboard management UI

mxserver also speaks the dashboard's own agent contract, so the bundled
MetaCubeXD UI gains its **Profiles** and **Control** pages when served
from mxserver — no separate agent needed:

- `GET /config.js` is served dynamically with the control token, so the
  management UI unlocks automatically for anyone who can load the
  dashboard (the all-in-one model the UI was built for). The token still
  gates every API call.
- `GET /api/control/info` reports the features mxserver implements:
  `profiles`, `kernel-control`, `logs-sse`, `kernel-version`,
  `geo-assets`, `geosite-search`, `runtime-config`, `tun`,
  `config-sections`, `config-overrides`, `extend`, `autoswitch`,
  `ui-update`, and — on macOS and Linux — `root-kernel`.
  Unimplemented features (system proxy, WebDAV backup, the visual
  config editor) stay hidden in the UI.
- Render-time defaults: every rendered config gets `allow-lan: true`,
  `unified-delay: true` and a TUN block (`enable: true`,
  `stack: mixed`, plus `auto-route` / `auto-detect-interface` when the
  block is created) wherever the profile itself does not set the key.
  Values a profile sets explicitly always win — a stored
  `tun.enable: false` from the TUN switch stays off.
- Global rules extend (Clash Verge style): `GET/PUT
/api/control/extend` manages `<data>/extend.yaml`
  (`{prepend, append, delete}`), applied to every profile when its
  config is rendered — prepend rules first, then the profile's
  per-profile override rules, then the profile's own rules minus
  exact matches of the delete list, then append rules. Saving
  re-applies the active profile. The dashboard gains an **Extend**
  page (sidebar): a Clash Verge-style structured editor with
  Prepend/Append/Delete tabs (add/edit/reorder rows, policy
  suggestions from the active profile with free-text entry kept),
  all 37 mihomo rule types in a searchable picker with one-line
  definitions plus a foldable reference table, structured parsing
  of logic rules (AND/OR/NOT/SUB-RULE; unparseable lines stay raw
  and are preserved verbatim), per-list search, pagination, column
  sorting with MATCH rows pinned last, new rules inserted first,
  an Advanced raw-text mode with copy buttons, and a Geo dialog
  that searches `geosite.dat` by domain or category name and lists
  a category's domains paginated (type/domain/attributes).
- Per-group keyword auto-switch: `GET/PUT /api/control/autoswitch`
  manages `<data>/autoswitch.yaml` (`{groups: {<name>: {keyword,
enabled, protocols}}}`). The keyword is the text of the group's
  find box on the Proxies page (case-insensitive substring, `|`
  separates alternatives); `protocols` are the group's protocol
  filter tokens (`udp|xudp|tfo`, `type:<lowercase type>`) from the
  group's funnel popup. An enabled group is rendered as a `url-test`
  group over only the members matching BOTH (tolerance 100 ms,
  interval 180 s, timeout 5 s, 3 failed checks to drop a node) — so
  the kernel's automatic selection runs inside the same subset the
  dashboard's keyword + protocol filters show. Protocol facts are
  resolved from the profile at render time, mirroring the kernel's
  reported values (udp: explicit flag, always true for
  hysteria/hysteria2/tuic, always false for http/wireguard; xudp:
  the packet-encoding choice — vless true unless `packetaddr`,
  vmess only with `packet-encoding: xudp`, everything else false;
  group members roll up udp only). Protocol scoping applies to
  groups with an explicit member list; provider-fed groups keep
  keyword-only scoping (mihomo's group `filter` is name-based). A
  group that is already automatic keeps its own health-check
  tuning and only its membership is restricted, and a selection
  matching nothing leaves the group untouched. Stored profiles are
  never modified. The Proxies page shows a toggle beside each
  group's find box and a keyword-coverage bar (matched/total)
  under the group header; while a group has an auto-switch entry,
  its protocol popup edits sync to the agent (debounced) and
  re-render the group.
- Proxies page (fork UI): UDP and XUDP are shown as separate
  indicators in every list/card/table/tooltip — never merged.
  Protocol filters exist globally (Config page) and per group (a
  funnel popup listing only the protocols present in that group);
  Jump to current / Switch to Recommended / Restore act on the
  filtered list. Table mode sorts by clicking column headers. The
  Config page also has a global font-size setting (0.7–2.0 rem,
  scaling text and containers together); the UI ships in eight
  locales.
- Config edits in the dashboard are saved, not just hot-applied:
  `GET/PUT /api/control/config/section` reads/updates one top-level
  section of the active profile (map values merge like a mihomo
  PATCH, so partial saves can't drop sibling fields; `value: null`
  deletes the key). The
  config page's PATCH-then-persist flow sends `restart: false` (the
  change is already live); a plain PUT re-activates the profile with
  one kernel restart. Saved sections are re-rendered into the running
  config on every kernel start, so a restart restores them.
- The kernel supervisor does not fake success: `Start` waits until
  the kernel actually answers its API and fails with the kernel log
  tail otherwise (e.g. the port is held). At boot, a mihomo orphaned
  by a previous mxserver that was killed without its shutdown hook
  (SIGKILL/OOM) is detected by it answering with our secret and is
  killed, so the dashboard never reads a stale kernel's proxies
  while another profile shows active. A listener with a different
  secret is a foreign mihomo — left alone, with a logged warning. `GET/POST /api/control/tun` does the same for
  the TUN toggle — it writes the `tun:` block into the active profile
  and restarts the kernel (mxserver has no privileged helper; the
  kernel runs with the server's own privileges).
- Profiles in the UI's shapes: `GET/POST /api/control/profiles`,
  `GET/PUT/DELETE /api/control/profiles/{id}` (PUT takes a JSON update;
  a raw YAML body still works), `POST /api/control/profiles/import`
  (`{"url": "...", "name": "..."}` — name optional),
  `.../{id}/duplicate|refresh|refresh-and-activate|validate|activate`.
  Imported subscriptions remember their URL in a `<name>.meta.json`
  sidecar, which powers refresh and the subscription-usage card.
- Kernel in the UI's shapes: `GET /api/control/kernel/status`,
  `POST /api/control/kernel/start|stop|restart|rollback|recover`
  (rollback restores the `config.yaml.bak` left by the previous
  activation; recover resets to a minimal direct-only config),
  `GET /api/control/kernel/logs` (SSE stream of the kernel log; accepts
  `?token=` because EventSource cannot send headers).
- `POST /api/control/geo/update` refreshes the geodata files;
  `GET /api/control/config/runtime` returns the running config as YAML.
- UI update: `GET /api/control/ui/update-check` compares the served
  bundle's `ui-version.txt` against the newest stable `ui-v*`
  GitHub Release of the fork; `POST /api/control/ui/update`
  downloads that release's `ui.zip`, verifies its sha256 against
  the release's `version.json`, and swaps it into the UI dir while
  running (previous bundle kept as `ui.bak`). Source overrides:
  `MX_UI_RELEASES_URL` (Releases API list URL), `MX_UI_UPDATE_URL`
  (bare `version.json` manifest URL, bypasses the Releases API).
- Kernel versions: `GET /api/control/kernel/versions` lists the
  bundled kernel, managed downloads and recent stable release tags
  (GitHub API, cached 30 min); `POST /api/control/kernel/switch`
  (`{"version": "vX.Y.Z"}`) downloads that release if needed (GitHub
  direct, public mirror prefixes as fallback; the binary is verified
  to report the requested version before it is installed), swaps it
  in and restarts the kernel. Managed kernels live in
  `<data>/kernels/`; the choice is persisted in `<data>/kernel.txt`
  and re-applied on startup. Switching back to the bundled version
  needs no download.

## Install (system-wide)

### Homebrew (macOS, via tap)

```sh
brew tap mooring/tap
brew install mxserver
brew services start mxserver
```

The tap formula installs the release binary + dashboard UI for
your architecture (arm64/amd64) and registers mxserver as a
launchd service. Upgrade with `brew upgrade mxserver`; state and
`mxserver.env` are preserved across upgrades. Dashboard:
<http://127.0.0.1:8081> (log in with the `CONTROL_TOKEN` from the
env file; the kernel secret is `CLASH_SECRET` in the same file).

Prebuilt archives for Windows/Linux/macOS/FreeBSD (amd64 + arm64) and the
Windows `setup.exe` are on the
[GitHub Releases](https://github.com/mooring/metacubexd/releases)
page (`mxserver-v*`).

### From source

From the repo root, as root on Linux — on macOS as your login
user (the target sudo's only the steps that need it):

```sh
make install          # Bun workspace deps (fresh clone only)
make install-server   # build + install mxserver
```

`make install-server` installs:

- binaries: `/usr/local/bin/mxserver` and `/usr/local/bin/mihomo`
- state under `/var/lib/mihomo-server/`: `ui/` (dashboard built from
  this tree), `data/` (seeded with `geoip.metadb` + `geosite.dat`),
  `profiles/`, and `mxserver.env` — generated once with random
  `CONTROL_TOKEN` / `CLASH_SECRET` and `MX_ADDR=:8081`, mode 600,
  never overwritten on reinstall. The `CLASH_SECRET` in it is the
  dashboard password.
- the init service for the detected platform: systemd
  (`/etc/systemd/system/mxserver.service`), OpenRC on Alpine
  (`/etc/init.d/mxserver`), or launchd on macOS — a per-user
  LaunchAgent (`~/Library/LaunchAgents/com.metacubexd.mxserver.plist`,
  rendered from `mxserver.plist` in this directory with the paths
  and the tokens from `mxserver.env` baked in, mode 600).

On macOS, `make install-server` automatically stops and unloads an existing
LaunchAgent before replacing the installed files, then loads the new agent.
No manual launchctl command is needed. A `DESTDIR` install only stages files.

On Linux, enable it after installation:

```sh
# systemd
sudo systemctl enable --now mxserver
# Alpine / OpenRC
sudo rc-update add mxserver default && sudo rc-service mxserver start
```

On macOS, run `make install-server` as your login user (not under
sudo as a whole): it uses sudo only to install the binaries into
`/usr/local/bin` and to create `/var/lib/mihomo-server`, which it
then chowns to your user, so the agent and everything under the
state dir are yours. The agent runs unprivileged — the dashboard,
API and proxy ports work, but mihomo's TUN device needs root.

For TUN where mxserver runs unprivileged there is **root kernel
mode** (Config page → TUN section → "Run Kernel as Root" →
[how to]). mxserver itself stays unprivileged and never holds
your password; instead the kernel is launched as root through one
fixed-path helper (root-owned, start/stop/status only, every path
a fixed constant — `/Library/PrivilegedHelperTools/mxserver-kernel-helper`
on macOS, `/usr/local/libexec/mxserver-kernel-helper` on Linux),
granted by exactly one line in `/etc/sudoers.d/mxserver`:

```
<user> ALL=(root) NOPASSWD: <helper> start, <helper> stop, <helper> status
```

Exact path, exact commands, no wildcards, nothing else.
`make install-server` installs both files (the sudoers file is
visudo-checked first); the Config page's how-to dialog collects
the live mxserver/mihomo/data paths, generates this same line
from them, shows the one-time install commands in a log-style
area with copy buttons, and lists the server's detection results
(helper file, grant probe, mode, kernel state) with a re-check
button. `GET/POST /api/control/kernel/root-helper` reports and
flips the mode; the choice persists in `<data>/kernel-root.txt`
and the kernel restarts in the new mode. Root mode always runs
`/usr/local/bin/mihomo` with the standard data dir — it refuses
a managed kernel download or custom paths rather than silently
running something else. On Linux the system service already runs
as root, so the mode matters for user-level (`systemd --user`)
installs, where the same helper and scripts work unchanged.

Paths are overridable: `make install-server PREFIX=/usr
STATE_DIR=/srv/mxserver`, and `DESTDIR=<dir>` stages the whole
layout (the platform's service file included) without touching
the init system.
`make uninstall-server` removes the binaries, UI and service files
but keeps `data/`, `profiles/` and `mxserver.env`.

## systemd / OpenRC / launchd

The unit files (`mxserver.service`, `mxserver.openrc`,
`mxserver.plist`) assume the installed layout above: binaries in
`/usr/local/bin`, state in `/var/lib/mihomo-server`, tokens in
`/var/lib/mihomo-server/mxserver.env` (mode 600). To run a service
by hand from a checkout instead, copy the unit, adjust the paths,
and point `EnvironmentFile` / the env source at your own env file.

On macOS the service is a LaunchAgent controlled with launchctl
in your own gui domain (the plist label is
`com.metacubexd.mxserver`): `bootstrap gui/$(id -u) <plist>`
starts it, `kickstart -k gui/$(id -u)/com.metacubexd.mxserver`
restarts it, `bootout gui/$(id -u)/com.metacubexd.mxserver` stops
and unloads it. `make uninstall-server` boots the agent out
before removing the plist. `make install-server` also boots out an existing
agent before replacing its files, then bootstraps the newly installed plist.
The plist is re-rendered from `mxserver.env` on every install, so token
changes take effect on reinstall without a separate kickstart.

## Windows

`installer/build-setup.sh` produces `mxserver-setup.exe` (needs Go,
curl, python3 and NSIS 3 `makensis`): one installer packing
`mxserver.exe`, `mihomo.exe` + `wintun.dll` (for TUN) and the UI.

The installer defaults to `%ProgramFiles%\mxserver\` for the
binaries and UI (`mxserver.exe`, `mihomo.exe`, `wintun.dll`,
`ui\`); state stays per-user under `%AppData%\mxserver\`
(`data\`, `profiles\`, plus `mxserver.env` with random tokens on
`:8081`, generated once and kept across upgrades) regardless of
the install dir, and upgrades remember the previous install dir.
Firewall rules are added for both binaries. An options-page
checkbox (default on) registers mxserver as an auto-start Windows
service; the service runs as LocalSystem — so mihomo can create
the TUN device — with explicit paths for both roots (`-data`,
`-profiles`, `-env` into `%AppData%\mxserver`; `-ui`, `-mihomo`
next to `mxserver.exe`), so a custom install dir cannot split the
service away from its env file. Re-running the installer
re-registers an existing service with the current paths. Uncheck
it to run `mxserver.exe`
manually instead (TUN then needs an elevated prompt; the
root-kernel helper is a macOS/Linux feature and is not used on
Windows). The same registration is available by hand from an
elevated prompt:

```
mxserver.exe service install|uninstall|start|stop|status
mxserver.exe init-env [path]   # write mxserver.env once
```

Dashboard: http://127.0.0.1:8081. Kernel version switching from
the dashboard works on Windows too: the downloader fetches the
platform asset (`mihomo-windows-<arch>-<version>.zip`, extracted
to `data\kernels\mihomo-<version>.exe`; `.gz` elsewhere), verifies
it reports the requested version, and switches to it.
Orphaned-kernel reclaim works on Windows too (the listener pid is
found via the IP Helper API), so a mihomo left behind by a crashed
or restarted service is killed at startup exactly as on Linux —
only ever after it answered with our secret; a foreign mihomo is
left alone with a warning.

## Updating

The dashboard UI updates **in place while mxserver runs** — Windows,
macOS and Linux alike, no repack or reinstall. When the fork
publishes a new UI bundle as a GitHub Release (tag `ui-vX.Y.Z`,
assets `version.json` + `ui.zip`, built by the `ui-release`
Actions workflow), the panel version badge in the sidebar shows an
update
ping; clicking it downloads the bundle through mxserver, verifies
its sha256, swaps it into the UI directory (previous bundle kept as
`ui.bak` beside it) and reloads the page. The bundle is always this
fork's own build — never upstream stock, which would lose the
Extend page, auto-switch and root-kernel UI. Kernel updates work
the same way from the Control page. Only mxserver itself (the Go
binary) still updates by redeploying: `git pull && make
install-server` on macOS/Linux, a new `mxserver-setup.exe` on
Windows — and an install from before the `ui-update` feature needs
that one last redeploy before in-place UI updates light up.

## Security notes

- Trusted LAN only, or put a TLS reverse proxy in front. The control API
  requires the token and the mihomo API requires the secret — but note
  `/config.js` hands the control token to anyone who can load the
  dashboard, so treat "can open the dashboard" as "can manage profiles
  and the kernel".
- Don't expose 8080/9090 to the public internet as-is.

## Known limits (v1)

- One kernel, one active profile at a time (same model as MetaCubeXD).
- Subscription import goes out directly from the server — a subscription
  behind a Cloudflare bot wall will fail from a datacenter IP, same as
  everywhere else. Upload those profiles as files instead (PUT endpoint).
- Activation re-renders the config through a YAML round-trip: comments in
  the _generated_ `data/config.yaml` are lost. Your stored profile files
  are never rewritten.
