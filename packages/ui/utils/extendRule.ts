// packages/ui/utils/extendRule.ts
//
// Parse/serialize for one Clash rule line, backing the Extend
// page's structured editor (Clash Verge style): a rule is
// TYPE,CONTENT,POLICY[,extra...] — MATCH carries no content
// (MATCH,POLICY), and `extra` keeps trailing parameters such as
// `no-resolve` verbatim. Logical rules (AND/OR/NOT/SUB-RULE) embed
// nested rule lists with commas of their own; they are split on
// top-level commas only (parenthesis-aware), so a well-formed
// logic rule is structured like any other, with the parenthesized
// payload as its content. A line that does not fit the shape —
// including a logic rule with unbalanced parentheses — is kept
// raw: displayed, movable and deletable, but never restructured
// by the editor.

export interface ExtendRuleParts {
  type: string
  content: string
  policy: string
  extra: string
}

export interface ExtendRuleRow extends ExtendRuleParts {
  id: number
  // Non-null when the original line could not be decomposed; the
  // row then serializes back to exactly this text.
  raw: string | null
}

// The full mihomo rule-type set (per the mihomo docs), in the
// docs' order: domain, IP, port, inbound, process, misc, logic.
export const EXTEND_RULE_TYPES = [
  'DOMAIN',
  'DOMAIN-SUFFIX',
  'DOMAIN-KEYWORD',
  'DOMAIN-WILDCARD',
  'DOMAIN-REGEX',
  'GEOSITE',
  'IP-CIDR',
  'IP-CIDR6',
  'IP-SUFFIX',
  'IP-ASN',
  'GEOIP',
  'SRC-GEOIP',
  'SRC-IP-ASN',
  'SRC-IP-CIDR',
  'SRC-IP-SUFFIX',
  'DST-PORT',
  'SRC-PORT',
  'IN-PORT',
  'IN-TYPE',
  'IN-USER',
  'IN-NAME',
  'REMATCH-NAME',
  'PROCESS-PATH',
  'PROCESS-PATH-WILDCARD',
  'PROCESS-PATH-REGEX',
  'PROCESS-NAME',
  'PROCESS-NAME-WILDCARD',
  'PROCESS-NAME-REGEX',
  'UID',
  'NETWORK',
  'DSCP',
  'RULE-SET',
  'AND',
  'OR',
  'NOT',
  'SUB-RULE',
  'MATCH',
]

// One-line definition per type (from the mihomo docs), shown
// next to the type name in the type picker — TYPE - definition —
// and on the selected item.
export const EXTEND_RULE_DESCRIPTIONS: Record<string, string> = {
  'DOMAIN': 'Match the full domain name',
  'DOMAIN-SUFFIX': 'Match domain suffix (the domain and its subdomains)',
  'DOMAIN-KEYWORD': 'Match if the domain contains the keyword',
  'DOMAIN-WILDCARD': 'Match domain by wildcard (* and ?)',
  'DOMAIN-REGEX': 'Match domain by regular expression',
  'GEOSITE': 'Match domains in a geosite set',
  'IP-CIDR': 'Match IP address range',
  'IP-CIDR6': 'Match IPv6 address range',
  'IP-SUFFIX': 'Match IP suffix range',
  'IP-ASN': 'Match the ASN of the destination IP',
  'GEOIP': 'Match the country code of the destination IP',
  'SRC-GEOIP': 'Match the country code of the source IP',
  'SRC-IP-ASN': 'Match the ASN of the source IP',
  'SRC-IP-CIDR': 'Match source IP address range',
  'SRC-IP-SUFFIX': 'Match source IP suffix range',
  'DST-PORT': 'Match the destination port or range',
  'SRC-PORT': 'Match the source port or range',
  'IN-PORT': 'Match the inbound port',
  'IN-TYPE': 'Match the inbound type',
  'IN-USER': 'Match the inbound username',
  'IN-NAME': 'Match the inbound name',
  'REMATCH-NAME': 'Match the name set by a rematch outbound',
  'PROCESS-PATH': 'Match the full process path',
  'PROCESS-PATH-WILDCARD': 'Match process path by wildcard (* and ?)',
  'PROCESS-PATH-REGEX': 'Match process path by regular expression',
  'PROCESS-NAME': 'Match the process name',
  'PROCESS-NAME-WILDCARD': 'Match process name by wildcard (* and ?)',
  'PROCESS-NAME-REGEX': 'Match process name by regular expression',
  'UID': 'Match the Linux user id',
  'NETWORK': 'Match the protocol (tcp / udp)',
  'DSCP': 'Match the DSCP tag (tproxy UDP only)',
  'RULE-SET': 'Match a rule-provider set',
  'AND': 'Logic: all sub-rules must match',
  'OR': 'Logic: any sub-rule matches',
  'NOT': 'Logic: the sub-rule must not match',
  'SUB-RULE': 'Match into a named sub-rule set',
  'MATCH': 'Match all remaining traffic',
}

