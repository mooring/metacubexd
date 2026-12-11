// Whether the Versions badge may offer a click-to-upgrade.
//
// In plain remote-panel mode the badge upgrades through the kernel's
// own POST /upgrade/ui and POST /upgrade endpoints. When an agent
// (mxserver) manages the install, neither can work: the agent serves
// the UI itself, the rendered kernel config has no external-ui /
// external-ui-url for /upgrade/ui to download into, and /upgrade
// would replace the kernel binary behind the agent's back (its
// version store and managed path would be bypassed). Agent-managed
// installs update the UI by redeploying and the kernel from the
// Control page, so the badge stays display-only there.
export function effectiveUpdateAvailable(
  isUpdateAvailable: boolean | undefined,
  hasAgent: boolean,
): boolean {
  return !!isUpdateAvailable && !hasAgent
}
