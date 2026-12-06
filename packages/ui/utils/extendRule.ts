// packages/ui/utils/extendRule.ts
//
// Parse/serialize for one Clash rule line, backing the Extend
// page's structured editor (Clash Verge style): a rule is
// TYPE,CONTENT,POLICY[,extra...] — MATCH carries no content
// (MATCH,POLICY), and `extra` keeps trailing parameters such as
// `no-resolve` verbatim. Logical rules (AND/OR/NOT/SUB-RULE) embed
// nested rule lists with commas of their own, so they — and any
// line that does not fit the shape — are kept raw: displayed,
// movable and deletable, but never restructured by the editor.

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

export const EXTEND_RULE_TYPES = [
  'DOMAIN',
  'DOMAIN-SUFFIX',
  'DOMAIN-KEYWORD',
  'DOMAIN-REGEX',
  'GEOSITE',
  'GEOIP',
  'IP-CIDR',
  'IP-CIDR6',
  'IP-ASN',
  'SRC-IP-CIDR',
  'SRC-IP-ASN',
  'SRC-GEOIP',
  'DST-PORT',
  'SRC-PORT',
  'IN-PORT',
  'IN-NAME',
  'IN-TYPE',
  'PROCESS-NAME',
  'PROCESS-PATH',
  'PROCESS-NAME-REGEX',
  'PROCESS-PATH-REGEX',
  'NETWORK',
  'RULE-SET',
  'MATCH',
]

const LOGICAL_TYPES = new Set(['AND', 'OR', 'NOT', 'SUB-RULE'])

let nextId = 1
export const nextExtendRuleId = () => nextId++

export function parseExtendRule(line: string): ExtendRuleRow {
  const id = nextExtendRuleId()
  const raw = { id, type: '', content: '', policy: '', extra: '', raw: line }
  const parts = line.split(',').map((s) => s.trim())
  const type = (parts[0] ?? '').toUpperCase()
  if (!type || LOGICAL_TYPES.has(type)) return raw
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

export type ExtendRuleSortKey = 'type' | 'content' | 'policy' | 'extra'

// The value a row sorts by for one column. Raw rows (logical
// rules, unparseable lines) sort by their verbatim line under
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
export function sortExtendRules(
  rows: ExtendRuleRow[],
  key: ExtendRuleSortKey,
  dir: 'asc' | 'desc',
): ExtendRuleRow[] {
  const sign = dir === 'asc' ? 1 : -1
  return [...rows].sort(
    (a, b) =>
      sign *
      extendRuleSortValue(a, key).localeCompare(
        extendRuleSortValue(b, key),
        undefined,
        { sensitivity: 'base' },
      ),
  )
}
