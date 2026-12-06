// packages/ui/utils/__tests__/extendRule.spec.ts
import { describe, expect, it } from 'vitest'

import {
  filterExtendRules,
  isExtendRuleComplete,
  parseExtendRule,
  serializeExtendRule,
  sortExtendRules,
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

describe('utils/extendRule sort', () => {
  const lines = [
    'IP-CIDR,10.0.0.0/8,DIRECT,no-resolve',
    'DOMAIN-SUFFIX,example.com,Proxy',
    'DOMAIN,api.example.com,DIRECT',
    'IP-CIDR,192.168.0.0/16,DIRECT',
  ]
  const rows = () => lines.map((l) => parseExtendRule(l))
  const sortedLines = (
    key: 'type' | 'content' | 'policy' | 'extra',
    dir: 'asc' | 'desc',
  ) => sortExtendRules(rows(), key, dir).map((r) => serializeExtendRule(r))

  it('sorts by type, then keeps equal types in their original order', () => {
    expect(sortedLines('type', 'asc')).toEqual([
      'DOMAIN,api.example.com,DIRECT',
      'DOMAIN-SUFFIX,example.com,Proxy',
      'IP-CIDR,10.0.0.0/8,DIRECT,no-resolve',
      'IP-CIDR,192.168.0.0/16,DIRECT',
    ])
    expect(sortedLines('type', 'desc')[0]).toBe(
      'IP-CIDR,10.0.0.0/8,DIRECT,no-resolve',
    )
  })

  it('sorts by content and by policy, case-insensitively', () => {
    expect(sortedLines('content', 'asc')[0]).toBe(
      'IP-CIDR,10.0.0.0/8,DIRECT,no-resolve',
    )
    expect(sortedLines('policy', 'asc')).toEqual([
      'IP-CIDR,10.0.0.0/8,DIRECT,no-resolve',
      'DOMAIN,api.example.com,DIRECT',
      'IP-CIDR,192.168.0.0/16,DIRECT',
      'DOMAIN-SUFFIX,example.com,Proxy',
    ])
  })

  it('sorts by extra, grouping the no-resolve rules together', () => {
    const asc = sortedLines('extra', 'asc')
    expect(asc[asc.length - 1]).toBe('IP-CIDR,10.0.0.0/8,DIRECT,no-resolve')
    expect(sortedLines('extra', 'desc')[0]).toBe(
      'IP-CIDR,10.0.0.0/8,DIRECT,no-resolve',
    )
  })

  it('sorts raw rows by their verbatim line and leaves the input untouched', () => {
    const input = [
      parseExtendRule('AND,((DOMAIN,a.com),(DOMAIN,b.com)),Proxy'),
      parseExtendRule('DOMAIN,z.com,DIRECT'),
    ]
    const [first] = sortExtendRules(input, 'type', 'asc')
    if (!first) throw new Error('expected at least one sorted row')
    expect(serializeExtendRule(first)).toBe(
      'AND,((DOMAIN,a.com),(DOMAIN,b.com)),Proxy',
    )
    expect(input[0]?.raw).toContain('AND,')
  })
})
