import type { Endpoint } from '~/types'
import type { KernelState } from '~/types/control'

type Connection = Pick<Endpoint, 'url' | 'secret'>

function normalizedUrl(value: string): string | null {
  try {
    const url = new URL(value)
    if (
      !['http:', 'https:'].includes(url.protocol) ||
      url.username ||
      url.password ||
      url.search ||
      url.hash
    )
      return null
    return `${url.origin}${url.pathname.replace(/\/+$/, '')}`
  } catch {
    return null
  }
}

function isLoopbackHost(host: string): boolean {
  return host === 'localhost' || host === '127.0.0.1' || host === '[::1]'
}

function isPrivateIPv4(host: string): boolean {
  const m = /^(\d{1,3})\.(\d{1,3})\.\d{1,3}\.\d{1,3}$/.exec(host)
  if (!m) return false
  const a = Number(m[1])
  const b = Number(m[2])
  return (
    a === 10 ||
    (a === 172 && b >= 16 && b <= 31) ||
    (a === 192 && b === 168) ||
    (a === 169 && b === 254)
  )
}
function matchesEndpoint(endpoint: Connection, managed: Connection): boolean {
  const url = normalizedUrl(endpoint.url)
  return (
    url !== null &&
    url === normalizedUrl(managed.url) &&
    endpoint.secret === managed.secret
  )
}

/** Prove ownership before persisting a Clash API edit through the host's agent. */
export function createManagedEndpointCheck(
  readKernelState: () => Promise<KernelState>,
) {
  // The supervisor owns its controller address/secret for this app session.
  // Share the authenticated lookup across saves, but retry a failed lookup.
  let stateRequest: Promise<KernelState | null> | undefined

  return async (endpoint: Connection): Promise<boolean> => {
    if (typeof window === 'undefined') return false
    const bridge = window.metacubexd
    if (bridge?.isDesktop || bridge?.endpoint) {
      return !!bridge.endpoint && matchesEndpoint(endpoint, bridge.endpoint)
    }

    // /info is public and establishes capability, not endpoint ownership.
    // /kernel/status requires the Control API credential and supplies the
    // supervisor's actual controller and secret, including in AIO deployments.
    stateRequest ??= readKernelState().catch(() => {
      stateRequest = undefined
      return null
    })
    const state = await stateRequest
    if (!state) return false
    try {
      const controller = new URL(`http://${state.externalController}`)
      if (controller.hostname === '0.0.0.0' || controller.hostname === '[::]') {
        controller.hostname = new URL(window.location.origin).hostname
      }
      if (
        matchesEndpoint(endpoint, {
          url: controller.href,
          secret: state.secret,
        })
      )
        return true
      // Same-machine aliases: the supervisor's kernel answers on every
      // local interface, so an endpoint that reaches this machine via
      // another of its own addresses is still the managed kernel —
      // a loopback endpoint always denotes the browser's own machine,
      // and when the page itself is loopback the browser is running
      // ON the managed machine, so its private/LAN addresses are the
      // machine's too. Port and the supervisor-issued secret must
      // still match exactly; a public remote host is never accepted.
      if (endpoint.secret !== state.secret) return false
      const ep = new URL(endpoint.url)
      // Same-origin kernel proxy (<mxserver origin>/api/kernel): the
      // kernel binds loopback, mxserver reverse-proxies it, so this
      // endpoint IS the managed kernel whatever port it listens on.
      if (
        ep.origin === new URL(window.location.origin).origin &&
        ep.pathname.replace(/\/+$/, '') === '/api/kernel'
      ) {
        return true
      }
      if (ep.port !== controller.port) return false
      if (isLoopbackHost(ep.hostname)) return true
      return (
        isLoopbackHost(new URL(window.location.origin).hostname) &&
        isPrivateIPv4(ep.hostname)
      )
    } catch {
      // Proxies with an unprovable public address remain usable for live
      // changes; do not risk persisting them to an unrelated local profile.
      return false
    }
  }
}
