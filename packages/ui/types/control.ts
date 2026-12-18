// packages/ui/types/control.ts

// Mirror of @metacubexd/agent KernelStatus / KernelState (SHARED CONTRACTS).
// UI-local copies: the UI builds standalone (gh-pages) and never imports the agent.
export type KernelStatus =
  'stopped' | 'starting' | 'running' | 'stopping' | 'errored'

export interface KernelState {
  status: KernelStatus
  pid?: number
  startedAt?: number // uptimeMs = Date.now() - startedAt
  version?: string
  externalController: string
  secret: string
  lastExitCode?: number | null
  lastError?: string
}

export type ProfileType = 'local' | 'remote' | 'merge' | 'script'

export interface ProfileSubscriptionInfo {
  upload: number
  download: number
  total: number
  expire: number
}

export interface ProfileMeta {
  id: string
  name: string
  type: ProfileType
  // merge/script-only: a disabled merge overlay (or script transform) is skipped
  // when composing the active config. Treat undefined as enabled (the
  // overlay/transform is applied). SHARED CONTRACTS.
  enabled?: boolean
  url?: string
  userAgent?: string
  // minutes; remote-only. Drives the AIO server's auto-update scheduler (0 or
  // undefined => auto-update off). SHARED CONTRACTS.
  updateInterval?: number
  baseProfileId?: string
  managedBy?: 'visual-editor'
  editorStatus?: 'clean' | 'conflicted'
  updatedAt: number
  subscriptionInfo?: ProfileSubscriptionInfo
  // Derived (not stored): true on the base profile the agent recorded as the
  // active one in state.json. Lets the profiles page persistently mark the
  // active card instead of losing the badge on reload (#2148).
  active?: boolean
}

// GET /api/control/info
export type ControlFeature =
  | 'profiles'
  | 'logs-sse'
  | 'kernel-control'
  | 'system-proxy'
  | 'kernel-version'
  | 'geo-assets'
  | 'geosite-search'
  | 'webdav-backup'
  | 'scheduled-webdav-backup'
  | 'runtime-config'
  | 'config-sections'
  | 'visual-config-editor'
  | 'tun'
  | 'extend'
  | 'profile-extend'
  | 'autoswitch'
  | 'root-kernel'
  | 'ui-update'

export interface ProfileEditorSnapshot {
  profile: ProfileMeta
  active: boolean
  revision: string
  editableYaml: string
  composedYaml: string
  schemaVersion: string
  composition: ProfileMeta[]
  diagnostics: import('@metacubexd/config-editor').ConfigDiagnostic[]
  conflicts: import('@metacubexd/config-editor').ConfigPatchConflict[]
}

export interface ProfileEditorPreview extends ProfileEditorSnapshot {
  patch: import('@metacubexd/config-editor').ConfigPatchV1
}
export interface ControlInfo {
  hasAgent: boolean
  version: string
  platform: { os: string; arch: string }
  kernel: { bundled: boolean; path: string; version?: string }
  features: ControlFeature[]
}

// One frame off the SSE stream GET /api/control/kernel/logs.
// The 'state' frame is FLAT (the agent spreads KernelState at the top level,
// matching the flat 'log' frame) — SHARED CONTRACTS.
export type ControlLogEvent =
  | { type: 'log'; stream: 'stdout' | 'stderr'; line: string; ts: number }
  | ({ type: 'state' } & KernelState)

// GET /api/control/profiles/:id
export interface ProfileDetail {
  meta: ProfileMeta
  content: string
}

// POST /api/control/profiles/:id/validate
export interface ValidateResult {
  valid: boolean
  message: string
}

// GET/POST /api/control/sysproxy (capability-gated 'system-proxy').
// The GET reflects the controller's isEnabled() + describe(); the POST body is
// { enabled, bypass? } and the response echoes the same shape (SHARED CONTRACTS).
export interface SystemProxyState {
  enabled: boolean
  port: number
  bypass: string[]
}

// GET /api/control/kernel/versions (capability-gated 'kernel-version').
// Mirror of @metacubexd/agent KernelManager.listVersions() (SHARED CONTRACTS).
export interface KernelVersions {
  versions: string[]
  current?: string
  bundled: string
  autoUpdate?: KernelAutoUpdate
}

// Kernel auto-update: the agent checks for a newer stable mihomo
// every 6h and switches transactionally (preflight against the
// current config, rollback on start failure, mihomo auto-restarted).
export interface KernelAutoUpdate {
  enabled: boolean
  latest?: string
  lastCheck?: string
  lastResult?: string
}

// POST /api/control/geo/update (capability-gated 'geo-assets'). Downloads the
// geoip/geosite/mmdb databases into the kernel home dir (SHARED CONTRACTS).
// GET /api/control/ui/update-check + POST /api/control/ui/update
// (capability-gated 'ui-update'): the agent downloads the fork's own
// published UI bundle and swaps it in while running.
export interface UIUpdateStatus {
  current: string
  latest: string
  updateAvailable: boolean
}

export interface UIUpdateResult {
  version: string
}

export interface GeoUpdateResult {
  ok: boolean
  files: string[]
}

// GET /api/control/geosite/search?domain= + /geosite/domains?name=&page=
// (capability-gated 'geosite-search'). The agent parses its geosite.dat:
// search finds every geosite name whose entries match the typed domain,
// domains pages through all entries sharing one name.
export interface GeoSiteDomain {
  type: number
  typeName: string
  value: string
  attributes?: { key: string; boolValue?: boolean; intValue?: number }[]
  match?: string
}

