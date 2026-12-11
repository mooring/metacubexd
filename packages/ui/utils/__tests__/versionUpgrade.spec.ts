import { describe, expect, it } from 'vitest'
import {
  effectiveFrontendUpdateAvailable,
  effectiveUpdateAvailable,
  uiUpdateBadgeState,
  uiUpdateVersionsLabel,
} from '../versionUpgrade'

describe('utils/versionUpgrade', () => {
  it('offers the self-upgrade in plain remote-panel mode', () => {
    expect(effectiveUpdateAvailable(true, false)).toBe(true)
  })

  it('never offers the self-upgrade when an agent manages this install', () => {
    // mxserver serves the UI itself and manages kernel versions; the
    // kernel's POST /upgrade/ui and POST /upgrade cannot work there
    // (no external-ui configured) and would bypass the agent.
    expect(effectiveUpdateAvailable(true, true)).toBe(false)
  })

  it('agent ui-update feature drives the frontend badge, not upstream', () => {
    // Agent reports an update: offer it even if upstream check is stale.
    expect(effectiveFrontendUpdateAvailable(false, true, true)).toBe(true)
    // Agent reports none: upstream availability must not leak through.
    expect(effectiveFrontendUpdateAvailable(true, true, false)).toBe(false)
    // Agent without the feature: display-only (a96c625 behaviour).
    expect(effectiveFrontendUpdateAvailable(true, true, undefined)).toBe(false)
    // No agent: plain remote-panel self-upgrade.
    expect(effectiveFrontendUpdateAvailable(true, false, undefined)).toBe(true)
  })

  it('badge state: ping only when available and idle, spinner+disabled while upgrading', () => {
    expect(uiUpdateBadgeState(true, false)).toEqual({
      showPing: true,
      showSpinner: false,
      disabled: false,
    })
    expect(uiUpdateBadgeState(true, true)).toEqual({
      showPing: false,
      showSpinner: true,
      disabled: true,
    })
    expect(uiUpdateBadgeState(false, false)).toEqual({
      showPing: false,
      showSpinner: false,
      disabled: false,
    })
    expect(uiUpdateBadgeState(false, true).disabled).toBe(true)
  })

  it('versions label names current -> new with v prefixes', () => {
    expect(uiUpdateVersionsLabel('1.278.1', '1.280.1')).toBe(
      'v1.278.1 → v1.280.1',
    )
    expect(uiUpdateVersionsLabel('v1.278.1', 'v1.280.1')).toBe(
      'v1.278.1 → v1.280.1',
    )
    expect(uiUpdateVersionsLabel('', '1.280.1')).toBe('v1.280.1')
  })

  it('stays false when no update exists either way', () => {
    expect(effectiveUpdateAvailable(false, false)).toBe(false)
    expect(effectiveUpdateAvailable(false, true)).toBe(false)
    expect(effectiveUpdateAvailable(undefined, false)).toBe(false)
  })
})