export interface ExtendRuleExample {
  content: string
  policy: string
}

// One worked example per type (from the mihomo docs), shown in
// the Extend page's type reference table. MATCH has no content.
export const EXTEND_RULE_EXAMPLES: Record<string, ExtendRuleExample> = {
  'DOMAIN': { content: 'ad.com', policy: 'REJECT' },
  'DOMAIN-SUFFIX': { content: 'google.com', policy: 'PROXY' },
  'DOMAIN-KEYWORD': { content: 'google', policy: 'PROXY' },
  'DOMAIN-WILDCARD': { content: '*.google.com', policy: 'PROXY' },
  'DOMAIN-REGEX': { content: '^abc.*com', policy: 'PROXY' },
  'GEOSITE': { content: 'youtube', policy: 'PROXY' },
  'IP-CIDR': { content: '127.0.0.0/8', policy: 'DIRECT' },
  'IP-CIDR6': { content: '2620:0:2d0:200::7/32', policy: 'DIRECT' },
  'IP-SUFFIX': { content: '8.8.8.8/24', policy: 'DIRECT' },
  'IP-ASN': { content: '13335', policy: 'DIRECT' },
  'GEOIP': { content: 'CN', policy: 'DIRECT' },
  'SRC-GEOIP': { content: 'cn', policy: 'DIRECT' },
  'SRC-IP-ASN': { content: '9808', policy: 'DIRECT' },
  'SRC-IP-CIDR': { content: '192.168.1.201/32', policy: 'DIRECT' },
  'SRC-IP-SUFFIX': { content: '192.168.1.201/8', policy: 'DIRECT' },
  'DST-PORT': { content: '80', policy: 'DIRECT' },
  'SRC-PORT': { content: '7777', policy: 'DIRECT' },
  'IN-PORT': { content: '7890', policy: 'PROXY' },
  'IN-TYPE': { content: 'SOCKS', policy: 'PROXY' },
  'IN-USER': { content: 'mihomo', policy: 'PROXY' },
  'IN-NAME': { content: 'ss', policy: 'PROXY' },
  'REMATCH-NAME': { content: 'rematch1', policy: 'PROXY' },
  'PROCESS-PATH': { content: '/usr/bin/wget', policy: 'PROXY' },
  'PROCESS-PATH-WILDCARD': { content: '/usr/*/wget', policy: 'PROXY' },
  'PROCESS-PATH-REGEX': { content: '.*bin/wget', policy: 'PROXY' },
  'PROCESS-NAME': { content: 'curl', policy: 'PROXY' },
  'PROCESS-NAME-WILDCARD': { content: '*telegram*', policy: 'PROXY' },
  'PROCESS-NAME-REGEX': { content: 'curl$', policy: 'PROXY' },
  'UID': { content: '1001', policy: 'DIRECT' },
  'NETWORK': { content: 'udp', policy: 'DIRECT' },
  'DSCP': { content: '4', policy: 'DIRECT' },
  'RULE-SET': { content: 'providername', policy: 'PROXY' },
  'AND': { content: '((DOMAIN,baidu.com),(NETWORK,UDP))', policy: 'DIRECT' },
  'OR': { content: '((NETWORK,UDP),(DOMAIN,baidu.com))', policy: 'REJECT' },
  'NOT': { content: '((DOMAIN,baidu.com))', policy: 'PROXY' },
  'SUB-RULE': { content: '(NETWORK,tcp)', policy: 'sub-rule' },
  'MATCH': { content: '', policy: 'PROXY' },
}

// Keyword filter for the type picker: a case-insensitive
// substring match over the type name and its definition, so
// 'IP' finds IP-CIDR / IP-ASN / IP-CIDR6 / GEOIP / SRC-IP-* …
// and 'udp' finds NETWORK. An empty keyword returns the list
// unchanged.
export function filterExtendRuleTypes(
  query: string,
  types: string[] = EXTEND_RULE_TYPES,
): string[] {
  const q = query.trim().toLowerCase()
  if (!q) return types
  return types.filter(
    (t) =>
      t.toLowerCase().includes(q) ||
      (EXTEND_RULE_DESCRIPTIONS[t] ?? '').toLowerCase().includes(q),
  )
}