export interface GeoSiteSearchMatch {
  name: string
  count: number
  match: string
  matched: GeoSiteDomain[]
}

export interface GeoSiteSearchResult {
  query: string
  domain: string
  total: number
  matches: GeoSiteSearchMatch[]
}

export interface GeoSiteNameMatch {
  name: string
  count: number
}

export interface GeoSiteNamesResult {
  query: string
  total: number
  names: GeoSiteNameMatch[]
}

export interface GeoSiteDomainsResult {
  name: string
  total: number
  page: number
  pageSize: number
  pages: number
  domains: GeoSiteDomain[]
}

// WebDAV backup/restore (capability-gated 'webdav-backup'). Credentials are
// sent per-request — the agent never persists them (SHARED CONTRACTS).
export interface WebdavCredentials {
  url: string
  username: string
  password: string
  dir?: string
}

// POST /api/control/backup { webdav, uiSettings? } -> { ok, path }. The agent
// bundles every profile (meta + content) and the supplied uiSettings object.
export interface BackupScheduleStatus {
  enabled: boolean
  busy: boolean
  intervalHours: number
  retention: number
  nextAt: number | null
  lastSuccess: number | null
  lastError: string | null
  history: string[]
}

export type BackupScheduleInput = { enabled: false } | {
  enabled: true
  intervalHours: number
  retention: number
  webdav: WebdavCredentials
  uiSettings?: unknown
}

export interface WebdavBackupResult {
  ok: boolean
  path: string
}

// POST /api/control/restore { webdav } -> { ok, restored, uiSettings? }. The
// agent recreates each backed-up profile and echoes the stored uiSettings so
// the UI can re-apply its localStorage snapshot.
export interface WebdavRestoreResult {
  ok: boolean
  restored: number
  uiSettings?: unknown
}

// GET/POST /api/control/tun (capability-gated 'tun'). Mirror of @metacubexd/agent
// TunController.status() (SHARED CONTRACTS). `mode` distinguishes the default
// in-process sidecar (no TUN) from the privileged helper-spawned TUN runtime.
// GET reflects the current state; POST body is { enabled, stack? } and the
// response echoes this same shape. Toggling installs/elevates the helper +
// (re)starts the kernel, so callers should treat it as a slow operation.
export interface TunStatus {
  enabled: boolean
  mode: 'sidecar' | 'tun'
  stack?: string
}

// GET/POST /api/control/kernel/root-helper (capability-gated
// 'root-kernel', macOS only). Root kernel mode: mxserver stays
// unprivileged, but the kernel is launched as root through ONE
// fixed-path helper, granted by ONE sudoers line pinning the exact
// path and the exact three commands (start/stop/status) — no
// wildcards, no other commands. GET reports the mode and returns the
// exact sudoers specification + one-time install commands so the UI
// can show them in a dialog before anything is installed. POST
// { enabled } flips the mode (the kernel restarts in the new mode);
// enabling fails while the helper is not installed.
export interface RootKernelStatus {
  supported: boolean
  enabled: boolean
  installed: boolean
  helperPath: string
  sudoersPath: string
  sudoers: string
  commands: string
  // Live paths collected by the server per request (its own
  // executable, the currently selected kernel binary, the data dir,
  // the fixed helper location) — the how-to dialog generates the
  // specification from these, so it always matches the running
  // install.
  paths: {
    mxserver: string
    mihomo: string
    dataDir: string
    helper: string
  }
  // Server-side detection results shown as the dialog's checklist:
  // layout = running install matches the helper's fixed paths;
  // helperFile = helper present, root-owned, executable; grant =
  // `sudo -n <helper> status` runs without a password; enabled =
  // root mode is on; kernelRoot = the kernel is up AND running as
  // root; helperKernel = the helper reports a running kernel.
  detections: {
    layout: boolean
    helperFile: boolean
    grant: boolean
    enabled: boolean
    kernelRoot: boolean
    helperKernel: boolean
  }
}

// GET/PUT /api/control/extend (capability-gated 'extend') and
// GET/PUT /api/control/profiles/{name}/extend ('profile-extend').
// A rules extend in Clash Verge's shape: prepend rules run before a
// profile's own rules, append rules after them, and delete removes
// exact-matching rules from the profile's list. The global extend
// applies to every profile; a profile's own extend outranks it
// (profile prepend/append match before the global ones). PUT echoes
// the saved extend and re-applies the active profile when affected.
export interface ExtendConfig {
  prepend: string[]
  append: string[]
  delete: string[]
}

// GET/PUT /api/control/autoswitch (capability-gated 'autoswitch').
// Per-group auto-switch: the keyword is the group's find-box text
// (case-insensitive substring, '|' separates alternatives) and
// protocols are the group's protocol-filter tokens (udp|xudp|tfo,
// type:<lowercase>). When enabled, the agent renders that group as
// a url-test group over only the members matching BOTH — so the
// kernel's automatic selection runs inside the same subset the
// dashboard's filters show. PUT echoes the saved config and
// re-applies the active profile.
export interface AutoSwitchGroupConfig {
  keyword: string
  enabled: boolean
  protocols?: string[]
}

export interface AutoSwitchConfig {
  groups: Record<string, AutoSwitchGroupConfig>
}
