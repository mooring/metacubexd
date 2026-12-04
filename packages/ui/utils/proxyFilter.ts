// Node filter options shared by the Config page (one global
// selection for every group) and the Proxies page (a per-group
// selection beside the group's keyword box). Tokens: capabilities
// 'udp' | 'xudp' | 'tfo', types 'type:<lowercase mihomo type>'.

export interface ProxyFilterOption {
  value: string
  label: string
}

export const PROXY_FILTER_CAPABILITIES: ProxyFilterOption[] = [
  { value: 'udp', label: 'UDP' },
  { value: 'xudp', label: 'XUDP' },
  { value: 'tfo', label: 'TFO' },
]

export const PROXY_FILTER_TYPES: ProxyFilterOption[] = [
  { value: 'type:vless', label: 'VLESS' },
  { value: 'type:hysteria2', label: 'HY2' },
  { value: 'type:vmess', label: 'VMess' },
  { value: 'type:trojan', label: 'Trojan' },
  { value: 'type:shadowsocks', label: 'Shadowsocks' },
  { value: 'type:tuic', label: 'TUIC' },
  { value: 'type:wireguard', label: 'WireGuard' },
  { value: 'type:anytls', label: 'AnyTLS' },
  { value: 'type:snell', label: 'Snell' },
]

export interface ProxyFilterNode {
  udp?: boolean
  xudp?: boolean
  tfo?: boolean
  type?: string
}

// Facet semantics: capabilities OR together, types OR together,
// the two facets AND. An empty selection matches everything (no
// filtering); with a non-empty selection an unknown node never
// matches.
export function matchesProxyFilterOptions(
  node: ProxyFilterNode | undefined,
  opts: string[],
): boolean {
  if (opts.length === 0) return true
  if (!node) return false
  const caps = opts.filter((o) => !o.startsWith('type:'))
  const types = opts
    .filter((o) => o.startsWith('type:'))
    .map((o) => o.slice('type:'.length))
  if (
    caps.length > 0 &&
    !caps.some((c) => node[c as 'udp' | 'xudp' | 'tfo'] === true)
  )
    return false
  if (types.length > 0 && !types.includes((node.type ?? '').toLowerCase()))
    return false
  return true
}
