import { describe, expect, it } from 'vitest'
import { effectiveUpdateAvailable } from '../versionUpgrade'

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

  it('stays false when no update exists either way', () => {
    expect(effectiveUpdateAvailable(false, false)).toBe(false)
    expect(effectiveUpdateAvailable(false, true)).toBe(false)
    expect(effectiveUpdateAvailable(undefined, false)).toBe(false)
  })
})
