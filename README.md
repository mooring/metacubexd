<div align="center">

# metacubexd

**Mihomo Dashboard, The Official One, XD**

A modern, beautiful, and fully-featured web dashboard for [Mihomo](https://github.com/MetaCubeX/mihomo) (Clash Meta).

[![stars](https://img.shields.io/github/stars/metacubex/metacubexd?style=for-the-badge&color=orange)](https://github.com/metacubex/metacubexd/stargazers)
[![downloads](https://img.shields.io/github/downloads/metacubex/metacubexd/total?style=for-the-badge)](https://github.com/metacubex/metacubexd/releases)
[![build](https://img.shields.io/github/actions/workflow/status/metacubex/metacubexd/release.yml?style=for-the-badge)](https://github.com/metacubex/metacubexd/actions)
[![license](https://img.shields.io/github/license/metacubex/metacubexd?style=for-the-badge)](./LICENSE)
[![pr-closed](https://img.shields.io/github/issues-pr-closed/metacubex/metacubexd?style=for-the-badge)](https://github.com/metacubex/metacubexd/pulls)
[![last-commit](https://img.shields.io/github/last-commit/metacubex/metacubexd?style=for-the-badge)](https://github.com/metacubex/metacubexd/commits)

**[Live Demo](https://d.metacubex.one)**

</div>

---

## ⚡ Quick Start

**Just want to try it?** Open **[https://d.metacubex.one](https://d.metacubex.one)** and enter your mihomo address + secret.

---

## ✨ Features

- 📊 Real-time traffic monitoring and statistics
- 🔄 Proxy group management with latency testing
- 📡 Connection tracking and management
- 📋 Rule viewer with search functionality
- 📝 Live log streaming
- 🎨 32 selectable themes with user color overrides
- 📱 Fully responsive design for mobile devices
- 🌐 Eight languages: English, 简体中文, Русский, 日本語, 한국어, Français, فارسی, العربية

## 🖼️ Preview

<details>
<summary><b>Desktop Screenshots</b></summary>

|                           Overview                            |                           Proxies                           |
| :-----------------------------------------------------------: | :---------------------------------------------------------: |
| <img src="docs/pc/overview.png" alt="overview" width="400" /> | <img src="docs/pc/proxies.png" alt="proxies" width="400" /> |

|                             Connections                             |                          Rules                          |
| :-----------------------------------------------------------------: | :-----------------------------------------------------: |
| <img src="docs/pc/connections.png" alt="connections" width="400" /> | <img src="docs/pc/rules.png" alt="rules" width="400" /> |

|                         Logs                          |                          Config                           |
| :---------------------------------------------------: | :-------------------------------------------------------: |
| <img src="docs/pc/logs.png" alt="logs" width="400" /> | <img src="docs/pc/config.png" alt="config" width="400" /> |

</details>

## 🛠️ This fork: mxserver + custom features

This is a fork of MetaCubeXD that turns the dashboard into an
all-in-one server. The custom half lives in
[`mihomo-server/`](mihomo-server/README.md): **mxserver**, a single Go
binary that supervises the mihomo kernel as a sidecar, serves this
dashboard, and adds the management layer mihomo's API doesn't have.
Everything below is fork-only; upstream releases are merged in
regularly and the custom pages are always kept.

- **Runs everywhere**: Windows `setup.exe` (binaries/UI default to
  `%ProgramFiles%\mxserver`, state — data/profiles/`mxserver.env` —
  per-user in `%AppData%\mxserver`, optional auto-start LocalSystem
  service so TUN works), macOS LaunchAgent, Linux systemd/OpenRC.
- **Profiles page**: store, import (URL or file), switch and refresh
  subscriptions; activation renders + validates (`mihomo -t`) +
  hot-reloads with rollback on a bad config.
- **Control page**: kernel start/stop/restart/rollback/recover,
  per-platform kernel version download & switching (incl. Windows
  zip assets), geo-assets update, orphaned-kernel reclaim.
- **Extend page**: Clash Verge-style structured rule editor —
  prepend/append/delete tabs applied to every profile, all 37 mihomo
  rule types with definitions and a reference table, logic rules
  (AND/OR/NOT/SUB-RULE), search, pagination, column sorting (MATCH
  pinned last), Advanced raw-text mode, and a GeoSite search dialog
  (domain/geoname lookup with paginated domain lists).
- **Global config overrides**: Config-page settings save immediately
  and apply over every profile at render time, surviving reloads,
  restarts and subscription refreshes. Includes the TUN section and,
  on macOS/Linux, a **Run Kernel as Root** mode via one fixed-path
  helper granted by a single exact sudoers line — mxserver itself
  stays unprivileged and never holds your password.
- **Proxies**: UDP and XUDP shown separately everywhere; protocol
  filters (global + per-group dynamic funnel); keyword +
  protocol-scoped **auto-switch** that renders the group as a
  `url-test` over exactly the filtered subset, with a coverage tag;
  filtered-list actions; table mode with header sorting.
- **In-place UI updates**: fork UI bundles are published as GitHub
  Releases (`ui-v*` tags, Actions-built `ui.zip` + `version.json`,
  sha256-verified). The version badge shows a ping, and one click
  downloads, verifies and swaps the UI while mxserver keeps running
  — Windows, macOS and Linux, no repack or reinstall, previous
  bundle kept for rollback.
- **Polish**: global font-size setting (0.7–2.0 rem), eight locales,
  and env-secret handling that always wins — the env file is
  authoritative over inherited environment, re-read on core restart,
  and its secret is force-synced into `config.yaml` on every render
  path, so dashboard login with the env secret always works.

See [`mihomo-server/README.md`](mihomo-server/README.md) for install
instructions (Windows/macOS/Linux), the control API, root-kernel
mode, updating, and security notes. 简体中文:
[`README.zh-CN.md`](README.zh-CN.md) ·
[`mihomo-server/README.zh-CN.md`](mihomo-server/README.zh-CN.md).

<details>
<summary><b>Custom pages (fork)</b></summary>

|                           Extend                            |                           Profiles                           |
| :---------------------------------------------------------: | :-----------------------------------------------------------: |
| <img src="docs/pc/extend.png" alt="extend" width="400" /> | <img src="docs/pc/profiles.png" alt="profiles" width="400" /> |

|                           Control                            |
| :----------------------------------------------------------: |
| <img src="docs/pc/control.png" alt="control" width="400" /> |

</details>

## 🔗 Official Sites

Use one of these official hosted-panel deployments:

| Site             | URL                                    |
| :--------------- | :------------------------------------- |
| Primary          | https://d.metacubex.one                |
| GitHub Pages     | https://metacubex.github.io/metacubexd |
| Cloudflare Pages | https://metacubexd.pages.dev           |

## 🚀 Deployment

metacubexd is a **hosted panel**: static web assets that point at a mihomo
you run yourself. The kernel-control and profile features need a control
agent next to the kernel — see the Go implementation in the
`mihomo-server/` directory of this repo.

### Hosted Panel (point at your own mihomo)

Enable and protect the external controller in your mihomo `config.yaml`:

```yaml
external-controller: 0.0.0.0:9090
secret: 'replace-with-a-strong-secret'
```

Binding to `0.0.0.0` exposes the controller on every interface. Restrict it
with a firewall, use a strong secret, and configure
[`external-controller-cors`](#unable-to-connect-to-backend-when-self-hosting-cors)
for the exact dashboard origin.

Then open one of the official hosted sites listed above and enter your mihomo
`{url, secret}`, or self-host the static assets via `external-ui`:

```shell
# Clone the prebuilt gh-pages branch
git clone https://github.com/metacubex/metacubexd.git -b gh-pages /etc/mihomo/ui

# Set external-ui in your config:
#   external-ui: /etc/mihomo/ui

# Update to the latest build later:
git -C /etc/mihomo/ui pull -r
```

For a safe starting point for the separately managed kernel, see the
[minimal Mihomo configuration example](./docs/config.yaml). Review its network
settings before making the controller available outside the local machine.

## 🩺 Troubleshooting

### "Unable to connect to backend" when self-hosting (CORS)

If the dashboard loads but cannot connect to the Mihomo backend — even though
the External Controller is reachable directly in your browser — the cause is
usually **CORS**.

When you host the dashboard on your own address (e.g. `http://192.168.1.2:8080`),
the browser treats requests to the External Controller (e.g.
`http://192.168.1.2:9090`) as cross-origin. Mihomo only answers cross-origin
requests from origins listed in its `external-controller-cors` allow-list, so
requests from your dashboard are rejected and the connection fails.

Add your dashboard's origin to the allow-list in your Mihomo `config.yaml`:

```yaml
external-controller-cors:
  allow-private-network: true
  allow-origins:
    - 'http://192.168.1.2:8080' # your dashboard's address
    # or, for trusted local networks only:
    # - '*'
```

> Tip: if you still cannot connect, open your browser's DevTools (F12) →
> Console and look for CORS-related errors to confirm the cause.

## 🛠️ Development

This repository is a **Bun monorepo**:

- `packages/ui` — Nuxt dashboard and static hosted panel
- `packages/agent` — shared profile, kernel, and control-API logic

Shortcuts for the common flows live in the root `Makefile` — run `make help` to list them. In particular `make run` builds and starts the Go server in `mihomo-server/`, `make ui` builds this dashboard into it, and `make test` runs the package suites.

Install dependencies, then choose the surface you are changing:

```shell
bun install

bun run dev      # UI only; connect it to an existing mihomo
```

Build boundaries are intentionally explicit:

```shell
bun run build:ui   # static hosted-panel output: packages/ui/.output/public
bun run build      # build:ui

bun run typecheck  # all workspace typechecks
bun run lint       # workspace lint scripts
```

## 📚 Project documentation

- [Contributing guide](./CONTRIBUTING.md)
- [Security policy and private vulnerability reporting](./.github/SECURITY.md)
- [Domain vocabulary](./CONTEXT.md)
- [UI product principles](./packages/ui/PRODUCT.md)
- [UI design system](./packages/ui/DESIGN.md)
- [Agent manual smoke tests](./packages/agent/MANUAL.md)
- [Example mihomo configuration](./docs/config.yaml)

## ⭐ Star History

<a href="https://star-history.dera.page/#metacubex/metacubexd&Date">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="https://star-history.dera.page/svg?repos=metacubex/metacubexd&type=Date&theme=dark" />
    <source media="(prefers-color-scheme: light)" srcset="https://star-history.dera.page/svg?repos=metacubex/metacubexd&type=Date" />
    <img alt="Star History Chart" src="https://star-history.dera.page/svg?repos=metacubex/metacubexd&type=Date" width="600" />
  </picture>
</a>

## 👥 Contributors

Thanks to all the people who contribute to metacubexd!

<a href="https://github.com/metacubex/metacubexd/graphs/contributors">
  <img src="https://contrib.rocks/image?repo=metacubex/metacubexd" alt="Contributors" />
</a>

## 📄 License

[MIT](./LICENSE)

## 🙏 Credits

- [Nuxt](https://github.com/nuxt/nuxt) - The Intuitive Vue Framework
- [Vue.js](https://github.com/vuejs/core) - The Progressive JavaScript Framework
- [daisyUI](https://github.com/saadeghi/daisyui) - Tailwind CSS components
- [Tailwind CSS](https://tailwindcss.com) - Utility-first CSS framework

### Scheduled WebDAV backups (server)

With `CONTROL_TOKEN` configured, the WebDAV panel also offers an opt-in server-side backup schedule. Enter the WebDAV destination, credentials and directory, choose an interval (1–720 hours) and history retention (0 = unlimited, otherwise 1–365 copies), then save. The server stores credentials and the dashboard settings snapshot in `DATA_DIR/webdav-backup-schedule.json` (mode 0600 on Unix). Protect the data volume and use a trusted HTTPS control connection and WebDAV server. No browser is required once saved. Re-save the schedule to update the browser settings snapshot. Each successful run writes a timestamped JSON snapshot and the usual `metacubexd-backup.json` file. The existing restore semantics still apply (profiles are recreated; remote profiles become local snapshots). The scheduler tracks its own historical filenames locally and only prunes those files. Disabling the schedule removes its local credentials and history index, not remote copies; changing the destination starts a new history index. This is not a full server or Docker volume backup.
