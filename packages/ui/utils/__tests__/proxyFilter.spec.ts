import { describe, expect, it } from 'vitest'
import { matchesProxyFilterOptions } from '../proxyFilter'

const udpVless = { udp: true, xudp: false, tfo: false, type: 'Vless' }
const plainTrojan = { udp: false, xudp: false, tfo: false, type: 'Trojan' }
const hy2 = { udp: true, xudp: false, tfo: false, type: 'Hysteria2' }

describe('matchesProxyFilterOptions', () => {
  it('matches everything when nothing is checked', () => {
    expect(matchesProxyFilterOptions(plainTrojan, [])).toBe(true)
    expect(matchesProxyFilterOptions(undefined, [])).toBe(true)
  })

  it('never matches an unknown node when options are checked', () => {
    expect(matchesProxyFilterOptions(undefined, ['udp'])).toBe(false)
  })

  it('capabilities OR together', () => {
    expect(matchesProxyFilterOptions(udpVless, ['udp'])).toBe(true)
    expect(matchesProxyFilterOptions(udpVless, ['xudp', 'udp'])).toBe(true)
    expect(matchesProxyFilterOptions(plainTrojan, ['udp', 'xudp'])).toBe(
      false,
    )
  })

  it('types OR together, case-insensitive', () => {
    expect(matchesProxyFilterOptions(hy2, ['type:hysteria2'])).toBe(true)
    expect(
      matchesProxyFilterOptions(hy2, ['type:vless', 'type:hysteria2']),
    ).toBe(true)
    expect(matchesProxyFilterOptions(hy2, ['type:vless'])).toBe(false)
  })

  it('capability and type facets AND together', () => {
    expect(matchesProxyFilterOptions(udpVless, ['udp', 'type:vless'])).toBe(
      true,
    )
    expect(matchesProxyFilterOptions(udpVless, ['udp', 'type:trojan'])).toBe(
      false,
    )
    expect(matchesProxyFilterOptions(plainTrojan, ['udp', 'type:trojan'])).toBe(
      false,
    )
  })
})