const LOGICAL_TYPES = new Set(['AND', 'OR', 'NOT', 'SUB-RULE'])

let nextId = 1
export const nextExtendRuleId = () => nextId++

// Split a rule line on commas at parenthesis depth 0 — logical
// rule payloads ((...),(...)) carry commas of their own. Returns
// null when the parentheses are unbalanced.
function splitTopLevel(line: string): string[] | null {
  const segs: string[] = []
  let depth = 0
  let cur = ''
  for (const ch of line) {
    if (ch === '(') depth++
    else if (ch === ')') {
      depth--
      if (depth < 0) return null
    }
    if (ch === ',' && depth === 0) {
      segs.push(cur.trim())
      cur = ''
    } else {
      cur += ch
    }
  }
  if (depth !== 0) return null
  segs.push(cur.trim())
  return segs
}

export function parseExtendRule(line: string): ExtendRuleRow {
  const id = nextExtendRuleId()
  const raw = { id, type: '', content: '', policy: '', extra: '', raw: line }
  const parts = line.split(',').map((s) => s.trim())
  const type = (parts[0] ?? '').toUpperCase()
  if (!type) return raw
  if (LOGICAL_TYPES.has(type)) {
    // TYPE,(payload),POLICY[,extra] — the payload must be a
    // parenthesized expression; anything else stays raw.
    const segs = splitTopLevel(line)
    if (!segs || segs.length < 3 || !(segs[1] ?? '').startsWith('(')) {
      return raw
    }
    return {
      id,
      type,
      content: segs[1] ?? '',
      policy: segs[2] ?? '',
      extra: segs.slice(3).join(','),
      raw: null,
    }
  }
  if (type === 'MATCH') {
    if (parts.length < 2) return raw
    return {
      id,
      type,
      content: '',
      policy: parts[1] ?? '',
      extra: parts.slice(2).join(','),
      raw: null,
    }
  }
  if (parts.length < 3) return raw
  return {
    id,
    type,
    content: parts[1] ?? '',
    policy: parts[2] ?? '',
    extra: parts.slice(3).join(','),
    raw: null,
  }
}

export function serializeExtendRule(row: ExtendRuleParts & { raw: string | null }): string {
  if (row.raw != null) return row.raw
  const type = row.type.trim().toUpperCase()
  const segments = [type]
  if (type !== 'MATCH') segments.push(row.content.trim())
  segments.push(row.policy.trim())
  if (row.extra.trim()) segments.push(row.extra.trim())
  return segments.join(',')
}

// A row is saveable when it has a policy and — unless it is a MATCH
// rule or a raw line — a content. Raw rows only need their text.
export function isExtendRuleComplete(
  row: ExtendRuleParts & { raw: string | null },
): boolean {
  if (row.raw != null) return row.raw.trim() !== ''
  if (!row.type.trim() || !row.policy.trim()) return false
  return row.type.toUpperCase() === 'MATCH' || row.content.trim() !== ''
}

// Display-only search over a section's rows: a case-insensitive
// substring match over the serialized rule line, so one query can
// hit the type, content, policy or options alike. The list itself
// is never mutated — the editor disables reordering while a search
// is active, because visible indices no longer map to real ones.
export function filterExtendRules<
  T extends ExtendRuleParts & { raw: string | null },
>(rows: T[], query: string): T[] {
  const q = query.trim().toLowerCase()
  if (!q) return rows
  return rows.filter((r) => serializeExtendRule(r).toLowerCase().includes(q))
}

export interface ExtendRuleExplanationSegment {
  text: string
  bold?: boolean
}

