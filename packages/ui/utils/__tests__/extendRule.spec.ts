// packages/ui/utils/__tests__/extendRule.spec.ts
import { describe, expect, it } from 'vitest'

import {
  explainExtendRule,
  EXTEND_RULE_DESCRIPTIONS,
  EXTEND_RULE_EXAMPLES,
  EXTEND_RULE_TYPES,
  filterExtendRules,
  filterExtendRuleTypes,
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

  it('parses well-formed logical rules into parts', () => {
    const row = parseExtendRule('AND,((DOMAIN,a.com),(NETWORK,udp)),DIRECT')
    expect(row.raw).toBeNull()
    expect(row).toMatchObject({
      type: 'AND',
      content: '((DOMAIN,a.com),(NETWORK,udp))',
      policy: 'DIRECT',
    })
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

  it('pins MATCH rows to the end under every column and direction', () => {
    const withMatch = () =>
      [
        'DOMAIN-SUFFIX,example.com,Proxy',
        'MATCH,DIRECT',
        'IP-CIDR,10.0.0.0/8,DIRECT,no-resolve',
        'MATCH,REJECT',
        'DOMAIN,api.example.com,DIRECT',
      ].map((l) => parseExtendRule(l))
    const keys = ['type', 'content', 'policy', 'extra'] as const
    for (const key of keys) {
      for (const dir of ['asc', 'desc'] as const) {
        const out = sortExtendRules(withMatch(), key, dir).map((r) =>
          serializeExtendRule(r),
        )
        // Both MATCH rows sit at the end, in their original
        // relative order, whichever column and direction sorted.
        expect(out.slice(-2)).toEqual(['MATCH,DIRECT', 'MATCH,REJECT'])
        expect(out).toHaveLength(5)
      }
    }
    // The non-MATCH rows still sort among themselves.
    const byType = sortExtendRules(withMatch(), 'type', 'asc').map((r) =>
      serializeExtendRule(r),
    )
    expect(byType.slice(0, 3)).toEqual([
      'DOMAIN,api.example.com,DIRECT',
      'DOMAIN-SUFFIX,example.com,Proxy',
      'IP-CIDR,10.0.0.0/8,DIRECT,no-resolve',
    ])
  })

  it('sorts raw rows by their verbatim line and leaves the input untouched', () => {
    const input = [
      parseExtendRule('AND,((DOMAIN,a.com),(DOMAIN,b.com),Proxy'),
      parseExtendRule('DOMAIN,z.com,DIRECT'),
    ]
    const [first] = sortExtendRules(input, 'type', 'asc')
    if (!first) throw new Error('expected at least one sorted row')
    expect(serializeExtendRule(first)).toBe(
      'AND,((DOMAIN,a.com),(DOMAIN,b.com),Proxy',
    )
    expect(input[0]?.raw).toContain('AND,')
  })
})

describe('utils/extendRule logic types', () => {
  it('offers the full mihomo type set, logic types included', () => {
    expect(EXTEND_RULE_TYPES).toHaveLength(37)
    for (const t of [
      'DOMAIN-WILDCARD',
      'IP-SUFFIX',
      'SRC-IP-SUFFIX',
      'IN-USER',
      'REMATCH-NAME',
      'PROCESS-PATH-WILDCARD',
      'PROCESS-NAME-WILDCARD',
      'UID',
      'DSCP',
      'AND',
      'OR',
      'NOT',
      'SUB-RULE',
    ]) {
      expect(EXTEND_RULE_TYPES).toContain(t)
    }
  })

  it('parses AND/OR/NOT/SUB-RULE into type, payload and policy', () => {
    const and = parseExtendRule('AND,((DOMAIN,baidu.com),(NETWORK,UDP)),DIRECT')
    expect(and.raw).toBeNull()
    expect(and).toMatchObject({
      type: 'AND',
      content: '((DOMAIN,baidu.com),(NETWORK,UDP))',
      policy: 'DIRECT',
      extra: '',
    })
    expect(serializeExtendRule(and)).toBe(
      'AND,((DOMAIN,baidu.com),(NETWORK,UDP)),DIRECT',
    )

    const or = parseExtendRule('OR,((NETWORK,UDP),(DOMAIN,baidu.com)),REJECT')
    expect(or.raw).toBeNull()
    expect(serializeExtendRule(or)).toBe(
      'OR,((NETWORK,UDP),(DOMAIN,baidu.com)),REJECT',
    )

    const not = parseExtendRule('NOT,((DOMAIN,baidu.com)),PROXY')
    expect(not.raw).toBeNull()
    expect(not).toMatchObject({ content: '((DOMAIN,baidu.com))', policy: 'PROXY' })
    expect(serializeExtendRule(not)).toBe('NOT,((DOMAIN,baidu.com)),PROXY')

    const sub = parseExtendRule('SUB-RULE,(NETWORK,tcp),sub-rule')
    expect(sub.raw).toBeNull()
    expect(sub).toMatchObject({ content: '(NETWORK,tcp)', policy: 'sub-rule' })
    expect(serializeExtendRule(sub)).toBe('SUB-RULE,(NETWORK,tcp),sub-rule')
  })

  it('round-trips nested logic payloads and trailing parameters', () => {
    const line = 'AND,((OR,((DOMAIN,a.com),(DOMAIN,b.com))),(NETWORK,TCP)),PROXY'
    const row = parseExtendRule(line)
    expect(row.raw).toBeNull()
    expect(row.content).toBe('((OR,((DOMAIN,a.com),(DOMAIN,b.com))),(NETWORK,TCP))')
    expect(serializeExtendRule(row)).toBe(line)

    const withExtra = parseExtendRule('AND,((DOMAIN,a.com),(NETWORK,UDP)),DIRECT,no-resolve')
    expect(withExtra.raw).toBeNull()
    expect(withExtra.extra).toBe('no-resolve')
    expect(serializeExtendRule(withExtra)).toBe(
      'AND,((DOMAIN,a.com),(NETWORK,UDP)),DIRECT,no-resolve',
    )
  })

  it('keeps malformed logic lines raw', () => {
    expect(parseExtendRule('AND,((DOMAIN,a.com),DIRECT').raw).not.toBeNull()
    expect(parseExtendRule('AND,DOMAIN,a.com,DIRECT').raw).not.toBeNull()
    expect(parseExtendRule('OR,((DOMAIN,a.com))').raw).not.toBeNull()
  })

  it('treats a parsed logic row as a normal structured row elsewhere', () => {
    const row = parseExtendRule('AND,((DOMAIN,a.com),(NETWORK,UDP)),DIRECT')
    expect(isExtendRuleComplete(row)).toBe(true)
    expect(filterExtendRules([row], 'network,udp')).toHaveLength(1)
  })
})

describe('utils/extendRule explain', () => {
  const explain = (line: string) => {
    const segs = explainExtendRule(parseExtendRule(line))
    if (!segs) return null
    return {
      text: segs.map((s) => s.text).join(''),
      bold: segs.filter((s) => s.bold).map((s) => s.text),
    }
  }

  it('explains a plain rule with its value, policy and options bold', () => {
    expect(explain('IP-CIDR,192.168.0.0/24,DIRECT,no-resolve')).toEqual({
      text: 'destination IP in 192.168.0.0/24 → DIRECT · no-resolve',
      bold: ['192.168.0.0/24', 'DIRECT', 'no-resolve'],
    })
    expect(explain('DOMAIN-SUFFIX,gitee.com,🇺🇸美国节点')).toEqual({
      text: 'domain suffix gitee.com → 🇺🇸美国节点',
      bold: ['gitee.com', '🇺🇸美国节点'],
    })
    expect(explain('NETWORK,udp,DIRECT')?.text).toBe('protocol udp → DIRECT')
    expect(explain('UID,1001,DIRECT')?.text).toBe(
      'linux user id 1001 → DIRECT',
    )
  })

  it('explains logic rules and MATCH in words', () => {
    expect(explain('AND,((DOMAIN,a.com),(NETWORK,UDP)),DIRECT')?.text).toBe(
      'all conditions must match → DIRECT',
    )
    expect(explain('OR,((DOMAIN,a.com),(DOMAIN,b.com)),REJECT')?.text).toBe(
      'any condition matches → REJECT',
    )
    expect(explain('NOT,((DOMAIN,a.com)),PROXY')?.text).toBe(
      'condition must not match → PROXY',
    )
    expect(explain('MATCH,DIRECT')?.text).toBe('all remaining traffic → DIRECT')
  })

  it('filters types by keyword over name and definition', () => {
    expect(filterExtendRuleTypes('')).toEqual(EXTEND_RULE_TYPES)
    expect(filterExtendRuleTypes('IP')).toEqual([
      'IP-CIDR',
      'IP-CIDR6',
      'IP-SUFFIX',
      'IP-ASN',
      'GEOIP',
      'SRC-GEOIP',
      'SRC-IP-ASN',
      'SRC-IP-CIDR',
      'SRC-IP-SUFFIX',
    ])
    expect(filterExtendRuleTypes('udp')).toEqual(['NETWORK', 'DSCP'])
    expect(filterExtendRuleTypes('process')).toHaveLength(6)
    expect(filterExtendRuleTypes('zzz')).toEqual([])
    // A caller-provided list is filtered, not replaced.
    expect(filterExtendRuleTypes('ip', ['DOMAIN', 'IP-CIDR'])).toEqual([
      'IP-CIDR',
    ])
  })

  it('has a reference-table example for every type', () => {
    for (const t of EXTEND_RULE_TYPES) {
      const ex = EXTEND_RULE_EXAMPLES[t]
      expect(ex, t).toBeTruthy()
      expect(ex?.policy, t).toBeTruthy()
      // MATCH is the only type without a content.
      if (t !== 'MATCH') expect(ex?.content, t).toBeTruthy()
    }
    expect(Object.keys(EXTEND_RULE_EXAMPLES)).toHaveLength(
      EXTEND_RULE_TYPES.length,
    )
    expect(EXTEND_RULE_EXAMPLES['IP-CIDR']).toEqual({
      content: '127.0.0.0/8',
      policy: 'DIRECT',
    })
    expect(EXTEND_RULE_EXAMPLES.AND?.content).toBe(
      '((DOMAIN,baidu.com),(NETWORK,UDP))',
    )
  })

  it('has a picker definition for every type and no extras', () => {
    for (const t of EXTEND_RULE_TYPES) {
      expect(EXTEND_RULE_DESCRIPTIONS[t], t).toBeTruthy()
    }
    expect(Object.keys(EXTEND_RULE_DESCRIPTIONS)).toHaveLength(
      EXTEND_RULE_TYPES.length,
    )
    expect(EXTEND_RULE_DESCRIPTIONS['IP-CIDR']).toBe('Match IP address range')
    expect(EXTEND_RULE_DESCRIPTIONS.NETWORK).toContain('tcp / udp')
    expect(EXTEND_RULE_DESCRIPTIONS.UID).toContain('user id')
  })

  it('explains a SUB-RULE with its set name in place of a policy', () => {
    expect(explain('SUB-RULE,(NETWORK,tcp),sub-rule')).toEqual({
      text: 'when (NETWORK,tcp) → sub-rules sub-rule',
      bold: ['(NETWORK,tcp)', 'sub-rule'],
    })
  })

  it('gives no explanation for raw rows', () => {
    expect(explain('AND,((DOMAIN,a.com),DIRECT')).toBeNull()
    expect(explain('DOMAIN,only-two')).toBeNull()
  })
})
