// packages/ui/plugins/mxserver-endpoint.client.ts
import { useEndpointStore } from '~/stores/endpoint'
import {
  clearStoredControlToken,
  getStoredControlToken,
  setStoredControlToken,
} from '~/utils/controlToken'

const MANAGED_ID = 'mxserver-kernel'

// When mxserver serves the dashboard, config.js points
// defaultBackendURL at the same-origin kernel proxy
// (<origin>/api/kernel). The kernel itself binds loopback
// (127.0.0.1:9090), so a browser on another machine can never reach
// a direct 9090 endpoint — that is the "Backend unreachable
// http://127.0.0.1:9090" dead end. Seed the proxy as a managed
// endpoint (url + secret refreshed from kernel/status) and select
// it when nothing is selected or the current selection is a stale
// direct-kernel address.
//
// The control token is NOT served by mxserver anymore (config.js
// used to inject it, giving full control to anyone who could reach
// the dashboard port). The user types it once at the login overlay
// below; it is kept in localStorage only.
export default defineNuxtPlugin(async () => {
  if (typeof window === 'undefined') return
  if (window.metacubexd?.endpoint) return // desktop bridge owns seeding

  const cfg = window.__METACUBEXD_CONFIG__
  const proxyURL = cfg?.defaultBackendURL
  if (!proxyURL) return

  let parsed: URL
  try {
    parsed = new URL(proxyURL)
  } catch {
    return
  }
  if (
    parsed.origin !== window.location.origin ||
    parsed.pathname.replace(/\/+$/, '') !== '/api/kernel'
  ) {
    return
  }

  const controlToken = getStoredControlToken()
  if (!controlToken) {
    showLogin()
    return
  }

  let secret = ''
  let controllerPort = '9090'
  try {
    const res = await fetch('/api/control/kernel/status', {
      headers: { Authorization: `Bearer ${controlToken}` },
      signal: AbortSignal.timeout(5000),
    })
    if (res.status === 401) {
      clearStoredControlToken()
      showLogin()
      return
    }
    if (!res.ok) return
    const state = await res.json()
    secret = state?.secret || ''
    const port = String(state?.externalController || '').split(':').pop()
    if (port) controllerPort = port
  } catch {
    return // control API unreachable: leave today's behaviour alone
  }

  const store = useEndpointStore()
  const existing = store.endpointList.find((e) => e.id === MANAGED_ID)
  if (existing) {
    if (existing.url !== proxyURL || existing.secret !== secret) {
      store.updateEndpoint(MANAGED_ID, { url: proxyURL, secret })
    }
  } else {
    store.addEndpoint({
      id: MANAGED_ID,
      url: proxyURL,
      secret,
      label: 'mxserver kernel',
    })
  }

  const selected = store.endpointList.find(
    (e) => e.id === store.selectedEndpoint,
  )
  if (!selected || selected.id === MANAGED_ID) {
    store.setSelectedEndpoint(MANAGED_ID)
    return
  }
  // Replace a stale direct-kernel selection (loopback or this host's
  // 9090) that a remote browser cannot reach; never clobber a
  // genuinely different backend the user chose.
  try {
    const sel = new URL(selected.url)
    const staleDirect =
      sel.port === controllerPort &&
      (sel.hostname === '127.0.0.1' ||
        sel.hostname === 'localhost' ||
        sel.hostname === window.location.hostname)
    if (staleDirect) store.setSelectedEndpoint(MANAGED_ID)
  } catch {
    // unparseable saved url: leave selection alone
  }
})

// Framework-free login overlay: shown when mxserver serves this
// dashboard but no (valid) control token is stored. Validates the
// token against /api/control/info before storing it, then reloads
// so every composable picks it up.
function showLogin() {
  if (document.getElementById('mxserver-login')) return
  const zh = navigator.language?.toLowerCase().startsWith('zh')
  const t = zh
    ? {
        title: 'mxserver 登录',
        hint: '输入控制令牌（mxserver.env 中的 CONTROL_TOKEN）',
        button: '登录',
        bad: '令牌不正确',
        fail: '无法连接控制接口',
      }
    : {
        title: 'mxserver login',
        hint: 'Enter the control token (CONTROL_TOKEN in mxserver.env)',
        button: 'Log in',
        bad: 'Invalid token',
        fail: 'Cannot reach the control API',
      }
  const overlay = document.createElement('div')
  overlay.id = 'mxserver-login'
  overlay.style.cssText =
    'position:fixed;inset:0;z-index:9999;display:flex;align-items:center;justify-content:center;background:rgba(0,0,0,.55);backdrop-filter:blur(4px)'
  overlay.innerHTML = `
    <form style="background:#1d232a;color:#e6edf3;padding:28px;border-radius:14px;width:min(92vw,380px);box-shadow:0 18px 50px rgba(0,0,0,.5);font-family:system-ui,sans-serif">
      <div style="font-size:19px;font-weight:650;margin-bottom:6px">${t.title}</div>
      <div style="font-size:13px;opacity:.75;margin-bottom:16px">${t.hint}</div>
      <input type="password" autocomplete="current-password" autofocus
        style="width:100%;box-sizing:border-box;padding:10px 12px;border-radius:9px;border:1px solid #3a4450;background:#11161c;color:inherit;font-size:15px" />
      <div data-err style="display:none;color:#ff7b72;font-size:13px;margin-top:10px"></div>
      <button type="submit"
        style="width:100%;margin-top:16px;padding:10px;border:0;border-radius:9px;background:#2f81f7;color:#fff;font-size:15px;font-weight:600;cursor:pointer">${t.button}</button>
    </form>`
  document.body.appendChild(overlay)
  const form = overlay.querySelector('form')!
  const input = overlay.querySelector('input')!
  const err = overlay.querySelector('[data-err]') as HTMLElement
  form.addEventListener('submit', async (e) => {
    e.preventDefault()
    const token = input.value.trim()
    if (!token) return
    err.style.display = 'none'
    try {
      const res = await fetch('/api/control/info', {
        headers: { Authorization: `Bearer ${token}` },
        signal: AbortSignal.timeout(5000),
      })
      if (res.status === 401) {
        err.textContent = t.bad
        err.style.display = 'block'
        return
      }
      if (!res.ok) throw new Error(String(res.status))
    } catch {
      err.textContent = t.fail
      err.style.display = 'block'
      return
    }
    setStoredControlToken(token)
    window.location.reload()
  })
}
