// Whether the Versions badge may offer a click-to-upgrade.
//
// In plain remote-panel mode the badge upgrades through the kernel's
// own POST /upgrade/ui and POST /upgrade endpoints. When an agent
// (mxserver) manages the install, neither can work: the agent serves
// the UI itself, the rendered kernel config has no external-ui /
// external-ui-url for /upgrade/ui to download into, and /upgrade
// would replace the kernel binary behind the agent's back (its
// version store and managed path would be bypassed). Agent-managed
// installs update the kernel from the Control page; the UI updates
// in place through the agent's own 'ui-update' endpoints when it
// advertises them, otherwise the badge stays display-only.
export function effectiveUpdateAvailable(
  isUpdateAvailable: boolean | undefined,
  hasAgent: boolean,
): boolean {
  return !!isUpdateAvailable && !hasAgent
}

// Frontend badge specifically: when the agent advertises 'ui-update',
// its own update-check (against the fork's published bundle) drives
// the badge — upstream release availability is irrelevant and must
// not leak through. agentUpdateAvailable === undefined means the
// feature is absent (older agent): display-only in agent mode.
export function effectiveFrontendUpdateAvailable(
  upstreamUpdateAvailable: boolean | undefined,
  hasAgent: boolean,
  agentUpdateAvailable: boolean | undefined,
): boolean {
  if (hasAgent) return agentUpdateAvailable === true
  return !!upstreamUpdateAvailable
}

// Visible badge state for the in-place UI update flow: ping when a
// newer bundle is waiting, spinner + disabled (no double-click)
// while downloading/swapping.
export function uiUpdateBadgeState(
  updateAvailable: boolean,
  upgrading: boolean,
): { showPing: boolean; showSpinner: boolean; disabled: boolean } {
  return {
    showPing: updateAvailable && !upgrading,
    showSpinner: upgrading,
    disabled: upgrading,
  }
}

// "v1.278.1 → v1.280.1" for title/confirm; unknown current (bundle
// without ui-version.txt) shows just the target version.
export function uiUpdateVersionsLabel(
  current: string,
  latest: string,
): string {
  const fmt = (v: string) => (v.startsWith('v') ? v : `v${v}`)
  if (!current) return fmt(latest)
  return `${fmt(current)} → ${fmt(latest)}`
}