// How each type's content reads in an explanation, e.g. IP-CIDR's
// content is a range the destination IP must fall in.
const EXPLAIN_SUBJECTS: Record<string, string> = {
  'DOMAIN': 'exact domain',
  'DOMAIN-SUFFIX': 'domain suffix',
  'DOMAIN-KEYWORD': 'domain contains',
  'DOMAIN-WILDCARD': 'domain wildcard',
  'DOMAIN-REGEX': 'domain regex',
  'GEOSITE': 'geosite set',
  'IP-CIDR': 'destination IP in',
  'IP-CIDR6': 'destination IP in',
  'IP-SUFFIX': 'destination IP suffix',
  'IP-ASN': 'destination ASN',
  'GEOIP': 'destination IP country',
  'SRC-GEOIP': 'source IP country',
  'SRC-IP-ASN': 'source ASN',
  'SRC-IP-CIDR': 'source IP in',
  'SRC-IP-SUFFIX': 'source IP suffix',
  'DST-PORT': 'destination port',
  'SRC-PORT': 'source port',
  'IN-PORT': 'inbound port',
  'IN-TYPE': 'inbound type',
  'IN-USER': 'inbound user',
  'IN-NAME': 'inbound name',
  'REMATCH-NAME': 'rematch name',
  'PROCESS-PATH': 'process path',
  'PROCESS-PATH-WILDCARD': 'process path wildcard',
  'PROCESS-PATH-REGEX': 'process path regex',
  'PROCESS-NAME': 'process name',
  'PROCESS-NAME-WILDCARD': 'process name wildcard',
  'PROCESS-NAME-REGEX': 'process name regex',
  'UID': 'linux user id',
  'NETWORK': 'protocol',
  'DSCP': 'DSCP tag',
  'RULE-SET': 'rule set',
}

// A short human-readable explanation of a structured row, as
// segments — the matched value, the policy and the options render
// bold inside the (differently colored) explanation in the row.
// Raw rows get no explanation: they could not be decomposed.
// English only, like the rule syntax itself.
export function explainExtendRule(
  row: ExtendRuleParts & { raw: string | null },
): ExtendRuleExplanationSegment[] | null {
  if (row.raw != null) return null
  const type = row.type.toUpperCase()
  const segs: ExtendRuleExplanationSegment[] = []
  const push = (text: string, bold = false) => {
    segs.push({ text, bold })
  }
  const pushExtra = () => {
    if (row.extra.trim()) {
      push(' · ')
      push(row.extra.trim(), true)
    }
  }
  if (type === 'SUB-RULE') {
    // The policy field of a SUB-RULE is the sub-rule set's name,
    // not an outbound, so it is explained in place.
    push('when ')
    push(row.content, true)
    push(' → sub-rules ')
    push(row.policy, true)
    pushExtra()
    return segs
  }
  if (type === 'MATCH') push('all remaining traffic')
  else if (type === 'AND') push('all conditions must match')
  else if (type === 'OR') push('any condition matches')
  else if (type === 'NOT') push('condition must not match')
  else {
    push(`${EXPLAIN_SUBJECTS[type] ?? type.toLowerCase()} `)
    push(row.content, true)
  }
  push(' → ')
  push(row.policy, true)
  pushExtra()
  return segs
}

export type ExtendRuleSortKey = 'type' | 'content' | 'policy' | 'extra'

// The value a row sorts by for one column. Raw rows (lines the
// editor could not decompose) sort by their verbatim line under
// every column; MATCH rows carry no content.
function extendRuleSortValue(row: ExtendRuleRow, key: ExtendRuleSortKey) {
  if (row.raw != null) return row.raw
  if (key === 'content' && row.type === 'MATCH') return ''
  return row[key]
}

// A stable, case-insensitive alphabetical reorder of the whole
// list by one column (type / content / policy / extra — the
// resolve column sorts by the trailing parameters, grouping the
// no-resolve rules together). Sorting extend rules is a real
// reorder — rule order is match order — persisted on save, like
// the up/down buttons; the input array is left untouched.
//
// MATCH rows are pinned to the end under every column and in
// both directions: a MATCH matches everything, so letting a sort
// lift it above other rules would silently shadow them. MATCH
// rows keep their relative order among themselves.
export function sortExtendRules(
  rows: ExtendRuleRow[],
  key: ExtendRuleSortKey,
  dir: 'asc' | 'desc',
): ExtendRuleRow[] {
  const sign = dir === 'asc' ? 1 : -1
  const isMatch = (r: ExtendRuleRow) => r.raw == null && r.type === 'MATCH'
  const sorted = rows
    .filter((r) => !isMatch(r))
    .sort(
      (a, b) =>
        sign *
        extendRuleSortValue(a, key).localeCompare(
          extendRuleSortValue(b, key),
          undefined,
          { sensitivity: 'base' },
        ),
    )
  return [...sorted, ...rows.filter(isMatch)]
}
