// packages/ui/utils/__tests__/extendRule.spec.ts
import { describe, expect, it } from 'vitest'

import {
  filterExtendRules,
  isExtendRuleComplete,
  parseExtendRule,
  serializeExtendRule,
} from '../extendRule'

describe('utils/extendRule parse', () => {
  it('parses a plain rule into type/content/policy', () => {
    const row = parseExtendRule('DOMAIN-SUFFIX,example.com,DIRECT')
    expect(row.raw).toBeNull()
    expect(row).toMatchObject({
      type: 'DOMAIN-SUFFIX',
      content: 'example.com',
      policy: 'DIRECT',
      extra: '',
    })
  })

  it('keeps trailing parameters in extra', () => {
    const row = parseExtendRule('IP-CIDR,192.168.0.0/24,DIRECT,no-resolve')
    expect(row).toMatchObject({
      type: 'IP-CIDR',
      content: '192.168.0.0/24',
      policy: 'DIRECT',
      extra: 'no-resolve',
    })
  })

  it('parses MATCH without content', () => {
    const row = parseExtendRule('MATCH,Proxies')
    expect(row).toMatchObject({
      type: 'MATCH',
      content: '',
      policy: 'Proxies',
      extra: '',
    })
  })

  it('keeps logical rules raw', () => {
    const line = 'AND,((DOMAIN,a.com),(NETWORK,udp)),DIRECT'
    const row = parseExtendRule(line)
    expect(row.raw).toBe(line)
  })

  it('keeps malformed lines raw', () => {
    expect(parseExtendRule('DOMAIN,only-two').raw).toBe('DOMAIN,only-two')
    expect(parseExtendRule('').raw).toBe('')
  })

  it('uppercases the type and trims fields', () => {
    const row = parseExtendRule(' domain-keyword , github , Proxies ')
    expect(row).toMatchObject({
      type: 'DOMAIN-KEYWORD',
      content: 'github',
      policy: 'Proxies',
    })
  })
})

describe('utils/extendRule serialize + round-trip', () => {
  it('serializes parts back to a rule line', () => {
    expect(
      serializeExtendRule({
        type: 'geoip',
        content: 'CN',
        policy: 'DIRECT',
        extra: '',
        raw: null,
      }),
    ).toBe('GEOIP,CN,DIRECT')
    expect(
      serializeExtendRule({
        type: 'MATCH',
        content: 'ignored',
        policy: 'REJECT',
        extra: '',
        raw: null,
      }),
    ).toBe('MATCH,REJECT')
  })

  it('round-trips representative rules', () => {
    for (const line of [
      'DOMAIN-SUFFIX,example.com,DIRECT',
      'IP-CIDR,192.168.0.0/24,DIRECT,no-resolve',
      'GEOIP,CN,DIRECT',
      'PROCESS-NAME,secure-sync,DIRECT',
      'MATCH,Proxies',
      'AND,((DOMAIN,a.com),(NETWORK,udp)),DIRECT',
    ]) {
      expect(serializeExtendRule(parseExtendRule(line))).toBe(line)
    }
  })
})

describe('utils/extendRule filter', () => {
  const rows = [
    'DOMAIN-SUFFIX,example.com,DIRECT',
    'IP-CIDR,192.168.0.0/24,DIRECT,no-resolve',
    'DOMAIN-KEYWORD,github,Proxies',
    'MATCH,REJECT',
  ].map((l) => parseExtendRule(l))

  it('returns all rows for an empty query', () => {
    expect(filterExtendRules(rows, '')).toHaveLength(4)
    expect(filterExtendRules(rows, '  ')).toHaveLength(4)
  })

  it('matches type, content, policy and options case-insensitively', () => {
    expect(filterExtendRules(rows, 'domain')).toHaveLength(2)
    expect(filterExtendRules(rows, 'EXAMPLE')).toHaveLength(1)
    expect(filterExtendRules(rows, 'proxies')).toHaveLength(1)
    expect(filterExtendRules(rows, 'no-resolve')).toHaveLength(1)
    expect(filterExtendRules(rows, 'match')).toHaveLength(1)
    expect(filterExtendRules(rows, 'zzz')).toHaveLength(0)
  })
})

describe('utils/extendRule completeness', () => {
  it('requires policy, and content unless MATCH', () => {
    const base = { type: 'DOMAIN', content: '', policy: '', extra: '', raw: null }
    expect(isExtendRuleComplete(base)).toBe(false)
    expect(isExtendRuleComplete({ ...base, policy: 'DIRECT' })).toBe(false)
    expect(
      isExtendRuleComplete({ ...base, policy: 'DIRECT', content: 'a.com' }),
    ).toBe(true)
    expect(
      isExtendRuleComplete({ type: 'MATCH', content: '', policy: 'DIRECT', extra: '', raw: null }),
    ).toBe(true)
    expect(
      isExtendRuleComplete({ type: '', content: '', policy: '', extra: '', raw: 'MATCH,DIRECT' }),
    ).toBe(true)
    expect(
      isExtendRuleComplete({ type: '', content: '', policy: '', extra: '', raw: '  ' }),
    ).toBe(false)
  })
})
