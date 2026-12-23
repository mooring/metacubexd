// packages/ui/plugins/__tests__/mxserver-endpoint.spec.ts
import { beforeEach, describe, expect, it, vi } from 'vitest'

const addEndpoint = vi.fn()
const setSelectedEndpoint = vi.fn()
const updateEndpoint = vi.fn()
const store: any = {
  selectedEndpoint: '',
  endpointList: [] as any[],
  addEndpoint,
  setSelectedEndpoint,
  updateEndpoint,
}
vi.mock('~/stores/endpoint', () => ({
  useEndpointStore: () => store,
}))

async function runPlugin() {
  vi.resetModules()
  const mod = await import('../mxserver-endpoint.client')
  await (mod.default as any)({})
}

function stubWindow(selectedUrl?: string) {
  ;(globalThis as any).window = {
    location: {
      origin: 'http://106.55.238.69:8081',
      hostname: '106.55.238.69',
    },
    __METACUBEXD_CONFIG__: {
      defaultBackendURL: 'http://106.55.238.69:8081/api/kernel',
      controlToken: '',
    },
  }
  localStorage.setItem('mxserver-control-token', 'control-token')
  ;(globalThis as any).fetch = vi.fn(async () => ({
    ok: true,
    json: async () => ({
      status: 'running',
      externalController: '127.0.0.1:9090',
      secret: 'kernel-secret',
    }),
  }))
  if (selectedUrl) {
    store.selectedEndpoint = 'old'
    store.endpointList = [{ id: 'old', url: selectedUrl, secret: 'x' }]
  }
}

describe('plugins/mxserver-endpoint.client', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    store.selectedEndpoint = ''
    store.endpointList = []
    delete (globalThis as any).window
  })

  it('seeds the same-origin kernel proxy endpoint and selects it', async () => {
    stubWindow()
    await runPlugin()
    expect(addEndpoint).toHaveBeenCalledWith({
      id: 'mxserver-kernel',
      url: 'http://106.55.238.69:8081/api/kernel',
      secret: 'kernel-secret',
      label: 'mxserver kernel',
    })
    expect(setSelectedEndpoint).toHaveBeenCalledWith('mxserver-kernel')
  })

  it('replaces a stale loopback 9090 selection a remote browser cannot reach', async () => {
    stubWindow('http://127.0.0.1:9090')
    await runPlugin()
    expect(setSelectedEndpoint).toHaveBeenCalledWith('mxserver-kernel')
  })

  it('replaces a stale direct host:9090 selection', async () => {
    stubWindow('http://106.55.238.69:9090')
    await runPlugin()
    expect(setSelectedEndpoint).toHaveBeenCalledWith('mxserver-kernel')
  })

  it('never clobbers a different backend the user chose', async () => {
    stubWindow('http://192.168.0.2:9090')
    await runPlugin()
    expect(setSelectedEndpoint).not.toHaveBeenCalled()
  })

  it('does nothing without the mxserver config.js proxy', async () => {
    ;(globalThis as any).window = {
      location: { origin: 'https://panel.example', hostname: 'panel.example' },
      __METACUBEXD_CONFIG__: { defaultBackendURL: '', githubToken: '' },
    }
    await runPlugin()
    expect(addEndpoint).not.toHaveBeenCalled()
    expect(setSelectedEndpoint).not.toHaveBeenCalled()
  })
})
