// packages/ui/composables/__tests__/useAutoSwitch.spec.ts
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { useAutoSwitch } from '../useAutoSwitch'

const api = {
  getAutoSwitch: vi.fn(),
  setAutoSwitch: vi.fn(),
}
vi.mock('../useControlApi', () => ({ useControlApi: () => api }))

vi.mock('../useControlInfo', () => ({
  useControlInfo: () => ({
    hasFeature: (f: string) => f === 'autoswitch',
    features: ref(['autoswitch']),
  }),
}))

const { toast } = vi.hoisted(() => ({
  toast: { success: vi.fn(), error: vi.fn() },
}))
vi.mock('vue-sonner', () => ({ toast }))
// useI18n() is provided as a global stub via test/setup.ts (returns the key).

const configStore = {
  proxyGroupSearchQueries: {} as Record<string, string>,
  proxyGroupFilterOptions: {} as Record<string, string[]>,
}
vi.stubGlobal('useConfigStore', () => configStore)

// The composable's state is a module-level singleton loaded once;
// the tests below share that one load and use distinct group names
// per test to stay independent.
describe('composables/useAutoSwitch', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    configStore.proxyGroupSearchQueries = {}
    configStore.proxyGroupFilterOptions = {}
    api.getAutoSwitch.mockResolvedValue({
      groups: {
        SeedGroup: { keyword: 'hk', enabled: true, protocols: ['udp'] },
      },
    })
    api.setAutoSwitch.mockImplementation(async (body: unknown) => body)
  })

  it('load() seeds the find box and the protocol filter from saved entries', async () => {
    const asw = useAutoSwitch()
    asw.init()
    await vi.waitFor(() => expect(asw.loaded.value).toBe(true))
    expect(configStore.proxyGroupSearchQueries.SeedGroup).toBe('hk')
    expect(configStore.proxyGroupFilterOptions.SeedGroup).toEqual(['udp'])
    expect(asw.entryFor('SeedGroup')).toEqual({
      keyword: 'hk',
      enabled: true,
      protocols: ['udp'],
    })
  })

  it('setGroup drops an entry with no keyword, no protocols and the switch off', async () => {
    const asw = useAutoSwitch()
    asw.setGroup('DropGroup', { keyword: 'x', enabled: true })
    expect(asw.entryFor('DropGroup')).toBeDefined()
    asw.setGroup('DropGroup', { keyword: '', enabled: false })
    expect(asw.entryFor('DropGroup')).toBeUndefined()
  })

  it('setGroup keeps an entry that carries only protocols', async () => {
    const asw = useAutoSwitch()
    asw.setGroup('ProtoOnly', {
      keyword: '',
      enabled: false,
      protocols: ['type:trojan'],
    })
    expect(asw.entryFor('ProtoOnly')).toEqual({
      keyword: '',
      enabled: false,
      protocols: ['type:trojan'],
    })
  })

  it('syncProtocols is a no-op for a group without an entry', async () => {
    vi.useFakeTimers()
    try {
      const asw = useAutoSwitch()
      asw.syncProtocols('NoEntry', ['udp'])
      await vi.advanceTimersByTimeAsync(1000)
      expect(api.setAutoSwitch).not.toHaveBeenCalled()
    } finally {
      vi.useRealTimers()
    }
  })

  it('syncProtocols persists merged protocols for an entry, debounced', async () => {
    vi.useFakeTimers()
    try {
      const asw = useAutoSwitch()
      asw.setGroup('SyncGroup', { keyword: 'jp', enabled: true })
      api.setAutoSwitch.mockClear()
      asw.syncProtocols('SyncGroup', ['udp', 'type:vless'])
      // Debounced: nothing is saved until the timer fires.
      expect(api.setAutoSwitch).not.toHaveBeenCalled()
      await vi.advanceTimersByTimeAsync(800)
      expect(api.setAutoSwitch).toHaveBeenCalledTimes(1)
      const savedSync = api.setAutoSwitch.mock.calls[0]?.[0] as {
        groups: Record<string, unknown>
      }
      expect(savedSync.groups.SyncGroup).toEqual({
        keyword: 'jp',
        enabled: true,
        protocols: ['udp', 'type:vless'],
      })
      // Re-syncing the same selection is a no-op.
      api.setAutoSwitch.mockClear()
      asw.syncProtocols('SyncGroup', ['udp', 'type:vless'])
      await vi.advanceTimersByTimeAsync(1000)
      expect(api.setAutoSwitch).not.toHaveBeenCalled()
    } finally {
      vi.useRealTimers()
    }
  })

  it('syncKeyword preserves the entry protocols', async () => {
    vi.useFakeTimers()
    try {
      const asw = useAutoSwitch()
      asw.setGroup('KwGroup', {
        keyword: 'a',
        enabled: true,
        protocols: ['xudp'],
      })
      api.setAutoSwitch.mockClear()
      asw.syncKeyword('KwGroup', 'b')
      await vi.advanceTimersByTimeAsync(800)
      const savedKw = api.setAutoSwitch.mock.calls[0]?.[0] as {
        groups: Record<string, unknown>
      }
      expect(savedKw.groups.KwGroup).toEqual({
        keyword: 'b',
        enabled: true,
        protocols: ['xudp'],
      })
    } finally {
      vi.useRealTimers()
    }
  })
})
